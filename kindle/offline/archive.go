package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kindle-desk/panel/internal/store"
)

// Notes and study minutes are kept for good, so a desk grows every day until
// it reaches maxDesk and refuses every edit. Before that, whole old years move
// to files beside the desk, one for each year. The shared field "archived" is
// the last day that moved. Both devices then keep those days out of the desk.
//
// A year is written, synced and read back before the desk lets go of it. After
// a crash in between, both hold the same days, and the next pass sees that.
const archiveFeature = "archived"

// The desk is trimmed once it passes the first size, down to the second. This
// year and the one before always stay.
const archiveAbove = 3 << 20
const archiveBelow = 2 << 20

// A year of full notes in any script is under 5 MB.
const maxYear = 16 << 20

type oldYear struct {
	Journal map[string]string `json:"journal"`
	History map[string]int64  `json:"history"`
}

// oldYears holds days by year.
type oldYears map[string]oldYear

type yearFile struct {
	Year     string  `json:"year"`
	Record   oldYear `json:"record"`
	Checksum string  `json:"checksum"`
}

var yearName = regexp.MustCompile("^[0-9]{4}$")

func (y oldYears) year(day string) oldYear {
	name := day[:4]
	if _, ok := y[name]; !ok {
		y[name] = oldYear{map[string]string{}, map[string]int64{}}
	}
	return y[name]
}

