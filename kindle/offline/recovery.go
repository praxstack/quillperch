package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"kindle-desk/panel/internal/store"
)

// Only these fields are exposed to a recovery page. Never pass the damaged
// store, the candidate payload, a file path, or a write token to the page.
type recoveryNotice struct {
	Reason     string
	Generation string
}

func candidate(db *store.Store, err error) (store.Snapshot, bool) {
	if db == nil || !errors.Is(err, store.ErrRecovery) {
		return store.Snapshot{}, false
	}
	snap := db.View()
	r, ok := readRecord(snap)
	if snap.Generation == 0 || !ok {
		return store.Snapshot{}, false
	}
	snap.Payload = r.State
	return snap, true
}

// rebuiltMark stays beside the desk until the person has closed the note that a
// copy was rebuilt.
const rebuiltMark = "rebuilt"

// openStore opens the desk. One of its two copies being unreadable used to
// close the desk until someone copied the folder to a Mac, though the other
// copy was whole. The whole one is now saved again and the desk opens. The
// page says so, because the very last change may be the one that was lost.
func openStore(dir string) (*store.Store, bool, error) {
	db, err := store.Open(dir)
	if _, ok := candidate(db, err); !ok {
		return db, false, err
	}
	fixed, e := store.Repair(dir, func(v store.Snapshot) ([]byte, error) {
		r, ok := readRecord(v)
		if !ok {
			return nil, store.ErrInvalid
		}
		seq := r.Sequence + 1
		_, data, err := r.advance(r.State, secret()[:32]+":"+decimal(seq), seq, fingerprint(r.State), v.Generation, false)
		return data, err
	})
	if e != nil {
		return db, false, err
	}
	if _, ok := readRecord(fixed.View()); !ok {
		return db, false, err
	}
	// A launch can end before anyone reads it, such as at the sleep check. If
	// this cannot be saved, this launch still says it.
	_ = replaceFile(filepath.Join(dir, rebuiltMark), nil)
	return fixed, true, nil
}

func notice(db *store.Store, err error) *recoveryNotice {
	result := &recoveryNotice{Reason: "storage"}
	if snap, ok := candidate(db, err); ok {
		result.Generation = strconv.FormatUint(snap.Generation, 10)
	}
	return result
}

func (a *app) recoveryView(w http.ResponseWriter) {
	view := map[string]any{"recovery": a.recovery, "display": a.display.rotate()}
	if a.canUseNewer() {
		view["previous"] = true
	}
	json.NewEncoder(w).Encode(view)
}

// Keep exported files outside the source desk, including filesystem aliases.
func checkExportLocation(dir, file string) error {
	source, e := os.Lstat(dir)
	if e != nil || !source.IsDir() {
		return store.ErrInvalid
	}
	target, e := filepath.EvalSymlinks(filepath.Dir(file))
	if e != nil {
		return store.ErrInvalid
	}
	target, e = filepath.Abs(target)
	if e != nil {
		return store.ErrInvalid
	}
	// Compare filesystem identities, including case aliases on a Mac.
	for {
		info, err := os.Stat(target)
		if err != nil || os.SameFile(source, info) {
			return store.ErrInvalid
		}
		parent := filepath.Dir(target)
		if parent == target {
			break
		}
		target = parent
	}
	return nil
}

// Export the surviving snapshot to an exclusive file. The source may be a
// private copy of a reader folder. Never repair a slot or promote it in place.
func salvage(dir, file string, at time.Time) error {
	if err := checkExportLocation(dir, file); err != nil {
		return err
	}
	db, err := store.Open(dir)
	snap, ok := candidate(db, err)
	if !ok {
		return store.ErrInvalid
	}
	// Save what can be read. The damaged originals stay where they are.
	old := oldYears{}
	years, _ := archivedYears(dir)
	for _, year := range years {
		if days, err := loadYear(dir, year); err == nil {
			old[year] = days
		}
	}
	return exportRecord(dir, snap.Payload, old, file, at)
}
