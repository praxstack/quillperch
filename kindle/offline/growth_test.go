package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The Kindle's drive is flash. A round that brings nothing new must not write.
func TestQuietRoundsDoNotWriteTheStatus(t *testing.T) {
	a := liveApp(t)
	a.usb = t.TempDir()
	os.Mkdir(filepath.Join(a.usb, "pixel-versions"), 0700)
	path := filepath.Join(a.usb, "pixel-versions", "status")
	status := &syncStatus{a: a, state: "away"}
	written := func(state string) bool {
		t.Helper()
		before, _ := os.Stat(path)
		status.set(state)
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return before == nil || !os.SameFile(before, after)
	}
	if !written("connected") {
		t.Fatal("the first round was not written")
	}
	if written("connected") {
		t.Fatal("a quiet round wrote the status again")
	}
	if !written("clock") || readStatus(a.usb).Error != "clock" || !written("connected") {
		t.Fatal("a new state was not written")
	}
	status.wrote -= 3600
	if !written("connected") {
		t.Fatal("the time was not written after an hour")
	}
	// A Kindle clock that was set back must not freeze the time.
	status.wrote += 9000
	if !written("connected") {
		t.Fatal("the time stayed ahead of the clock")
	}
}

func TestOldSessionsAreForgotten(t *testing.T) {
	h := &hub{retired: map[string]bool{}}
	for i := 1; i <= 5000; i++ {
		h.heard = time.Time{}
		q := syncRequest{Session: fmt.Sprint(i), Began: int64(i), Now: int64(i), Turn: 1}
		if !h.current(q, true) {
			t.Fatal("refused session", i)
		}
	}
	if len(h.retired) > maxRetired {
		t.Fatal(len(h.retired), "old sessions kept")
	}
	if h.current(syncRequest{Session: "4999", Began: 4999, Now: 4999, Turn: 2}, true) {
		t.Fatal("the last session came back")
	}
}

type countedBody struct{ read int }

func (b *countedBody) Read(p []byte) (int, error) { b.read += len(p); return len(p), nil }
func (b *countedBody) Close() error               { return nil }

