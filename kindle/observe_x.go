package main

import (
	"bytes"
	"errors"
	"io"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

// Layers have one letter or two, as in C for the bars and KB for the keyboard.
func layerName(title []byte) (string, string) {
	rest, ok := bytes.CutPrefix(title, []byte("L:"))
	letters, rest, named := bytes.Cut(rest, []byte("_N:"))
	if !ok || !named || len(letters) < 1 || len(letters) > 2 {
		return "-", "-"
	}
	for _, c := range letters {
		if c < 'A' || c > 'Z' {
			return "-", "-"
		}
	}
	layer := string(letters)
	name, _, _ := bytes.Cut(bytes.TrimSuffix(rest, []byte{0}), []byte("_"))
	switch string(name) {
	case "application", "searchBar", "titleBar", "keyboard", "dialog", "screenSaver", "screensaver", "blanket":
		return layer, string(name)
	}
	return layer, "-"
}

func safeClass(raw []byte) string {
	// WM_CLASS normally contains instance NUL class NUL. Ignore the instance.
	value, rest, _ := bytes.Cut(raw, []byte{0})
	if len(rest) > 0 {
		value, _, _ = bytes.Cut(rest, []byte{0})
	}
	if len(value) == 0 {
		return "-"
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return "-"
		}
	}
	return string(value[:min(24, len(value))])
}

func (s *readerObserver) tree() ([]windowInfo, error) {
	if s.conn == nil {
		c, err := xgb.NewConnDisplay(":0")
		if err != nil {
			return nil, err
		}
		s.conn = c
	}
	c := s.conn
	root := x.Setup(c).DefaultScreen(c).Root
	tree, err := x.QueryTree(c, root).Reply()
	if err != nil || tree == nil {
		return nil, io.ErrUnexpectedEOF
	}
	// Breadth first, bottom to top among siblings. A reparent during a
	// scan can put one ID in two lists. Never follow it twice.
	const maxWindows = 1024
	seen := map[x.Window]bool{root: true}
	queue := []windowInfo{}
	enqueue := func(parent x.Window, children []x.Window) error {
		for stack, id := range children {
			if seen[id] {
				continue
			}
			if len(queue) >= maxWindows {
				return errors.New("window tree too large")
			}
			seen[id] = true
			queue = append(queue, windowInfo{id: id, parent: parent, stack: stack})
		}
		return nil
	}
	if err := enqueue(root, tree.Children); err != nil {
		return nil, err
	}
	var windows []windowInfo
nextWindow:
	for i := 0; i < len(queue); i++ {
		w := queue[i]
		// Send the queries together. Both property requests have delete=false.
		geometry := x.GetGeometry(c, x.Drawable(w.id))
		attrs := x.GetWindowAttributes(c, w.id)
		class := x.GetProperty(c, false, w.id, x.AtomWmClass, x.AtomString, 0, 64)
		title := x.GetProperty(c, false, w.id, x.AtomWmName, x.AtomAny, 0, 60)
		children := x.QueryTree(c, w.id)
		g, eg := geometry.Reply()
		a, ea := attrs.Reply()
		cl, ec := class.Reply()
		t, et := title.Reply()
		branch, eb := children.Reply()
		for _, err := range []error{eg, ea, ec, et, eb} {
			switch err.(type) {
			case nil:
			case x.WindowError, x.DrawableError:
				continue nextWindow
			default:
				return nil, err
			}
		}
		if g == nil || a == nil || cl == nil || t == nil || branch == nil {
			return nil, io.ErrUnexpectedEOF
		}
		if branch.Parent != w.parent {
			continue // The next poll will find its new parent and stack.
		}
		w.x, w.y, w.width, w.height = g.X, g.Y, g.Width, g.Height
		w.mapped, w.override = a.MapState, a.OverrideRedirect
		w.class = safeClass(cl.Value)
		w.layer, w.name = layerName(t.Value)
		windows = append(windows, w)
		if err := enqueue(w.id, branch.Children); err != nil {
			return nil, err
		}
	}
	return windows, nil
}
