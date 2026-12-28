package main

import (
	"path/filepath"
	"strings"
	"time"
)

// ownNotes writes the notes that the desk makes for itself, below Pixel in the
// linked folder. One pass over the folder uses one of these.
type ownNotes struct {
	folder       markdownFolder
	link         *noteLink
	daily, inbox string // resolved. The desk's other two notes.
	waits        map[string]*noteWait
	remember     func(string, heldNote) error
	save         func() error
	still        func() bool // nil, or whether the person still wants this
}

// write changes one note. While it is being replaced its name is in Writes, so
// that a pass after a crash knows where a leftover file belongs.
func (w ownNotes) write(name string, change func(string) (string, error)) error {
	for attempt := 0; attempt < 4; attempt++ {
		if w.still != nil && !w.still() {
			return errDisconnected
		}
		file, err := w.folder.read(name, noteSize)
		if err != nil {
			return err
		}
		// A link inside the folder must not lead to a person's own note.
		if !strings.HasPrefix(file.path, filepath.Join(string(w.folder), "Pixel")+"/") ||
			strings.EqualFold(file.path, w.daily) || strings.EqualFold(file.path, w.inbox) {
			return errPath
		}
		text, err := change(file.text)
		if err != nil {
			return err
		}
		if text == file.text {
			delete(w.link.Writes, name)
			delete(w.waits, name)
			return nil
		}
		if w.link.Writes == nil {
			w.link.Writes = map[string]string{}
		}
		w.link.Writes[name] = fingerprint([]byte(text))
		if err := w.save(); err != nil {
			return err
		}
		if w.waits[name] == nil {
			w.waits[name] = &noteWait{time.Time{}, nil}
		}
		last := ""
		err = noteWriter{w.folder, &last, w.waits[name], w.remember, w.still}.replace(file, text)
		if err == errAgain {
			continue
		}
		if err == nil || err == errDisconnected {
			delete(w.link.Writes, name)
			delete(w.waits, name)
		}
		return err
	}
	return errAgain
}
