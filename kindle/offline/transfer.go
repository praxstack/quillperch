package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kindle-desk/panel/internal/store"
)

// Format 1 holds the desk alone. Format 2 adds the pictures it names, under the
// same checksum. A desk without pictures still exports as format 1. Format 3 adds
// the years that left the desk, with or without pictures.
type transferRecord struct {
	Format   string            `json:"format"`
	SavedMs  int64             `json:"savedMs"`
	State    json.RawMessage   `json:"state"`
	Pictures map[string][]byte `json:"pictures,omitempty"`
	Archive  oldYears          `json:"archive,omitempty"`
	// left holds notes that a corrected date makes too long for the desk.
	left []leftover
}

const maxTransfer = 8 << 20

// Room for every listed picture, a chosen one outside the list, in base64, and
// more than fifty archived years.
const maxBackup = maxTransfer + (maxWallpapers+1)*(maxAsset/3*4+128) + 32<<20

type portable struct {
	Record   transferRecord `json:"record"`
	Checksum string         `json:"checksum"`
}
type preview struct {
	SavedMs                                             int64
	Digest                                              string
	Day, Today                                          string
	Priorities, Entries, Cards, Events, Drafts, Seconds int
	Minutes                                             int64
	Legacy, Interrupted, Rest                           bool
	// Pictures in the file, and pictures the desk names that it lacks.
	Pictures, MissingPictures int
	// Years in the file that had left the desk.
	ArchivedYears int
}

func fingerprint(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func writeBackup(file string, data []byte) error {
	// Exclusive creation prevents replacing a previous export or following a link.
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(file))
	if err != nil {
		return err
	}
	if err = errors.Join(syncFolder(parent), parent.Close()); err != nil {
		return err
	}
	p, _, err := inspectDesk(file)
	if err != nil || p.Digest != fingerprint(data) {
		return store.ErrInvalid
	}
	return nil
}

func exportDesk(dir, file string, at time.Time) error {
	if err := checkExportLocation(dir, file); err != nil {
		return err
	}
	db, err := store.Open(dir)
	if err != nil {
		return err
	}
	r, ok := readRecord(db.View())
	if !ok {
		return store.ErrInvalid
	}
	old, err := allYears(dir)
	if err != nil {
		return err
	}
	return exportRecord(dir, r.State, old, file, at)
}
func exportRecord(dir string, state []byte, old oldYears, file string, at time.Time) error {
	held := map[string][]byte{}
	for _, id := range pictures(state) {
		// A picture may not have arrived yet. The preview counts what is missing.
		if data, err := getAsset(dir, id); err == nil && validAsset(data) {
			held[id] = data
		}
	}
	data, err := backupBytes(state, at, held, old.besides(state))
	if err != nil {
		return err
	}
	return writeBackup(file, data)
}

// portableBytes is the desk alone, as linked Macs exchange it.
func portableBytes(state []byte, at time.Time) ([]byte, error) {
	return backupBytes(state, at, nil, nil)
}
func backupBytes(state []byte, at time.Time, held map[string][]byte, old oldYears) ([]byte, error) {
	record := transferRecord{SavedMs: at.UnixMilli(), State: state, Pictures: held, Archive: old}
	record.Format = record.format()
	body, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	backup := portable{record, fingerprint(body)}
	if !backup.sound() {
		return nil, store.ErrInvalid
	}
	return json.Marshal(backup)
}

func (r transferRecord) format() string {
	if len(r.Archive) > 0 {
		return "pixel-companion/3"
	} else if len(r.Pictures) > 0 {
		return "pixel-companion/2"
	}
	return "pixel-companion/1"
}

// sound checks the desk and its limits alone, then each picture and old year.
func (b portable) sound() bool {
	format, held, old := b.Record.format(), b.Record.Pictures, b.Record.Archive
	b.Record.Pictures, b.Record.Archive = nil, nil
	slim, err := json.Marshal(b)
	if err != nil || !store.ValidDocument(slim) {
		return false
	}
	if b.Record.Format != format || len(held) > maxWallpapers+1 || !old.sound() {
		return false
	}
	named := map[string]bool{}
	for _, id := range pictures(b.Record.State) {
		named[id] = true
	}
	for id, data := range held {
		if !named[id] || fingerprint(data) != id || !validAsset(data) {
			return false
		}
	}
	return true
}

