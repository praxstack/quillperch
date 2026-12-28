package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"kindle-desk/panel/internal/store"
)

// Keep typing independent of a slow whole-desk commit. Serialized with
// writer rotation, never with the store. Numbers belong to one page only.
type draftFile struct {
	mu     sync.Mutex
	writer string
	last   uint64
	path   string
}

const maxDraftBytes = 64 << 10

func (d *draftFile) open(dir, writer string) (json.RawMessage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writer, d.last = writer, 0
	if dir == "" {
		return nil, nil
	}
	d.path = filepath.Join(dir, "pending-drafts.json")
	if _, err := os.Lstat(d.path); os.IsNotExist(err) {
		return nil, nil
	}
	data, err := readBounded(d.path, maxDraftBytes)
	if err != nil || !store.ValidDocument(data) || !validDraftMap(data, true) {
		// Never let a later checkpoint replace the only unreadable copy.
		if store.Rename(d.path, filepath.Join(dir, "unreadable-drafts-"+secret()+".json")) != nil {
			d.path = ""
		}
		return nil, errSave
	}
	return data, nil
}

// close ends the page that may write drafts.
func (d *draftFile) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writer = ""
}

func (d *draftFile) save(w http.ResponseWriter, key, number string, data []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if key == "" || key != d.writer || d.path == "" {
		w.WriteHeader(403)
		return
	}
	n, err := strconv.ParseUint(number, 10, 64)
	if err != nil || n <= d.last || !store.ValidDocument(data) || !validDraftMap(data, true) {
		w.WriteHeader(422)
		return
	}
	if replaceFile(d.path, data) != nil {
		w.WriteHeader(503)
		return
	}
	d.last = n
	w.WriteHeader(204)
}

// Move drafts from the previous build before removing them from the desk.
// A newer checkpoint wins. Keep any different earlier text separately.
func (a *app) moveLocalDrafts(raw json.RawMessage, pending *json.RawMessage) (bool, error) {
	var state struct {
		Awake  string
		Drafts fields
	}
	if !deskDecode(raw, &state) {
		return false, errSave
	}
	var ops []fields
	local := fields{}
	deskDecode(*pending, &local)
	for _, key := range []string{"quote", "solar"} {
		value := state.Drafts[key]
		if value == nil {
			continue
		}
		if local[key] == nil {
			local[key] = value
		} else if !same(local[key], value) {
			if err := exclusive(filepath.Join(a.dir, "earlier-drafts-"+secret()+".json"), encoded(fields{key: value})); err != nil {
				return false, err
			}
		}
		ops = append(ops, fields{"kind": encoded("DiscardDraft"), "name": encoded(key)})
	}
	if len(ops) > 0 {
		data := encoded(local)
		if len(data) > maxDraftBytes || replaceFile(a.drafts.path, data) != nil {
			return false, errSave
		}
		*pending = data
	} else if state.Awake != "auto" {
		return false, nil
	}
	_, err := a.updateLocked(func(s json.RawMessage) (json.RawMessage, error) {
		next, ok := applyEdits(s, ops)
		if !ok {
			return nil, errEdit
		}
		return next, nil
	}, nil)
	return true, err
}
