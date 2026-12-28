package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A reader or a virus scanner can hold a file for a moment. Windows then
// refuses to rename it or to put another one in its place.
func TestRenameWaitsForAReader(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "new"), filepath.Join(dir, "old")
	for _, held := range []string{from, to} {
		if os.WriteFile(from, []byte("new"), 0600) != nil || os.WriteFile(to, []byte("old"), 0600) != nil {
			t.Fatal("files")
		}
		f, err := os.Open(held)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(200*time.Millisecond, func() { f.Close() })
		if err = Rename(from, to); err != nil {
			t.Error(filepath.Base(held), err)
		}
		if raw, _ := os.ReadFile(to); string(raw) != "new" {
			t.Error(filepath.Base(held), "kept the old file")
		}
	}
	began := time.Now()
	if err := Rename(filepath.Join(dir, "none"), to); !os.IsNotExist(err) || time.Since(began) > time.Second {
		t.Error("a missing file is not worth waiting for", err)
	}
}
