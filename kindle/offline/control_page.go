package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"kindle-desk/panel/internal/store"
)

// pageRoutes give pixel what only the page could do before.
func (a *app) pageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /sync", func(w http.ResponseWriter, r *http.Request) {
		link := a.link()
		if link.now == nil {
			controlFail(w, 422, "unpaired")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4500*time.Millisecond)
		defer cancel()
		done := link.now(ctx)
		controlReply(w, map[string]any{"done": done, "state": a.peerNews()})
	})
	// The body is the page's: nothing asks for the list, a name puts one away.
	mux.HandleFunc("POST /kept", func(w http.ResponseWriter, r *http.Request) {
		body, ok := controlBody(w, r, 256)
		if !ok {
			return
		}
		if len(body) != 0 && !keptName.Match(body) {
			controlFail(w, 422, "Check the name.")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		a.serveKept(w, string(body))
	})
	mux.HandleFunc("POST /backup", func(w http.ResponseWriter, r *http.Request) {
		body, ok := controlBody(w, r, 8<<10)
		if !ok {
			return
		}
		var q struct{ File string }
		if !store.ValidDocument(body) || json.Unmarshal(body, &q) != nil || !filepath.IsAbs(q.File) {
			controlFail(w, 422, "Give a full path for the backup.")
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(40 * time.Second))
		if err := a.backUp(q.File); err != nil {
			controlFail(w, 422, "The backup could not be saved there. Choose a new file outside the desk's own folder, and check the free space.")
			return
		}
		p, _, err := inspectDesk(q.File)
		if err != nil {
			controlFail(w, 503, "recovery")
			return
		}
		controlReply(w, p)
	})
}

// backUp writes the open desk. No edit may land between the desk and its old
// years, or a day could be in both or in neither.
func (a *app) backUp(file string) error {
	if err := checkExportLocation(a.dir, file); err != nil {
		return err
	}
	r, old, err := a.deskAndYears()
	if err != nil {
		return err
	}
	return exportRecord(a.dir, r.State, old, file, time.Now())
}

func (a *app) deskAndYears() (record, oldYears, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil || a.recovery != nil || !a.recheck() {
		return record{}, nil, errSave
	}
	r, ok := readRecord(a.db.View())
	if !ok {
		return record{}, nil, errSave
	}
	old, err := allYears(a.dir)
	return r, old, err
}
