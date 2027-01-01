package main

import (
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"kindle-desk/panel/internal/store"
)

// Text that did not fit a merged desk is kept beside it: what was left out, in
// words, and both whole desks. The page shows it until the person puts it away.
// Putting it away renames the file.
type keptFile struct {
	Items []leftover `json:"items"`
	Desks []deskCopy `json:"desks,omitempty"`
	Here  bool       `json:"here,omitempty"` // made by this page, and not yet on the other device
}

const maxKept = 2 << 20

var keptName = regexp.MustCompile("^kept-[0-9a-f]{12}-[0-9a-f]{12}[.]json$")

func (a *app) keepLeft(own, theirs deskCopy, left []leftover) error {
	if len(left) == 0 {
		return nil
	}
	name := "kept-" + own.ID[:12] + "-" + theirs.ID[:12] + ".json"
	return replaceFile(filepath.Join(a.dir, name), encoded(keptFile{Items: left, Desks: []deskCopy{own, theirs}}))
}

func putAway(name string) string { return "read-" + strings.TrimPrefix(name, "kept-") }

// sentKept notes that the other device has this file. The person may have put
// it away meanwhile, and writing the old name would bring it back.
func (a *app) sentKept(name string, plain []byte) {
	a.keptMu.Lock()
	defer a.keptMu.Unlock()
	for _, now := range []string{name, putAway(name)} {
		path := filepath.Join(a.dir, now)
		if _, err := os.Lstat(path); err == nil {
			_ = replaceFile(path, plain)
			return
		}
	}
}

const maxKeptFiles = 20

// keptNames lists what the page shows: the oldest first. More follow when some
// are put away. The other device is told of every file.
func (a *app) keptNames() []string {
	names := a.keptFiles("kept-")
	return names[:min(len(names), maxKeptFiles)]
}

// keptFiles lists every such file, oldest first.
func (a *app) keptFiles(prefix string) []string {
	entries, _ := os.ReadDir(a.dir)
	var names []string
	at := map[string]int64{}
	for _, entry := range entries {
		rest, ok := strings.CutPrefix(entry.Name(), prefix)
		if info, err := entry.Info(); ok && err == nil && keptName.MatchString("kept-"+rest) {
			names = append(names, entry.Name())
			at[entry.Name()] = info.ModTime().UnixNano()
		}
	}
	slices.SortStableFunc(names, func(x, y string) int { return cmp.Compare(at[x], at[y]) })
	return names
}

// tidyKept keeps these files from filling the device. Words nobody has put away
// always stay, but only the newest files hold whole desks. The oldest that were
// put away are removed, unless the other device still offers them.
func (a *app) tidyKept(offered []string) {
	a.keptMu.Lock()
	defer a.keptMu.Unlock()
	files := a.keptFiles("kept-")
	for _, name := range files[:max(0, len(files)-maxKeptFiles)] {
		path := filepath.Join(a.dir, name)
		info, err := os.Lstat(path)
		if err != nil || info.Size() < 32<<10 {
			continue
		}
		if items, err := a.readKept(name); err == nil && replaceFile(path, encoded(keptFile{Items: items})) == nil {
			_ = os.Chtimes(path, info.ModTime(), info.ModTime())
		}
	}
	files = a.keptFiles("read-")
	for _, name := range files[:max(0, len(files)-maxKeptFiles)] {
		if !slices.Contains(offered, "kept-"+strings.TrimPrefix(name, "read-")) {
			_ = os.Remove(filepath.Join(a.dir, name))
		}
	}
}

// readKept returns only the words. The desks stay on this device.
func (a *app) readKept(name string) ([]leftover, error) {
	file, err := a.openKept(name)
	return file.Items, err
}

func (a *app) openKept(name string) (file keptFile, err error) {
	if !keptName.MatchString(name) {
		return file, errSave
	}
	return loadKept(filepath.Join(a.dir, name))
}

func loadKept(path string) (file keptFile, err error) {
	f, err := os.Open(path)
	if err != nil {
		return file, errSave
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 3*syncBody))
	if err != nil || json.Unmarshal(raw, &file) != nil || len(file.Items) == 0 {
		return keptFile{}, errSave
	}
	return file, nil
}

// noteKept stores displaced text before the page commits its replacement.
func (a *app) noteKept(raw string) error {
	var note leftover
	if json.Unmarshal([]byte(raw), &note) != nil || !deskDate(note.Day) || note.Text == "" || deskUTF16Len(note.Text) > maxNote {
		return errSave
	}
	kind := "note"
	if note.Kind == "priority" {
		if deskUTF16Len(note.Text) > 56 {
			return errSave
		}
		kind = note.Kind
	}
	items := []leftover{{Kind: kind, Day: note.Day, Text: note.Text}}
	id := fingerprint(encoded(items))
	name := "kept-" + id[:12] + "-" + id[12:24] + ".json"
	if a.knowsKept(name) {
		return nil
	}
	return replaceFile(filepath.Join(a.dir, name), encoded(keptFile{Items: items, Here: true}))
}

// takeKept stores what the other device had to leave out, so both can show it.
func (a *app) takeKept(name string, raw []byte) error {
	var file keptFile
	if !keptName.MatchString(name) {
		return errSave
	}
	if a.knowsKept(name) {
		return nil
	}
	if json.Unmarshal(raw, &file) != nil || len(file.Items) == 0 {
		return errSave
	}
	return replaceFile(filepath.Join(a.dir, name), encoded(keptFile{Items: file.Items}))
}

func (a *app) knowsKept(name string) bool {
	for _, file := range []string{name, putAway(name)} {
		if _, err := os.Lstat(filepath.Join(a.dir, file)); err == nil {
			return true
		}
	}
	return false
}

// serveKept answers the page. An empty body asks for everything there is to
// tell. A name puts that entry away. A day and a text add one.
func (a *app) serveKept(w http.ResponseWriter, name string) {
	if strings.HasPrefix(name, "{") {
		if a.noteKept(name) != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if name == rebuiltMark {
		if err := os.Remove(filepath.Join(a.dir, name)); err != nil && !os.IsNotExist(err) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		a.rebuilt.Store(false)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if name != "" {
		a.keptMu.Lock()
		defer a.keptMu.Unlock()
		if !keptName.MatchString(name) || store.Rename(filepath.Join(a.dir, name), filepath.Join(a.dir, putAway(name))) != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	type entry struct {
		Name  string     `json:"name"`
		Items []leftover `json:"items"`
	}
	kept := []entry{}
	for _, name := range a.keptNames() {
		items, err := a.readKept(name)
		if err != nil {
			// The names of unreadable files still tell the person to look.
			items = []leftover{{Kind: "desk"}}
		}
		kept = append(kept, entry{name, items})
	}
	// Days left before the pairing ends, once that is close.
	days := -1
	ends := a.link().ends
	if left := time.Until(ends); !ends.IsZero() && left < 30*24*time.Hour {
		days = max(0, int(left/(24*time.Hour)))
	}
	json.NewEncoder(w).Encode(map[string]any{"kept": kept, "pairDays": days})
}
