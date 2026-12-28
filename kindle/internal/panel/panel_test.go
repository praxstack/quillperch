package panel

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScreenMetadata(t *testing.T) {
	dir := t.TempDir()
	usid := filepath.Join(dir, "model")
	write := func(k, v string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	base := map[string]string{"mode": "", "modes": "U:1264x1680p-0\nU:1680x1264p-0", "pan": "0,0", "virtual_size": "1280,3360", "stride": "1280", "bits_per_pixel": "8", "model": "XXX0WL"}
	for k, v := range base {
		write(k, v)
	}
	for _, tc := range [][2]string{
		{"mode", "U:1000x1680p-0"}, {"mode", "U:1680x1264p-0"}, {"mode", "U:1264x1680p-0 junk"},
		{"modes", "U:1264x1680p-0\nU:1072x1448p-0"}, {"modes", ""},
		{"stride", "1263"}, {"stride", "1281"}, {"stride", "4096"}, {"stride", "+1280"},
		{"virtual_size", "1281,1680"}, {"virtual_size", "1263,1680"}, {"virtual_size", "1280,1679"}, {"virtual_size", "1280,90000"},
		{"bits_per_pixel", "32"}, {"pan", "0,1680"}, {"model", "XXX3H7"}, {"model", "XXX000"}, {"model", ""},
	} {
		write(tc[0], tc[1])
		if _, err := Read(dir, usid); err == nil {
			t.Errorf("accepted %q", tc)
		}
		write(tc[0], base[tc[0]])
	}
	for _, p := range Sizes {
		write("mode", fmt.Sprintf("U:%dx%dp-0", p.X, p.Y))
		write("stride", fmt.Sprint(p.X))
		write("virtual_size", fmt.Sprintf("%d,%d", p.X, p.Y))
		if l, err := Read(dir, usid); err != nil || l != (Layout{p.X, p.Y, p.X}) {
			t.Error(p, l, err)
		}
	}
}

// The screenshot test also checks that the launcher's shell list comes
// from the same sizes. Test the page separately from the native checks.
func TestPagePanels(t *testing.T) {
	data, err := os.ReadFile("../../../screens.js")
	if err != nil {
		t.Fatal(err)
	}
	_, list, ok := strings.Cut(string(data), "var deskPanels = ")
	list, _, _ = strings.Cut(list, ";")
	var sizes [][2]int
	if !ok || json.Unmarshal([]byte(list), &sizes) != nil || len(sizes) != len(Sizes) {
		t.Fatal("bad page panel list")
	}
	for i, size := range Sizes {
		if sizes[i] != [2]int{size.X, size.Y} {
			t.Fatalf("page %v, native %v", sizes[i], size)
		}
	}
}
