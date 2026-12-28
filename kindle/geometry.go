package main

import (
	"errors"
	"strconv"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
	"kindle-desk/panel/internal/panel"
)

func checkPanel(screen *x.ScreenInfo) error {
	// Versions up to 0.28 asked for no more than this window size.
	if screen.WidthInPixels == 600 && screen.HeightInPixels == 800 {
		return nil
	}
	layout, err := panel.Read("/sys/class/graphics/fb0", "/proc/usid")
	if err != nil {
		return err
	}
	if int(screen.WidthInPixels) != layout.Width || int(screen.HeightInPixels) != layout.Height {
		return errors.New("The window and the screen sizes do not match.")
	}
	return nil
}

func windowFits(s *x.ScreenInfo, g *x.GetGeometryReply) bool {
	return g.X == 0 && g.Width == s.WidthInPixels && g.Y >= 0 && g.Height >= s.HeightInPixels/2 &&
		int(g.Y)+int(g.Height) == int(s.HeightInPixels)
}

// Enter and leave run in separate processes. Keep the original top edge on
// the window itself so it goes away with the window. Repeated enters must
// never replace that value with the full screen position.
func windowSize(c *xgb.Conn, w x.Window, s *x.ScreenInfo, g *x.GetGeometryReply, action string) (uint32, uint32, error) {
	const name = "_QUILLPERCH_WINDOW_TOP"
	bad := errors.New("Cannot confirm the desk window size or offset.")
	full := uint32(s.HeightInPixels)
	if !windowFits(s, g) && !(action == "leave" && g.X == 0 && g.Y == 0 && g.Width == s.WidthInPixels && g.Height >= 44 && g.Height < s.HeightInPixels) {
		return 0, 0, bad
	}
	atom, err := x.InternAtom(c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, 0, err
	}
	if g.Y > 0 {
		if action == "leave" {
			return uint32(g.Y), uint32(g.Height), nil
		}
		value := []byte(strconv.Itoa(int(g.Y)))
		err = x.ChangePropertyChecked(c, x.PropModeReplace, w, atom.Atom, x.AtomString, 8, uint32(len(value)), value).Check()
		return 0, full, err
	}
	prop, err := x.GetProperty(c, false, w, atom.Atom, x.AtomString, 0, 2).Reply()
	if err != nil {
		return 0, 0, err
	}
	// A window that started full size needs no offset on exit.
	if prop.Type == x.AtomNone && uint32(g.Height) == full {
		return 0, full, nil
	}
	top, err := strconv.ParseUint(string(prop.Value), 10, 16)
	if err != nil || prop.BytesAfter != 0 || prop.Format != 8 || top == 0 || uint32(top) > full/2 {
		return 0, 0, bad
	}
	if action == "enter" {
		return 0, full, nil
	}
	return uint32(top), full - uint32(top), nil
}