func readTransfer(file string) ([]byte, error) {
	raw, err := readBounded(file, maxTransfer)
	if err != nil || !store.ValidDocument(raw) {
		return nil, store.ErrInvalid
	}
	return raw, nil
}
func readBounded(file string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|noFollow|noWait, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, store.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, store.ErrInvalid
	}
	return raw, nil
}

func legacyState(data []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return nil, store.ErrInvalid
	}
	// Never carry the old Mac's authorization or pending disconnect into a new desk.
	delete(fields, "disconnectPending")
	fields["pixelDefaultApplied"] = json.RawMessage("true")
	if v, ok := fields["sun"]; ok {
		var daily map[string]json.RawMessage
		if !deskDecode(v, &daily) {
			return nil, store.ErrInvalid
		}
		// Public weather is transient. Preserve only date-matched daylight fields.
		for _, name := range []string{"temperature_2m", "precipitation_probability_max"} {
			delete(daily, name)
		}
		if len(daily) == 0 {
			delete(fields, "sun")
		} else {
			filtered, err := json.Marshal(daily)
			if err != nil {
				return nil, err
			}
			fields["sun"] = filtered
		}
	}
	return json.Marshal(fields)
}

func inspectDesk(file string) (preview, []byte, error) {
	p, raw, _, err := inspectBackup(file)
	return p, raw, err
}
func inspectBackup(file string) (preview, []byte, transferRecord, error) {
	data, err := readBounded(file, maxBackup)
	if err != nil {
		return preview{}, nil, transferRecord{}, err
	}
	return inspectPictures(data)
}
func inspectBytes(data []byte) (preview, []byte, error) {
	p, raw, _, err := inspectPictures(data)
	return p, raw, err
}

// inspectPictures also returns the record, with its pictures and old years checked.
func inspectPictures(data []byte) (preview, []byte, transferRecord, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return preview{}, nil, transferRecord{}, store.ErrInvalid
	}
	var backup portable
	if _, ok := fields["record"]; ok {
		if json.Unmarshal(data, &backup) != nil || !backup.sound() {
			return preview{}, nil, transferRecord{}, store.ErrInvalid
		}
	} else if !store.ValidDocument(data) {
		return preview{}, nil, transferRecord{}, store.ErrInvalid
	}
	p, raw, err := inspectState(data, fields, backup)
	if err != nil {
		return p, nil, transferRecord{}, err
	}
	p.Pictures = len(backup.Record.Pictures)
	p.MissingPictures = len(pictures(raw)) - p.Pictures
	p.ArchivedYears = len(backup.Record.Archive)
	// A day can be on the desk as well. It counts once.
	var live struct {
		Journal map[string]string
		History map[string]int64
	}
	if json.Unmarshal(raw, &live) != nil {
		return p, nil, transferRecord{}, store.ErrInvalid
	}
	for _, days := range backup.Record.Archive {
		for day := range days.Journal {
			if _, there := live.Journal[day]; !there {
				p.Entries++
			}
		}
		for day, minutes := range days.History {
			p.Minutes += max(0, minutes-live.History[day])
		}
	}
	return p, raw, backup.Record, nil
}
func inspectState(data []byte, fields map[string]json.RawMessage, backup portable) (preview, []byte, error) {
	var err error
	var p preview
	var raw []byte
	var saved int64
	if _, ok := fields["record"]; ok {
		if backup.Record.SavedMs <= 0 || backup.Record.SavedMs >= 253402300800000 {
			return p, nil, store.ErrInvalid
		}
		body, err := json.Marshal(backup.Record)
		if err != nil || fingerprint(body) != backup.Checksum {
			return p, nil, store.ErrInvalid
		}
		canonical, err := json.Marshal(backup)
		if err != nil || !bytes.Equal(canonical, data) {
			return p, nil, store.ErrInvalid
		}
		saved = backup.Record.SavedMs
		p.SavedMs = saved
		raw = backup.Record.State
	} else {
		p.Legacy = true
		raw, err = legacyState(data)
		if err != nil {
			return p, nil, err
		}
	}
	if !validDesk(raw) {
		return p, nil, store.ErrInvalid
	}
	var source struct {
		Day           string
		Tasks         []string
		History       map[string]int
		Journal       map[string]string
		Events, Extra []json.RawMessage
		Drafts        map[string]json.RawMessage
		Rest          bool
		End           int64
	}
	if json.Unmarshal(raw, &source) != nil {
		return p, nil, store.ErrInvalid
	}
	paused, err := pausedCopy(raw, saved)
	if err != nil || !validDesk(paused) || len(paused) > maxDesk {
		return p, nil, store.ErrInvalid
	}
	var timer struct{ Left int }
	if json.Unmarshal(paused, &timer) != nil {
		return p, nil, store.ErrInvalid
	}
	p.Seconds = timer.Left
	p.Rest = source.Rest
	p.Interrupted = source.End > 0
	p.Digest = fingerprint(data)
	p.Day = source.Day
	p.Today = time.Now().Format("2006-01-02")
	for _, t := range source.Tasks {
		if t != "" {
			p.Priorities++
		}
	}
	for _, n := range source.History {
		p.Minutes += int64(n)
	}
	p.Entries = len(source.Journal)
	p.Cards = len(source.Extra)
	p.Events = len(source.Events)
	p.Drafts = len(source.Drafts)
	return p, paused, nil
}

