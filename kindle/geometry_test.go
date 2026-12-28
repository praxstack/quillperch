package main

import (
	"testing"

	x "github.com/jezek/xgb/xproto"
	"kindle-desk/panel/internal/panel"
)

func TestPanelGeometry(t *testing.T) {
	for _, size := range panel.Sizes {
		w, h := uint16(size.X), uint16(size.Y)
		screen := &x.ScreenInfo{WidthInPixels: w, HeightInPixels: h}
		for _, top := range []int16{0, 97, 168} {
			g := &x.GetGeometryReply{Width: w, Y: top, Height: h - uint16(top)}
			if !windowFits(screen, g) {
				t.Error("did not accept", size, top)
			}
			g.Height--
			if windowFits(screen, g) {
				t.Error("gap at bottom", size, top)
			}
		}
		for _, top := range []int16{-1, 0, 1, int16(h), int16(h) + 1} {
			if fit([]byte("_KBS:S_"), top, h) != 0 {
				t.Error("bad keyboard", size, top)
			}
		}
		if fit([]byte("_KBS:S_"), int16(h-337), h) != uint32(h-337) || fit([]byte("_KBS:H_"), 0, h) != uint32(h) {
			t.Error("keyboard size", size)
		}
		if fit([]byte("unknown"), 0, h) != 0 || fit([]byte("_KBS:H_KBS:S_"), int16(h-337), h) != 0 {
			t.Error("ambiguous keyboard state", size)
		}
		for _, y := range []int16{-100, 0, 97} {
			if windowFits(screen, &x.GetGeometryReply{Width: w - 1, Height: h, Y: y}) {
				t.Fatal("partial width")
			}
		}
	}
}
