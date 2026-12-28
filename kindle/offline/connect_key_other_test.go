//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeysStayInPrivateFiles(t *testing.T) {
	folder := privateRoot(t)
	t.Setenv("QUILLPERCH_DATA", folder)
	if _, err := connectorKey("get", "todoist", ""); err == nil {
		t.Fatal("a key that was never kept")
	}
	for _, value := range []string{"first", "second"} {
		if _, err := connectorKey("put", "todoist", value); err != nil {
			t.Fatal(err)
		}
		if got, err := connectorKey("get", "todoist", ""); err != nil || got != value {
			t.Fatal(got, err)
		}
	}
	if info, err := os.Stat(filepath.Join(folder, "keys")); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}
	if info, err := os.Stat(filepath.Join(folder, "keys", "todoist")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	for _, id := range []string{"../desk", ".new", "", "a/b"} {
		if _, err := connectorKey("put", id, "x"); err == nil {
			t.Fatal("wrote a key named", id)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := connectorKey("delete", "todoist", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connectorKey("get", "todoist", ""); err == nil {
		t.Fatal("the key is still there")
	}
}
