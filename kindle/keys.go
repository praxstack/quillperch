package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
	"kindle-desk/panel/internal/panel"
)

// The window manager raises the keyboard above its own bars, which leaves it
// behind a full-height desk. While the keyboard is open, keep the desk below it
// and end the desk where the keyboard starts.
//
// It also raises its top bar after sleep and after quick settings, over a desk
// that is already open. Put a full screen desk back above that bar.

// fit returns zero when the keyboard state or position is unclear.
func fit(keyboard []byte, top int16, fullHeight uint16) uint32 {
	shown := bytes.Contains(keyboard, []byte("_KBS:S_"))
	if shown == bytes.Contains(keyboard, []byte("_KBS:H_")) {
		return 0
	}
	if shown {
		if top < 44 || uint16(top) >= fullHeight {
			return 0
		}
		return uint32(top)
	}
	return uint32(fullHeight)
}

// covered reports whether the reader's own bars, and nothing else, hide part of
// a full screen desk. Names run upward from the bottom window and leave out
// hidden windows. Anything else in between is an app or a dialog that someone
// opened, so the desk stays below it. An open keyboard also counts, or the two
// rules would undo each other.
func covered(names [][]byte, desk int, y int16) bool {
	if desk < 0 || y != 0 {
		return false
	}
	for _, name := range names[desk+1:] {
		if topBar(name) {
			return true
		}
		hiddenKeyboard := bytes.HasPrefix(name, []byte("L:KB_N:")) && !bytes.Contains(name, []byte("_KBS:S_"))
		if len(name) > 0 && !bytes.HasPrefix(name, []byte("L:C_N:")) && !hiddenKeyboard {
			return false
		}
	}
	return false
}

// limit allows three moves in ten seconds. A window manager that answers every
// move with its own would otherwise flash the screen without end.
type limit struct{ last [3]time.Time }

func (l *limit) allow(now time.Time) bool {
	if now.Sub(l.last[0]) < 10*time.Second {
		return false
	}
	l.last = [3]time.Time{l.last[1], l.last[2], now}
	return true
}

func followKeyboard() error {
	c, err := xgb.NewConnDisplay(":0")
	if err != nil {
		return err
	}
	defer c.Close()
	if err := checkPanel(x.Setup(c).DefaultScreen(c)); err != nil {
		return err
	}
	return follow(c)
}

func follow(c *xgb.Conn) error {
	screen := x.Setup(c).DefaultScreen(c)
	if !panel.Supported(int(screen.WidthInPixels), int(screen.HeightInPixels)) {
		return errors.New("Unsupported screen size.")
	}
	root := screen.Root
	watch := func(w x.Window, mask uint32) error {
		return x.ChangeWindowAttributesChecked(c, w, x.CwEventMask, []uint32{mask}).Check()
	}
	if err := watch(root, x.EventMaskSubstructureNotify); err != nil {
		return err
	}
	var watched x.Window
	seen := false
	moves := &limit{}
	for {
		tree, err := x.QueryTree(c, root).Reply()
		if err != nil {
			return err
		}
		var desk, keyboard, bar x.Window
		var keyboardName []byte
		deskIndex, keyboardIndex, deskPlace := -1, -1, -1
		var names [][]byte
		for i, w := range tree.Children {
			name, err := x.GetProperty(c, false, w, x.AtomWmName, x.AtomAny, 0, 60).Reply()
			if err != nil {
				continue
			}
			attributes, err := x.GetWindowAttributes(c, w).Reply()
			if err == nil && attributes.MapState == x.MapStateViewable {
				names = append(names, name.Value)
			}
			if bytes.HasPrefix(name.Value, []byte("L:KB_N:keyboard_")) {
				keyboard, keyboardName, keyboardIndex = w, name.Value, i
				continue
			}
			if topBar(name.Value) {
				bar = w
				continue
			}
			class, err := x.GetProperty(c, false, w, x.AtomWmClass, x.AtomString, 0, 64).Reply()
			if err == nil && matches(true, class.Value, name.Value) {
				desk, deskIndex = w, i
				if attributes != nil && attributes.MapState == x.MapStateViewable {
					deskPlace = len(names) - 1
				}
			}
		}
		if desk == 0 && seen {
			return nil
		}
		seen = seen || desk != 0
		if keyboard != 0 && keyboard != watched {
			// The keyboard announces show and hide in its window name.
			if watch(keyboard, x.EventMaskPropertyChange) == nil {
				watched = keyboard
				continue // Read the name again now that changes are reported.
			}
		}
		if desk != 0 && keyboard != 0 {
			place(c, desk, keyboard, keyboardName, deskIndex > keyboardIndex)
		}
		if desk != 0 && bar != 0 {
			g, err := x.GetGeometry(c, x.Drawable(desk)).Reply()
			if err == nil && windowFits(screen, g) && covered(names, deskPlace, g.Y) && moves.allow(time.Now()) {
				restack(c, desk, x.ConfigWindowSibling|x.ConfigWindowStackMode, []uint32{uint32(bar), x.StackModeAbove})
			}
		}
		if event, err := c.WaitForEvent(); event == nil && err == nil {
			return nil
		}
		for { // Several changes arrive together. Look once.
			if event, err := c.PollForEvent(); event == nil && err == nil {
				break
			}
		}
	}
}

func place(c *xgb.Conn, desk, keyboard x.Window, name []byte, above bool) {
	g, err := x.GetGeometry(c, x.Drawable(desk)).Reply()
	screen := x.Setup(c).DefaultScreen(c)
	if err != nil || g.X != 0 || g.Y != 0 || g.Width != screen.WidthInPixels || g.Height > screen.HeightInPixels {
		return // Not full screen yet, or already leaving.
	}
	k, err := x.GetGeometry(c, x.Drawable(keyboard)).Reply()
	if err != nil {
		return
	}
	height := fit(name, k.Y, screen.HeightInPixels)
	open := height != uint32(screen.HeightInPixels)
	if height == 0 || open && (k.X != 0 || k.Width != screen.WidthInPixels || int(k.Y)+int(k.Height) != int(screen.HeightInPixels)) {
		fmt.Fprintln(os.Stderr, "Cannot confirm the keyboard state or size. Leaving the desk size alone.")
		return
	}
	if uint32(g.Height) == height && !(open && above) {
		return
	}
	mask, values := uint16(x.ConfigWindowHeight), []uint32{height}
	if open && above {
		mask |= x.ConfigWindowSibling | x.ConfigWindowStackMode
		values = append(values, uint32(keyboard), x.StackModeBelow)
	}
	restack(c, desk, mask, values)
}

// Bypass the window manager for this one change only.
func restack(c *xgb.Conn, desk x.Window, mask uint16, values []uint32) {
	x.ChangeWindowAttributesChecked(c, desk, x.CwOverrideRedirect, []uint32{1}).Check()
	x.ConfigureWindowChecked(c, desk, mask, values).Check()
	x.ChangeWindowAttributesChecked(c, desk, x.CwOverrideRedirect, []uint32{0}).Check()
}
