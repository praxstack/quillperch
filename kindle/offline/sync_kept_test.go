package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSentKeptDoesNotReturnAfterItWasPutAway(t *testing.T) {
	a := &app{dir: t.TempDir()}
	if err := a.noteKept(`{"day":"2026-12-23","text":"left over"}`); err != nil {
		t.Fatal(err)
	}
	name := a.keptNames()[0]
	// Put away on this page while the other device is still being told.
	if err := os.Rename(filepath.Join(a.dir, name), filepath.Join(a.dir, putAway(name))); err != nil {
		t.Fatal(err)
	}
	plain := encoded(keptFile{Items: []leftover{{Kind: "note", Text: "left over"}}})
	a.sentKept(name, plain)
	a.sentKept(putAway(name), plain)
	if len(a.keptNames()) != 0 {
		t.Fatal("a note that was put away came back")
	}
	if file, err := loadKept(filepath.Join(a.dir, putAway(name))); err != nil || file.Here {
		t.Fatal("not marked as sent", err)
	}
}
