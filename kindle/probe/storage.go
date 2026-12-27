package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"kindle-desk/panel/internal/store"
)

// Test only a new private subdirectory of the requested filesystem. Never
// open an existing desk, and remove only the files this experiment owns.
func checkStorage(parent string) (err error) {
	root, err := os.MkdirTemp(parent, ".pixel-check-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(root)) }()
	dir := filepath.Join(root, "fixture")
	first := []byte(`{"test":1}`)
	second := []byte(`{"test":2}`)
	s, err := store.Create(dir, first)
	if err != nil {
		return err
	}
	defer func() {
		for _, name := range []string{"state.A", "state.B"} {
			err = errors.Join(err, os.Remove(filepath.Join(dir, name)))
		}
		err = errors.Join(err, os.Remove(dir))
	}()
	for i, data := range [][]byte{second, first, second} {
		if err = s.Commit(uint64(i+1), data); err != nil {
			return err
		}
		s, err = store.Open(dir)
		if err != nil {
			return err
		}
		v := s.View()
		if v.Generation != uint64(i+2) || !bytes.Equal(v.Payload, data) {
			return fmt.Errorf("storage readback failed")
		}
	}
	return nil
}
