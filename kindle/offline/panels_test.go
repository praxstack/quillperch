package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"kindle-desk/panel/internal/panel"
)

func TestPanelRows(t *testing.T) {
	dir := t.TempDir()
	write := func(key, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("bits_per_pixel", "8")
	write("pan", "0,0")
	write("model", "XXX0WL")
	for _, size := range panel.Sizes {
		w, h := size.X, size.Y
		stride := w + 18
		write("stride", fmt.Sprint(stride))
		write("virtual_size", fmt.Sprintf("%d,%d", stride, h*2))
		write("mode", fmt.Sprintf("U:%dx%dp-0", w, h))
		row := append(bytes.Repeat([]byte{17}, w), bytes.Repeat([]byte{255}, stride-w)...)
		write("fb", string(bytes.Repeat(row, h)))
		raw, err := screenImage(dir, filepath.Join(dir, "fb"), filepath.Join(dir, "model"))
		if err != nil {
			t.Errorf("%v: %v", size, err)
			continue
		}
		var data bytes.Buffer
		if raw.Stride != stride || raw.Rect.Size() != size || png.Encode(&data, raw) != nil {
			t.Fatal("wrong screen layout", size)
		}
		pic, err := png.Decode(&data)
		if err != nil || pic.Bounds().Size() != size || !bytes.Equal(pic.(*image.Gray).Pix, bytes.Repeat([]byte{17}, w*h)) {
			t.Error("lost pixels or sent padding", size, err)
		}
	}
}

func TestLargeWallpaper(t *testing.T) {
	data := noise(t, 2, 1264, 1680)
	if !validAsset(data) {
		t.Fatal("could not store a full screen picture")
	}
}
