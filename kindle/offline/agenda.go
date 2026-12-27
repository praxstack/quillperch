package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"kindle-desk/panel/internal/store"
)

const maxAgenda = 256 << 10
const maxAgendaEvents = 300
const maxAgendaCalendars = 64
const agendaDays = 14
const daySeconds = 86400

var errAgenda = errors.New("calendar copy unavailable")
var agendaID = regexp.MustCompile("^[A-Za-z0-9._:-]{1,80}$")
var agendaRead = regexp.MustCompile("^[1-9][0-9]{0,11}$")

// agendaMore is announced by a device that takes a calendar's "read" time, an
// event's "also" list and the "off" mark. A reader from before refuses a copy that has them.
const agendaMore = "agendaMore"

var agendaMu sync.Mutex

// dropSharedCalendar removes the Mac's calendar copy from a Kindle that is no
// longer paired. Nothing would ever update it.
func (a *app) dropSharedCalendar() {
	if a.dialing != nil && os.Remove(agendaPath(a.dir)) == nil {
		a.calendars.Add(1)
		a.announce()
	}
}

// followPair follows the paired desk, if there is one.
func (a *app) followPair(home, listen string) {
	if home != "" {
		a.beginSync(home, listen)
	} else {
		a.dropSharedCalendar() // unpaired from the Mac while closed
	}
}

func agendaPath(dir string) string { return filepath.Join(dir, "agenda.json") }

// A name or title is one line of visible text.
func agendaText(raw json.RawMessage, max int) bool {
	s, ok := deskString(raw)
	return ok && strings.TrimSpace(s) != "" && deskUTF16Len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

// parseAgenda checks everything that does not depend on today's date, so a
// copy stays readable however long the Mac has been asleep.
func parseAgenda(data []byte) (int64, bool) {
	var m fields
	var asof int64
	var calendars, events []fields
	if len(data) > maxAgenda || !store.ValidDocument(data) || !deskDecode(data, &m) {
		return 0, false
	}
	// Calendars are ticked on the Mac, and the Mac may not read them now.
	if string(m["off"]) == "true" {
		delete(m, "off")
	}
	if !m.exact("asof", "calendars", "events") ||
		!deskDecode(m["asof"], &asof) || asof <= 0 || asof >= 253402300800 ||
		!deskDecode(m["calendars"], &calendars) || len(calendars) > maxAgendaCalendars ||
		!deskDecode(m["events"], &events) || len(events) > maxAgendaEvents {
		return 0, false
	}
	known := map[string]bool{}
	for _, c := range calendars {
		id, ok := deskString(c["id"])
		// When a calendar link was last read, in seconds.
		if c["read"] != nil {
			if read, text := deskString(c["read"]); !text || !agendaRead.MatchString(read) {
				return 0, false
			}
			delete(c, "read")
		}
		if !ok || !c.exact("id", "name", "account") || !agendaID.MatchString(id) || known[id] ||
			!agendaText(c["name"], 120) || !agendaText(c["account"], 120) {
			return 0, false
		}
		known[id] = true
	}
	seen := map[string]bool{}
	for _, e := range events {
		id, ok := deskString(e["id"])
		calendar, _ := deskString(e["calendar"])
		var start, end int64
		var allDay bool
		// The other calendars that hold the same invitation.
		if e["also"] != nil {
			var also []string
			if !deskDecode(e["also"], &also) || len(also) == 0 {
				return 0, false
			}
			held := map[string]bool{calendar: true}
			for _, other := range also {
				if !known[other] || held[other] {
					return 0, false
				}
				held[other] = true
			}
			delete(e, "also")
		}
		if !ok || !e.exact("id", "calendar", "title", "start", "end", "allDay") || !agendaID.MatchString(id) || seen[id] ||
			!known[calendar] || !agendaText(e["title"], 240) || !deskDecode(e["start"], &start) || !deskDecode(e["end"], &end) ||
			!deskDecode(e["allDay"], &allDay) || start < 0 || end < start || end >= 253402300800 {
			return 0, false
		}
		// The day of slack covers every time zone and a clock change.
		if end < asof-daySeconds || start > asof+(agendaDays+1)*daySeconds {
			return 0, false
		}
		// Whole days are dates, not moments: UTC midnights, end exclusive.
		if allDay && (start%daySeconds != 0 || end%daySeconds != 0 || end == start) {
			return 0, false
		}
		seen[id] = true
	}
	return asof, true
}

// acceptAgenda stores a calendar copy. An older copy never replaces a newer
// one, unless the newer one claims to come from the future.
func acceptAgenda(dir string, data []byte) error {
	asof, ok := parseAgenda(data)
	limit := deskNow().Unix() + 300
	if dir == "" || !ok || asof > limit {
		return errAgenda
	}
	agendaMu.Lock()
	defer agendaMu.Unlock()
	if held, err := loadAgenda(dir); err == nil {
		if last, _ := parseAgenda(held); last > asof && last <= limit {
			return errAgenda
		}
	}
	f, err := os.CreateTemp(dir, ".agenda-")
	if err != nil {
		return errAgenda
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if errors.Join(err, f.Sync(), f.Close()) != nil || os.Rename(f.Name(), agendaPath(dir)) != nil {
		return errAgenda
	}
	return nil
}

// loadAgenda returns the last good copy. The file is checked again because
// the reader's storage can be edited over USB.
func loadAgenda(dir string) ([]byte, error) {
	if dir == "" {
		return nil, errAgenda
	}
	f, err := os.OpenFile(agendaPath(dir), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errAgenda
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errAgenda
	}
	data, err := io.ReadAll(io.LimitReader(f, maxAgenda+1))
	if _, ok := parseAgenda(data); err != nil || !ok {
		return nil, errAgenda
	}
	return data, nil
}

// agendaFor is the stored copy as one device may read it. The features are the
// ones it announced.
func agendaFor(dir, features string) ([]byte, error) {
	data, err := loadAgenda(dir)
	if err != nil || slices.Contains(strings.Split(features, ","), agendaMore) {
		return data, err
	}
	var doc combinedAgenda
	if json.Unmarshal(data, &doc) != nil {
		return nil, errAgenda
	}
	extra := doc.Off
	doc.Off = false
	for _, calendar := range doc.Calendars {
		extra = extra || calendar["read"] != ""
		delete(calendar, "read")
	}
	for i := range doc.Events {
		extra = extra || doc.Events[i].Also != nil
		doc.Events[i].Also = nil
	}
	if !extra {
		return data, nil
	}
	return encoded(doc), nil
}

// serveAgenda answers an authenticated page. 204 means no copy is stored.
func (a *app) serveAgenda(w http.ResponseWriter) {
	data, err := loadAgenda(a.dir)
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(withOffsets(data))
}

// withOffsets adds how far each timed event is from UTC. The reader's old
// browser may use one offset for the whole year.
func withOffsets(data []byte) []byte {
	var doc fields
	var events []struct {
		Start, End int64
		AllDay     bool
	}
	if !deskDecode(data, &doc) || json.Unmarshal(doc["events"], &events) != nil {
		return data
	}
	offsets := map[int64]int{}
	for _, e := range events {
		if !e.AllDay {
			for _, at := range []int64{e.Start, e.End} {
				_, offsets[at] = time.Unix(at, 0).In(deskZone()).Zone()
			}
		}
	}
	doc["offsets"] = encoded(offsets)
	return encoded(doc)
}
