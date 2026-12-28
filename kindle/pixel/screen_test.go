package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kindle-desk/panel/internal/panel"
)

func TestScreenProbe(t *testing.T) {
	tile, err := os.ReadFile("../reader/OfflineDesk.sh")
	if err != nil || !strings.Contains(string(tile), screenProbe()) {
		t.Fatal("tile and screenshot checks differ", err)
	}
	dir := t.TempDir()
	probe := strings.NewReplacer("/sys/class/graphics/fb0", dir, "/proc/usid", filepath.Join(dir, "model")).Replace(screenProbe())
	write := func(key, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		got, err := exec.Command("sh", "-c", probe+"check_screen && echo \"$size $stride\"").CombinedOutput()
		if (err == nil) != (want != "") || want != "" && strings.TrimSpace(string(got)) != want {
			t.Fatalf("want %q, got %q, %v", want, got, err)
		}
	}
	write("bits_per_pixel", "8")
	write("pan", "0,0")
	write("model", "XXX33X")
	write("mode", "")
	for _, p := range panel.Sizes {
		stride := p.X + 16
		write("stride", fmt.Sprint(stride))
		write("virtual_size", fmt.Sprintf("%d,%d", stride, 2*p.Y))
		write("modes", fmt.Sprintf("U:%dx%dp-0\nU:%dx%dp-0", p.X, p.Y, p.Y, p.X))
		header := fmt.Sprintf("%d,%d %d", p.X, p.Y, stride)
		check(header)
		row := append(bytes.Repeat([]byte{34}, p.X), make([]byte, 16)...)
		data := append([]byte(header+" 8\n"), bytes.Repeat(row, p.Y)...)
		raw, err := readerPNG(data)
		if err != nil {
			t.Fatal(p, err)
		}
		pic, err := png.Decode(bytes.NewReader(raw))
		if err != nil || pic.Bounds().Size() != p || !bytes.Equal(pic.(*image.Gray).Pix, bytes.Repeat([]byte{34}, p.X*p.Y)) {
			t.Fatal(p, err)
		}
		for _, bad := range [][]byte{data[:len(data)-1], append(data, 0), []byte("600,800 608 16\n"), []byte("601,800 608 8\n")} {
			if _, err := readerPNG(bad); err == nil {
				t.Fatal("accepted bad screen data")
			}
		}
	}
	for k, bad := range map[string]string{"mode": "U:1270x1680p-0", "model": "XXX3H7", "pan": "0,1", "stride": "1281", "bits_per_pixel": "16", "virtual_size": "1264,1679"} {
		old, _ := os.ReadFile(filepath.Join(dir, k))
		write(k, bad)
		check("")
		write(k, string(old))
	}
}