// A caller without the page's cookie is refused before its body is read.
func TestStrangersBodiesAreNotRead(t *testing.T) {
	a := liveApp(t)
	for _, path := range []string{"/v2/commands", "/v2/drafts", "/v2/kept"} {
		for _, cookie := range []string{"", strings.Repeat("0", 48)} {
			body := &countedBody{}
			r := httptest.NewRequest("POST", path, body)
			r.Host = a.listenHost
			r.Header.Set("Origin", "http://"+a.listenHost)
			r.Header.Set("X-Pixel", a.write)
			if cookie != "" {
				r.AddCookie(&http.Cookie{Name: "pixel_session", Value: cookie})
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != 403 || body.read != 0 {
				t.Errorf("%s: code %d after reading %d bytes", path, w.Code, body.read)
			}
		}
	}
}

// A title that names a page keeps its words. Its address may be private.
func TestATitleKeepsItsWordsWithoutTheAddress(t *testing.T) {
	day := time.Now().Add(24 * time.Hour).UTC().Format("20060102T150405Z")
	for title, want := range map[string]string{
		"Read https://example.org/a?key=1 today": "Read link today",
		"Seminar (zoommtg://join?pwd=2)":         "Seminar (link)",
		"https://example.org/secret":             "Event",
		"a https ://host/secret":                 "Event",
		"1://secret/k":                           "Event",
		"Maths":                                  "Maths",
	} {
		skipped := 0
		feed := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART:" + day + "\r\nSUMMARY:" + title + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
		rows, err := parseFeed(feed, strings.Repeat("a", 32), time.Now(), &skipped)
		if err != nil || len(rows) != 1 || !strings.Contains(string(encoded(rows)), `"`+want+`"`) {
			t.Errorf("%s: %v %s", title, err, encoded(rows))
		}
	}
}

// Two full desks can merge into one past the limit. Someone must still be able
// to take things out of it.
func TestADeskPastTheLimitCanStillShrink(t *testing.T) {
	var s fields
	deskDecode(newDesk(time.Now()), &s)
	card := []string{strings.Repeat("a", 60), strings.Repeat("b", 180), strings.Repeat("c", 500)}
	cards := make([][]string, 6000)
	for i := range cards {
		cards[i] = card
	}
	s["extra"] = encoded(cards)
	s["tasks"] = encoded([]string{"a long priority", "", "", ""})
	raw := encoded(s)
	if len(raw) <= maxDesk || !validDesk(raw) {
		t.Fatal("the desk under test is not a full one", len(raw))
	}
	write := func(words string) bool {
		_, ok := applyEdits(raw, []fields{{"kind": encoded("SetPriority"), "index": encoded(0), "value": encoded(words), "day": s["day"]}})
		return ok
	}
	if !write("") {
		t.Error("a full desk refused to shrink")
	}
	if write("an even longer priority than before") {
		t.Error("a full desk grew")
	}
}

// A Kindle that was unpaired while the desk was closed must not keep showing
// the Mac's calendar as if it were current.
func TestOpeningUnpairedDropsTheMacsCalendar(t *testing.T) {
	for _, reader := range []bool{true, false} {
		a := liveApp(t)
		if reader {
			a.dialing = newReaderPairing(a, t.TempDir())
		}
		if err := os.WriteFile(agendaPath(a.dir), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		a.followPair("", "")
		if _, err := os.Stat(agendaPath(a.dir)); os.IsNotExist(err) != reader {
			t.Errorf("on the Kindle %v, calendar copy: %v", reader, err)
		}
	}
}

// The Mac's window can be closed at midnight, and only a page turns the day.
// That is no fault to report. A date nobody trusts still is.
func TestNotesWaitQuietlyForTheNewDay(t *testing.T) {
	a := liveApp(t)
	vault := t.TempDir()
	notesMode(t, a, "link", vault, true, false)
	const words = "check today"
	for _, c := range []struct {
		days int
		hold bool
		says bool
	}{{0, false, false}, {-1, false, false}, {-3, false, false}, {1, false, false}, {2, false, true}, {0, true, true}, {-1, true, true}} {
		if _, err := a.update(func(raw json.RawMessage) (json.RawMessage, error) {
			var s fields
			deskDecode(raw, &s)
			s["day"] = encoded(deskNow().AddDate(0, 0, c.days).Format(time.DateOnly))
			delete(s, "clockHold")
			if c.hold {
				s["clockHold"] = encoded(true)
			}
			return encoded(s), nil
		}); err != nil {
			t.Fatal(c, err)
		}
		if got := notesCall(t, a, "status", "", true); strings.Contains(got, words) != c.says {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// An old browser may not know when the clocks change, so the program says how
// far each event is from UTC.
func TestCalendarSaysTheOffsetOfEachEvent(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	old := zones.loc
	zones.loc = berlin
	defer func() { zones.loc = old }()
	summer := time.Date(2026, 10, 24, 10, 0, 0, 0, berlin).Unix()
	winter := time.Date(2026, 10, 26, 10, 0, 0, 0, berlin).Unix()
	a := liveApp(t)
	event := func(id string, at int64) map[string]any {
		return map[string]any{"id": id, "calendar": "home", "title": id, "start": at, "end": at + 60, "allDay": false}
	}
	copy := encoded(map[string]any{"asof": summer, "calendars": []any{map[string]string{"id": "home", "name": "Home", "account": "iCloud"}},
		"events": []any{event("before", summer), event("after", winter)}})
	if err := os.WriteFile(agendaPath(a.dir), copy, 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.serveAgenda(w)
	var got struct {
		Asof    int64
		Events  []any
		Offsets map[string]int
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Asof != summer || len(got.Events) != 2 {
		t.Fatal(w.Body.String())
	}
	if got.Offsets[fmt.Sprint(summer)] != 7200 || got.Offsets[fmt.Sprint(winter)] != 3600 || got.Offsets[fmt.Sprint(winter+60)] != 3600 {
		t.Fatal("offsets", got.Offsets)
	}
	// The stored copy is what the Mac sent. Its digest must not change.
	if kept, _ := os.ReadFile(agendaPath(a.dir)); string(kept) != string(copy) {
		t.Fatal("the stored copy changed")
	}
}
