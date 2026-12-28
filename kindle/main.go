// panel temporarily expands the visible desk window on an upright Kindle.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
	"os"
	"time"
)

// The hosted desk uses the web browser. The offline desk uses the app runner,
// which also shows store pages, so match its window by our app ID too. Never
// match both: a browser left open behind the desk must keep its own size.
func matches(app bool, class, name []byte) bool {
	if app {
		return bytes.HasPrefix(class, []byte("mesquite\x00")) && bytes.Contains(name, []byte("org.pixelcompanion.desk"))
	}
	return bytes.HasPrefix(class, []byte("chromium-kindle_browser\x00"))
}

// The reader's own bar holds its clock, battery and close button.
func topBar(name []byte) bool {
	return bytes.Contains(name, []byte("searchBar_A:kppTopChrome"))
}

func run(action string, app bool) error {
	c, err := xgb.NewConnDisplay(":0")
	if err != nil {
		return err
	}
	defer c.Close()
	screen := x.Setup(c).DefaultScreen(c)
	if err := checkPanel(screen); err != nil || action == "check" {
		return err
	}
	tree, err := x.QueryTree(c, screen.Root).Reply()
	if err != nil {
		return err
	}
	var bar x.Window
	barIndex := -1
	for i, w := range tree.Children {
		name, e := x.GetProperty(c, false, w, x.AtomWmName, x.AtomAny, 0, 60).Reply()
		if e == nil && topBar(name.Value) {
			bar = w
			barIndex = i
			break
		}
	}
	missing := errors.New("no matching desk window")
	for idx, w := range tree.Children {
		prop, err := x.GetProperty(c, false, w, x.AtomWmClass, x.AtomString, 0, 64).Reply()
		if err != nil {
			continue
		}
		title, err := x.GetProperty(c, false, w, x.AtomWmName, x.AtomAny, 0, 60).Reply()
		if err != nil || !matches(app, prop.Value, title.Value) {
			continue
		}
		a, err := x.GetWindowAttributes(c, w).Reply()
		// The keyboard follower sets this flag for a moment while it moves the desk.
		for i := 0; app && err == nil && a.OverrideRedirect && i < 10; i++ {
			time.Sleep(20 * time.Millisecond)
			a, err = x.GetWindowAttributes(c, w).Reply()
		}
		if err != nil || (action == "enter" && a.MapState != x.MapStateViewable) || a.OverrideRedirect {
			continue
		}
		g, err := x.GetGeometry(c, x.Drawable(w)).Reply()
		if err != nil {
			continue
		}
		y, h, err := windowSize(c, w, screen, g, action)
		if err != nil {
			missing = err // Another window of the desk may still fit.
			continue
		}
		mask := uint16(x.ConfigWindowY | x.ConfigWindowHeight)
		values := []uint32{y, h}
		if bar != 0 && (action == "enter" && idx != barIndex+1 || action == "leave" && idx > barIndex) {
			mode := uint32(x.StackModeAbove)
			if action == "leave" {
				mode = x.StackModeBelow
			}
			mask |= x.ConfigWindowSibling | x.ConfigWindowStackMode
			values = append(values, uint32(bar), mode)
		} else if uint32(g.Y) == y && uint32(g.Height) == h {
			return nil
		}
		// Bypass layout only for this resize, then return control to the window manager.
		if err = x.ChangeWindowAttributesChecked(c, w, x.CwOverrideRedirect, []uint32{1}).Check(); err != nil {
			return err
		}
		err = x.ConfigureWindowChecked(c, w, mask, values).Check()
		restore := x.ChangeWindowAttributesChecked(c, w, x.CwOverrideRedirect, []uint32{0}).Check()
		if err != nil {
			return err
		}
		if restore != nil {
			return restore
		}
		after, err := x.GetGeometry(c, x.Drawable(w)).Reply()
		if err != nil || uint32(after.Y) != y || uint32(after.Height) != h {
			return fmt.Errorf("resize failed")
		}
		return nil
	}
	if app && action == "leave" {
		return nil // The window closed and took its size with it.
	}
	return missing
}
func main() {
	if len(os.Args) >= 2 && os.Args[1] == "observe" {
		seconds := observeSeconds(os.Args[2:])
		if seconds == 0 {
			fmt.Fprintln(os.Stderr, "usage: panel observe [1..180]")
			os.Exit(2)
		}
		if observePanel(seconds) != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "keyboard" {
		if followKeyboard() != nil {
			os.Exit(1)
		}
		return
	}
	app := len(os.Args) == 3 && os.Args[2] == "app"
	if len(os.Args) != 2 && !app || (os.Args[1] != "enter" && os.Args[1] != "leave" && os.Args[1] != "check") {
		os.Exit(2)
	}
	if err := run(os.Args[1], app); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
