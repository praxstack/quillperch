package main

import (
	"bytes"
	"cmp"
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
	// Was holds the texts that an edit of an archived day replaced.
	Was map[string][]oldText `json:"was,omitempty"`
	// Late holds the part of History that came after the day had moved, under
	// the block that it was counted for. So no block counts twice.
	Late map[string]map[string]int64 `json:"late,omitempty"`
}

// oldText is an earlier text of a note. N counts the edits before it.
type oldText struct {
	N    int64  `json:"n"`
	Text string `json:"text"`
}

// Enough to tell an edit from a second note after a long time apart. The bytes
// keep a year of full notes, each with its earlier texts, under maxYear.
const maxOldTexts = 64
const maxOldBytes = 36 << 10

// oldYears holds days by year.
type oldYears map[string]oldYear

type yearFile struct {
	Year     string  `json:"year"`
	Record   oldYear `json:"record"`
	Checksum string  `json:"checksum"`
}

var yearName = regexp.MustCompile("^[0-9]{4}$")

func emptyYear() oldYear {
	return oldYear{map[string]string{}, map[string]int64{}, map[string][]oldText{}, map[string]map[string]int64{}}
}

func (y oldYears) year(day string) oldYear {
	name := day[:4]
	if _, ok := y[name]; !ok {
		y[name] = emptyYear()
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
	return ok && (rest == "" || start == "" || !inWord(next))
}

func inWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

// dayNote is a note with the texts that came before it.
type dayNote struct {
	text string
	was  []oldText
}

func (d dayNote) n() int64 {
	n := int64(0)
	for _, old := range d.was {
		n = max(n, old.N+1)
	}
	return n
}

func (d dayNote) had(text string) bool {
	return slices.ContainsFunc(d.was, func(old oldText) bool { return old.Text == text })
}

// replaces reports whether d is an edit of other. The same words can come back
// later, and then an edit of the earlier ones does not replace them.
func (d dayNote) replaces(other dayNote) bool {
	return slices.ContainsFunc(d.was, func(old oldText) bool { return old.Text == other.text && old.N >= other.n() })
}

// after makes d come after the given notes. The list is the same on both
// devices, in whatever order they join.
func (d dayNote) after(notes ...dayNote) dayNote {
	n, all := int64(0), slices.Clone(d.was)
	for _, note := range notes {
		n = max(n, note.n())
	}
	for _, note := range notes {
		all = append(all, note.was...)
		if note.text != d.text {
			all = append(all, oldText{n, note.text})
		}
	}
	slices.SortFunc(all, func(x, y oldText) int {
		return cmp.Or(cmp.Compare(y.N, x.N), strings.Compare(x.Text, y.Text))
	})
	d.was = nil
	size := 0
	for _, old := range all {
		if old.Text == d.text || d.had(old.Text) {
			continue
		}
		if size += len(old.Text); len(d.was) == maxOldTexts || size > maxOldBytes {
			break
		}
		d.was = append(d.was, old)
	}
	return d
}

// joinDay lets an edit replace the text it was made from. Two edits made apart
// are put together, with the text both came from as the guide.
func joinDay(x, y dayNote) dayNote {
	switch {
	case x.text == y.text:
		return x.after(y)
	case x.replaces(y):
		return dayNote{x.text, append(slices.Clone(x.was), y.was...)}.after()
	case y.replaces(x):
		return dayNote{y.text, append(slices.Clone(y.was), x.was...)}.after()
	}
	if x.text > y.text {
		x, y = y, x
	}
	for _, old := range x.after().was { // the newest first
		if old.Text != "" && y.had(old.Text) {
			return dayNote{text: joinNote(old.Text, y.text, x.text)}.after(x, y)
		}
	}
	text := joinNotes(x.text, y.text)
	if head := sameLines(x.text, y.text); head != "" && len(text) > len(x.text)+len(y.text) {
		text = joinNote(head, y.text, x.text)
	}
	return dayNote{text: text}.after(x, y)
}

// sameLines returns the whole lines that both notes begin with.
func sameLines(x, y string) string {
	at := 0
	for at < min(len(x), len(y)) && x[at] == y[at] {
		at++
	}
	for at > 0 && (!lineEdge(x, at) || !lineEdge(y, at)) {
		at--
	}
	return x[:at]
}

func (y oldYear) note(day string) dayNote { return dayNote{y.Journal[day], y.Was[day]} }

func (y oldYear) setNote(day string, note dayNote) {
	y.Journal[day] = note.text
	delete(y.Was, day)
	if len(note.was) > 0 {
		y.Was[day] = note.was
	}
}

func (y oldYear) late(day string) int64 {
	sum := int64(0)
	for _, minutes := range y.Late[day] {
		sum += minutes
	}
	return sum
}

// addMinutes joins what two devices hold for a day. Without a list of late
// blocks on both sides, the larger number may already hold them.
func (y oldYear) addMinutes(day string, from oldYear) {
	total := max(y.History[day], from.History[day])
	if len(from.Late[day]) > 0 {
		early := max(y.History[day]-y.late(day), from.History[day]-from.late(day))
		both := len(y.Late[day]) > 0
		if !both {
			y.Late[day] = map[string]int64{}
		}
		for block, minutes := range from.Late[day] {
			y.Late[day][block] = max(y.Late[day][block], minutes)
		}
		if both {
			total = early + y.late(day)
		}
	}
	y.History[day] = total
}

// join adds days. Joining the same days again changes nothing.
func (y oldYears) join(more oldYears) {
	for _, from := range more {
		for day := range from.Journal {
			kept, note := y.year(day), from.note(day)
			if _, there := kept.Journal[day]; there {
				note = joinDay(kept.note(day), note)
			}
			kept.setNote(day, note)
		}
		for day := range from.History {
			y.year(day).addMinutes(day, from)
		}
	}
}

// editedFrom marks the notes that differ from an earlier text as edits of it,
// and adds late minutes to the earlier ones.
func (y oldYears) editedFrom(before oldYears) oldYears {
	for name, days := range y {
		for day, text := range days.Journal {
			if old, there := before[name].Journal[day]; there && old != text {
				days.setNote(day, dayNote{text: text}.after(before[name].note(day)))
			}
		}
		for day, blocks := range days.Late {
			old := before[name]
			minutes := max(old.History[day], days.History[day]-days.late(day))
			for block, more := range blocks {
				if _, there := old.Late[day][block]; !there {
					minutes += more
				}
			}
			for block, more := range old.Late[day] {
				blocks[block] = more
			}
			days.History[day] = minutes
		}
	}
	return y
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
	// The other device may hold these days without a block that counted here.
	for _, b := range endedIn(s) {
		day := deskDay(b.End)
		if days, there := taken[day[:4]]; there && b.Counted && b.Credit > 0 && days.late(day)+b.Credit <= days.History[day] {
			if days.Late[day] == nil {
				days.Late[day] = map[string]int64{}
			}
			days.Late[day][b.ID] = b.Credit
		}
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
	for day, texts := range days.Was {
		if _, there := days.Journal[day]; !there || len(texts) == 0 || len(texts) > maxOldTexts {
			return false
		}
		for _, old := range texts {
			if old.N < 0 || old.N > 1<<40 {
				return false
			}
		}
	}
	for day, blocks := range days.Late {
		if len(blocks) == 0 {
			return false
		}
		rest := days.History[day]
		for _, minutes := range blocks {
			if minutes <= 0 || minutes > rest {
				return false
			}
			rest -= minutes
		}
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
	if file.Record.Was == nil {
		file.Record.Was = map[string][]oldText{}
	}
	if file.Record.Late == nil {
		file.Record.Late = map[string]map[string]int64{}
	}
	return file.Record, nil
}

// storeYears adds days to the files. It succeeds only when every one of them
// can be read back. A damaged file is set aside under another name, never
// written over.
func storeYears(dir string, more oldYears) error { return changeYears(dir, more, false) }

// changeYears can also take the notes as edits of what the files hold.
func changeYears(dir string, more oldYears, edits bool) error {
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
		if edits {
			days = oldYears{year: days}.editedFrom(kept)[year]
		}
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
		kept := emptyYear()
		for day, note := range days.Journal {
			if now, ok := live[name].Journal[day]; !ok || now != note {
				kept.setNote(day, days.note(day))
			}
		}
		for day, minutes := range days.History {
			if now, ok := live[name].History[day]; !ok || now < minutes {
				kept.addMinutes(day, days)
			}
		}
		if len(kept.Journal)+len(kept.History) > 0 {
			rest[name] = kept
		}
	}
	return rest
}

// fileOld moves edits of archived days from the coming desk to the year files,
// where they replace what stood there. It reports whether there were any.
func (a *app) fileOld(state, next json.RawMessage) (json.RawMessage, bool, error) {
	var before, s fields
	if !deskDecode(state, &before) || before[archiveFeature] == nil || !deskDecode(next, &s) {
		return next, false, nil
	}
	moved := s.takeOld(archivedTo(before))
	if len(moved) == 0 {
		return next, false, nil
	}
	past := before.takeOld(archivedTo(before))
	for name, days := range moved {
		for day, minutes := range days.History {
			if more := minutes - past[name].History[day]; more > 0 {
				days.Late[day] = lateBlocks(before, s, day, more)
			}
		}
	}
	return encoded(s), true, changeYears(a.dir, moved, true)
}

// lateBlocks names the blocks that an edit counted for a day. The desk's own
// timer has no name, but only one ends at a time.
func lateBlocks(before, s fields, day string, minutes int64) map[string]int64 {
	blocks, was := map[string]int64{}, endedIn(before)
	for _, b := range endedIn(s) {
		new := b.Counted && !slices.Contains(was, b)
		if new && b.Credit > 0 && b.Credit <= minutes && deskDay(b.End) == day {
			blocks[b.ID] = b.Credit
			minutes -= b.Credit
		}
	}
	if minutes > 0 {
		blocks[fmt.Sprint("timer ", integer(before["end"]))] = minutes
	}
	return blocks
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
// in a merge, but in the year files only the larger number would stay.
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
		return next, changeYears(a.dir, moved, true)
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
	days.Was, days.Late = nil, nil // only sync needs these
	json.NewEncoder(w).Encode(days)
}