// joinNotes keeps the text of both. A part, up to an empty line, that goes on
// where the other one ends takes its place, so an edit that arrives twice is
// kept once. Anything else that differs stays as a part of its own.
func joinNotes(old, note string) string {
	parts, more := strings.Split(old, "\n\n"), strings.Split(note, "\n\n")
	within := func(some, all []string) bool {
		return !slices.ContainsFunc(some, func(part string) bool {
			return !slices.ContainsFunc(all, func(other string) bool { return goesOn(part, other) })
		})
	}
	// Whole first, so both devices end with the same text in the same order.
	if within(more, parts) {
		return old
	}
	if within(parts, more) {
		return note
	}
	for _, part := range more {
		if slices.ContainsFunc(parts, func(other string) bool { return goesOn(part, other) }) {
			continue
		}
		if i := slices.IndexFunc(parts, func(other string) bool { return goesOn(other, part) }); i >= 0 {
			parts[i] = part
		} else {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "\n\n")
}

// goesOn reports whether text is start, or start and more words.
func goesOn(start, text string) bool {
	rest, ok := strings.CutPrefix(text, start)
	next, _ := utf8.DecodeRuneInString(rest)
	return ok && (rest == "" || start == "" || !unicode.IsLetter(next) && !unicode.IsDigit(next) && !unicode.IsMark(next))
}

// join adds days. Words that differ are all kept, and joining the same days
// again changes nothing.
func (y oldYears) join(more oldYears) {
	for _, from := range more {
		for day, note := range from.Journal {
			kept := y.year(day).Journal
			kept[day] = joinNotes(kept[day], note)
		}
		for day, minutes := range from.History {
			kept := y.year(day).History
			kept[day] = max(kept[day], minutes)
		}
	}
}

func archivedTo(s fields) string {
	day, _ := deskString(s[archiveFeature])
	return day
}

func validArchived(raw json.RawMessage) bool {
	day, ok := deskString(raw)
	return ok && deskDate(day) && strings.HasSuffix(day, "-12-31")
}

// takeOld removes the days up to and including last from a desk.
func (s fields) takeOld(last string) oldYears {
	taken := oldYears{}
	var journal map[string]string
	var history map[string]int64
	deskDecode(s["journal"], &journal)
	deskDecode(s["history"], &history)
	for day, note := range journal {
		if day <= last {
			taken.year(day).Journal[day] = note
			delete(journal, day)
		}
	}
	for day, minutes := range history {
		if day <= last {
			taken.year(day).History[day] = minutes
			delete(history, day)
		}
	}
	if len(taken) == 0 {
		return taken
	}
	if journal != nil {
		s["journal"] = encoded(journal)
	}
	if history != nil {
		s["history"] = encoded(history)
	}
	return taken
}

func yearPath(dir, year string) string { return filepath.Join(dir, "archive", year+".json") }

func yearBytes(year string, days oldYear) []byte {
	return encoded(yearFile{year, days, fingerprint(encoded(days))})
}

func soundYear(year string, days oldYear) bool {
	if !yearName.MatchString(year) || days.Journal == nil || days.History == nil {
		return false
	}
	for day := range days.Journal {
		if !deskDate(day) || day[:4] != year {
			return false
		}
	}
	for day, minutes := range days.History {
		if !deskDate(day) || day[:4] != year || minutes < 0 {
			return false
		}
	}
	return true
}

// loadYear reports ErrInvalid only for a file that was read and found wrong.
func loadYear(dir, year string) (oldYear, error) {
	f, err := os.Open(yearPath(dir, year))
	if err != nil {
		return oldYear{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxYear+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return oldYear{}, err
	}
	return parseYear(year, raw)
}

func parseYear(year string, raw []byte) (oldYear, error) {
	var file yearFile
	if len(raw) > maxYear || json.Unmarshal(raw, &file) != nil || file.Year != year || !soundYear(year, file.Record) || !bytes.Equal(raw, yearBytes(year, file.Record)) {
		return oldYear{}, store.ErrInvalid
	}
	return file.Record, nil
}

// storeYears adds days to the files. It succeeds only when every one of them
// can be read back. A damaged file is set aside under another name, never
// written over.
func storeYears(dir string, more oldYears) error {
	if len(more) == 0 {
		return nil
	}
	folder := filepath.Join(dir, "archive")
	if err := os.Mkdir(folder, 0700); err == nil {
		d, err := os.Open(dir)
		if err != nil || errors.Join(syncFolder(d), d.Close()) != nil {
			return errSave
		}
	} else if info, e := os.Lstat(folder); e != nil || !info.IsDir() {
		return errSave
	}
	for year, days := range more {
		kept := oldYears{}
		old, err := loadYear(dir, year)
		switch {
		case err == nil:
			kept[year] = old
		case errors.Is(err, store.ErrInvalid):
			aside := filepath.Join(folder, "damaged-"+year+"-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".json")
			if store.Rename(yearPath(dir, year), aside) != nil {
				return errSave
			}
		case !os.IsNotExist(err):
			return errSave
		}
		before := yearBytes(year, kept[year])
		kept.join(oldYears{year: days})
		after := yearBytes(year, kept[year])
		if bytes.Equal(before, after) {
			// An earlier try may have failed after the file got its name.
			d, err := os.Open(folder)
			if err != nil || errors.Join(syncFolder(d), d.Close()) != nil {
				return errSave
			}
			continue
		}
		if len(after) > maxYear || replaceFile(yearPath(dir, year), after) != nil {
			return errSave
		}
		if saved, err := loadYear(dir, year); err != nil || !bytes.Equal(yearBytes(year, saved), after) {
			return errSave
		}
	}
	return nil
}

// archivedYears lists the years beside a desk, newest first. Only a missing
// folder means that there are none.
func archivedYears(dir string) ([]string, error) {
	folder := filepath.Join(dir, "archive")
	entries, err := os.ReadDir(folder)
	if err != nil {
		// Windows also says "not found" about a file in the folder's place.
		if _, there := os.Lstat(folder); !os.IsNotExist(there) {
			return nil, err
		}
	}
	years := []string{}
	for _, entry := range entries {
		if year, ok := strings.CutSuffix(entry.Name(), ".json"); ok && yearName.MatchString(year) {
			years = append(years, year)
		}
	}
	slices.Sort(years)
	slices.Reverse(years)
	return years, nil
}

// allYears reads the whole archive. A backup must not leave a year out without
// a word, so one unreadable year fails it.
func allYears(dir string) (oldYears, error) {
	all := oldYears{}
	years, err := archivedYears(dir)
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}
	for _, year := range years {
		days, err := loadYear(dir, year)
		if err != nil {
			return nil, fmt.Errorf("archive year %s: %w", year, err)
		}
		all[year] = days
	}
	return all, nil
}

// besides leaves out what the desk itself still holds. A trim that was cut off,
// or that ran between two reads, leaves days in both places.
func (y oldYears) besides(state json.RawMessage) oldYears {
	var s fields
	deskDecode(state, &s)
	live, rest := s.takeOld("9999-12-31"), oldYears{}
	for name, days := range y {
		kept := oldYear{map[string]string{}, map[string]int64{}}
		for day, note := range days.Journal {
			if now, ok := live[name].Journal[day]; !ok || joinNotes(now, note) != now {
				kept.Journal[day] = note
			}
		}
		for day, minutes := range days.History {
			if now, ok := live[name].History[day]; !ok || now < minutes {
				kept.History[day] = minutes
			}
		}
		if len(kept.Journal)+len(kept.History) > 0 {
			rest[name] = kept
		}
	}
	return rest
}

// trimmed moves the oldest years out of a desk until it is small enough.
func trimmed(raw json.RawMessage) (json.RawMessage, oldYears) {
	var s fields
	deskDecode(raw, &s)
	today, _ := deskString(s["day"])
	this, err := strconv.Atoi(today[:min(4, len(today))])
	if err != nil {
		return raw, nil
	}
	// A desk that once ran ahead must not take the present for an old year.
	this = min(this, time.Now().Year())
	moved, size := oldYears{}, len(raw)
	for _, year := range yearsIn(s) {
		if n, _ := strconv.Atoi(year); n > this-2 || size <= archiveBelow {
			break
		}
		last := year + "-12-31"
		moved.join(s.takeOld(last))
		s[archiveFeature] = encoded(max(last, archivedTo(s)))
		size = len(encoded(s))
	}
	if len(moved) == 0 {
		return raw, nil
	}
	return encoded(s), moved
}

// sound checks years that came in a backup file.
func (y oldYears) sound() bool {
	for year, days := range y {
		if !soundYear(year, days) || len(yearBytes(year, days)) > maxYear {
			return false
		}
	}
	return true
}

func yearsIn(s fields) []string {
	var journal map[string]string
	var history map[string]int64
	deskDecode(s["journal"], &journal)
	deskDecode(s["history"], &history)
	years := []string{}
	for day := range journal {
		years = append(years, day[:4])
	}
	for day := range history {
		years = append(years, day[:4])
	}
	slices.Sort(years)
	return slices.Compact(years)
}

// archiveOld trims a desk that comes near the limit. The other device has to
// understand it first, or the two could no longer share a desk. Both must also
// have agreed on a desk since they met: minutes that each earned alone add up
// in a merge, but in the year files only the larger number would stay. Minutes
// are only ever added to the present day, so old ones stay equal after that.
func (a *app) archiveOld() error {
	if a.link().status != nil && !a.peerArchives.Load() {
		return nil
	}
	r, err := a.current()
	if err != nil || len(r.State) <= archiveAbove || ready(r.State) != nil {
		return err
	}
	_, err = a.update(func(state json.RawMessage) (json.RawMessage, error) {
		if len(state) <= archiveAbove || ready(state) != nil {
			return state, nil
		}
		next, moved := trimmed(state)
		return next, storeYears(a.dir, moved)
	})
	return err
}

// meets notes at once when the other device cannot read a trimmed desk.
func (a *app) meets(features string) {
	if !understands(features, archiveFeature) {
		a.peerArchives.Store(false)
	}
}

// agrees is called when both devices hold the same desk.
func (a *app) agrees(features string) {
	if now := understands(features, archiveFeature); a.peerArchives.Swap(now) != now && now {
		select {
		case a.tidyNow <- struct{}{}:
		default:
		}
	}
}

func understands(features, name string) bool {
	return slices.ContainsFunc(strings.Split(features, ","), func(one string) bool { return strings.TrimSpace(one) == name })
}

// readable refuses to send a trimmed desk to a device that would take the
// missing years for its own to put back.
func readable(state json.RawMessage, features string) bool {
	var s fields
	return deskDecode(state, &s) && (s[archiveFeature] == nil || understands(features, archiveFeature))
}

// serveArchive lists the years, or gives the days of one.
func (a *app) serveArchive(w http.ResponseWriter, year string) {
	w.Header().Set("Content-Type", "application/json")
	if year == "" {
		years, err := archivedYears(a.dir)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"years": years})
		return
	}
	if !yearName.MatchString(year) {
		w.WriteHeader(422)
		return
	}
	days, err := loadYear(a.dir, year)
	if os.IsNotExist(err) {
		w.WriteHeader(404)
		return
	} else if err != nil {
		w.WriteHeader(503)
		return
	}
	json.NewEncoder(w).Encode(days)
}