func restoreDesk(file, dir, digest string) error {
	p, raw, record, err := inspectBackup(file)
	if err != nil || digest != p.Digest {
		return store.ErrInvalid
	}
	return restoreVerified(dir, raw, record)
}

// Deliberate recovery for a previously accepted future day. Only a fresh
// copy can be rebased. Keep all dated history, plans, reviews and drafts.
func restoreCurrent(file, dir, approval string) error {
	p, raw, record, err := inspectBackup(file)
	if err != nil || p.Day <= p.Today || approval != p.Digest+":"+p.Today {
		return store.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	fields["day"], _ = json.Marshal(p.Today)
	fields["count"] = json.RawMessage("0")
	fields["done"] = json.RawMessage("[]")
	// A day that ran ahead may have moved the present into the archive.
	if archivedTo(fields) >= p.Today[:4] {
		record.Archive, record.left = bringBack(fields, record.Archive, p.Today[:4])
	}
	delete(fields, "clockHold")
	delete(fields, "lastTrustedMs")
	updated, err := json.Marshal(fields)
	if err != nil || !validDesk(updated) {
		return store.ErrInvalid
	}
	return restoreVerified(dir, updated, record)
}

// bringBack puts the years from this one on back into the desk. The older ones
// stay in the archive, and the desk goes on knowing about them.
func bringBack(s fields, archive oldYears, this string) (oldYears, []leftover) {
	present, older, last := s.takeOld("9999-12-31"), oldYears{}, ""
	for year, days := range archive {
		if year >= this {
			present.join(oldYears{year: days})
		} else {
			older[year], last = days, max(last, year)
		}
	}
	journal, history := map[string]string{}, map[string]int64{}
	for _, days := range present {
		maps.Copy(journal, days.Journal)
		maps.Copy(history, days.History)
	}
	var left []leftover
	for _, day := range slices.Sorted(maps.Keys(journal)) {
		// Joined from two. The desk shows the whole note until it is put away.
		if note := journal[day]; deskUTF16Len(note) > maxNote {
			left = append(left, leftover{Kind: "note", Day: day, Text: note})
			journal[day] = shorten(note, maxNote)
		}
	}
	s["journal"], s["history"] = encoded(journal), encoded(history)
	delete(s, archiveFeature)
	if last != "" {
		s[archiveFeature] = encoded(last + "-12-31")
	}
	return older, left
}

// Only an explicit desktop operation may stage a blank reader copy.
// Never write into a desk, including through an ancestor directory alias.
func emptyReaderCopy(dir string, at time.Time) error {
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || !strings.HasPrefix(filepath.Base(dir), "Reader Copy ") {
		return store.ErrInvalid
	}
	parent := filepath.Dir(dir)
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() {
		return store.ErrInvalid
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	for {
		for _, name := range []string{"state.A", "state.B", "display.pending"} {
			if _, err := os.Lstat(filepath.Join(parent, name)); !os.IsNotExist(err) {
				return store.ErrInvalid
			}
		}
		if parent == filepath.Dir(parent) {
			break
		}
		parent = filepath.Dir(parent)
	}
	raw := newDesk(at)
	if !validDesk(raw) {
		return store.ErrInvalid
	}
	return createVerified(dir, raw)
}

// restoreVerified makes a desk with its pictures and its old years. It gets its
// name last, so nobody opens a copy that lacks some of them as complete.
func restoreVerified(dir string, raw []byte, record transferRecord) error {
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		return store.ErrInvalid
	}
	parent := filepath.Dir(dir)
	staged := filepath.Join(parent, ".restoring-"+secret()[:12])
	if err := fillRestored(staged, raw, record); err != nil {
		return errors.Join(err, os.RemoveAll(staged))
	}
	if err := store.Rename(staged, dir); err != nil {
		return errors.Join(err, os.RemoveAll(staged))
	}
	if err := syncPath(parent); err != nil {
		return errors.Join(err, os.RemoveAll(dir)) // the answer is that nothing changed
	}
	return nil
}

func fillRestored(dir string, raw []byte, record transferRecord) error {
	if err := createVerified(dir, raw); err != nil {
		return err
	}
	if err := storeYears(dir, record.Archive); err != nil {
		return err
	}
	for id, data := range record.Pictures {
		saved, err := putAsset(dir, data)
		if err == nil && saved != id {
			err = store.ErrInvalid
		}
		if err == nil {
			_, err = getAsset(dir, id)
		}
		if err != nil {
			return err
		}
	}
	if len(record.Pictures) > 0 {
		if err := errors.Join(syncPath(filepath.Join(dir, "assets")), syncPath(dir)); err != nil {
			return err
		}
	}
	id := fingerprint(raw)
	return (&app{dir: dir}).keepLeft(deskCopy{ID: id}, deskCopy{ID: id}, record.left)
}

func createVerified(dir string, raw []byte) error {
	_, err := store.Create(dir, raw)
	if err != nil {
		return err
	}
	restored, err := store.Open(dir)
	if err != nil {
		return err
	}
	if !bytes.Equal(restored.View().Payload, raw) {
		return store.ErrRecovery
	}
	return nil
}

func transfer(action, dir, file, digest string) error {
	switch action {
	case "salvage":
		return salvage(dir, file, time.Now())
	case "export":
		return exportDesk(dir, file, time.Now())
	case "preview":
		p, _, err := inspectDesk(file)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(p)
	case "restore-current":
		return restoreCurrent(file, dir, digest)
	case "adopt": // file is the copy, digest the name for the desk it replaces
		if filepath.Dir(file) != dir {
			return store.ErrInvalid
		}
		return adopt(dir, adoption{filepath.Base(file), digest})
	case "restore":
		return restoreDesk(file, dir, digest)
	}
	return store.ErrInvalid
}

func pausedCopy(raw []byte, savedMs int64) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New("invalid object")
	}
	if savedMs < 0 {
		return nil, errors.New("invalid savedMs")
	}
	var dur, left int64

	if json.Unmarshal(m["duration"], &dur) != nil || dur < 1 || dur > maxMinutes ||
		json.Unmarshal(m["left"], &left) != nil {
		return nil, errors.New("invalid timer")
	}
	r, ok := m["end"]
	if !ok || string(r) == "null" {
		return raw, nil
	}
	var end int64
	if err := json.Unmarshal(r, &end); err != nil {
		return nil, errors.New("invalid end")
	}
	if end <= 0 {
		return raw, nil
	}
	delete(m, "end")
	if savedMs == 0 {
		left = dur * 60
	} else {
		ms := end - savedMs
		if ms > 0 {
			left = min((ms-1)/1000+1, dur*60)
		} else {
			left = 0
		}
	}
	m["left"], _ = json.Marshal(left)
	m["localSelected"] = json.RawMessage("true")
	return json.Marshal(m)
}
