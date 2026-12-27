package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// One link stops answering. Its last good events stay, with the time they
// were read, and the healthy link keeps its own five minutes.
func TestAFailingLinkSaysSoAndSlowsNobody(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("ics")
	down, reads := false, map[string]int{}
	c.fetch = func(s string) (string, error) {
		name := s[strings.LastIndex(s, "/")+1:]
		if down && name == "club" {
			return "", errConnect
		}
		reads[name]++
		return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;VALUE=DATE:" + time.Now().Format("20060102") + "\nSUMMARY:" + name + "\nEND:VEVENT\nEND:VCALENDAR", nil
	}
	for _, name := range []string{"class", "club"} {
		connectCall(t, a, connectRequest{Action: "add", ID: "ics", Name: name, Secret: "https://example.org/" + name})
	}
	down = true
	old := time.Now().Add(-25 * time.Hour).Unix()
	c.cfg.Links[1].Last = old
	for range 12 {
		c.refresh(true)
	}
	if wait := time.Until(c.next); wait > 5*time.Minute {
		t.Fatal("the healthy link waits", wait)
	}
	if c.view.Status != attention {
		t.Fatal(c.view.Status)
	}
	data, err := loadAgenda(a.dir)
	var doc combinedAgenda
	if err != nil || json.Unmarshal(data, &doc) != nil || len(doc.Events) != 2 {
		t.Fatal(err, string(data))
	}
	for _, calendar := range doc.Calendars {
		if calendar["name"] == "club" && calendar["read"] != fmt.Sprint(old) {
			t.Fatal("nothing says how old the club calendar is", calendar)
		}
		if calendar["name"] == "class" && calendar["read"] < fmt.Sprint(time.Now().Unix()-60) {
			t.Fatal(calendar)
		}
	}
	// Only a link that is due is read again.
	before := reads["class"]
	c.linkTries[c.cfg.Links[1].ID] = linkTry{fails: 3}
	c.refresh(true)
	if reads["class"] != before {
		t.Fatal("a retry of one link read the other one again")
	}
	// It answers again.
	down = false
	c.linkTries[c.cfg.Links[1].ID] = linkTry{fails: 3}
	c.refresh(true)
	if c.view.Status != "connected" || c.failures != 0 || c.cfg.Links[1].Last <= old {
		t.Fatal(c.view, c.failures)
	}
}

// A reader from before this copy had more fields refuses a copy that has
// them. It gets the plain one, and does not fetch it again and again.
func TestAnOlderReaderGetsAPlainCalendarCopy(t *testing.T) {
	now := time.Now().Unix()
	rich := fmt.Sprintf(`{"asof":%d,"calendars":[{"account":"Calendar link","id":"ics:a","name":"Club","read":"%d"},{"account":"Test","id":"home","name":"Home"},{"account":"Test","id":"work","name":"Work"}],"events":[{"allDay":false,"also":["home"],"calendar":"work","end":%d,"id":"e","start":%d,"title":"Call"}],"off":true}`, now, now-90000, now+7200, now+3600)
	for _, old := range []bool{false, true} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		p.meet()
		if old {
			p.legacyDesk("")
		}
		if err := acceptAgenda(p.macDir, []byte(rich)); err != nil {
			t.Fatal(err)
		}
		if err := p.twin.round(context.Background()); err != nil {
			t.Fatal(err)
		}
		data, err := loadAgenda(p.rDir)
		if err != nil || strings.Contains(string(data), "read") == old || strings.Contains(string(data), "also") == old || strings.Contains(string(data), `"off":true`) == old {
			t.Fatal(old, err, string(data))
		}
		if !strings.Contains(string(data), "Call") || !strings.Contains(string(data), "Club") {
			t.Fatal(string(data))
		}
		known := agendaMore
		if old {
			known = ""
		}
		if fingerprint(data) != sentAgendaDigest(p.macDir, known) {
			t.Fatal("the reader would fetch the same copy for ever")
		}
	}
}

func TestAgendaExtraFieldsAreChecked(t *testing.T) {
	now := time.Now().Unix()
	doc := func(read, also string) []byte {
		return []byte(fmt.Sprintf(`{"asof":%d,"calendars":[{"account":"T","id":"home","name":"Home"%s},{"account":"T","id":"work","name":"Work"}],"events":[{"allDay":false,"calendar":"work","end":%d,"id":"e","start":%d,"title":"Call"%s}]}`, now, read, now+9, now+8, also))
	}
	for _, good := range [][2]string{{"", ""}, {`,"read":"1700000000"`, `,"also":["home"]`}} {
		if _, ok := parseAgenda(doc(good[0], good[1])); !ok {
			t.Error("refused", good)
		}
	}
	for _, bad := range [][2]string{{`,"read":1700000000`, ""}, {`,"read":"soon"`, ""}, {`,"read":""`, ""}, {"", `,"also":[]`}, {"", `,"also":["work"]`},
		{"", `,"also":["gone"]`}, {"", `,"also":["home","home"]`}, {"", `,"also":"home"`}, {`,"more":"1"`, ""}, {"", `,"more":"1"`}} {
		if _, ok := parseAgenda(doc(bad[0], bad[1])); ok {
			t.Error("accepted", bad)
		}
	}
}

func TestACalendarCopySaysAccessIsOff(t *testing.T) {
	now := time.Now().Unix()
	for text, want := range map[string]bool{`"off":true`: true, `"off":false`: false, `"off":"yes"`: false, `"of":true`: false} {
		if _, ok := parseAgenda([]byte(fmt.Sprintf(`{"asof":%d,"calendars":[],"events":[],%s}`, now, text))); ok != want {
			t.Error(text, ok)
		}
	}
	// A calendar link beside it does not hide the news.
	a, _ := fixtureConnect(t)
	a.connectors.feeds = []feedLink{{ID: "ics:a", Name: "Club", Last: now, Events: []feedEvent{{"e", "ics:a", "Match", now + 60, now + 120, false, nil}}}}
	if err := a.acceptNativeAgenda([]byte(fmt.Sprintf(`{"asof":%d,"calendars":[],"events":[],"off":true}`, now))); err != nil {
		t.Fatal(err)
	}
	if data, err := loadAgenda(a.dir); err != nil || !strings.Contains(string(data), `"off":true`) || !strings.Contains(string(data), "Match") {
		t.Fatal(err, string(data))
	}
	if err := a.acceptNativeAgenda([]byte(fmt.Sprintf(`{"asof":%d,"calendars":[],"events":[]}`, now+1))); err != nil {
		t.Fatal(err)
	}
	if data, _ := loadAgenda(a.dir); strings.Contains(string(data), "off") {
		t.Fatal("still says so", string(data))
	}
}

// Some exporters write a one-day event with the same first and last date.
// Apple Calendar shows it. A very full feed keeps its nearest events.
func TestLinkKeepsSameDayDatesAndTheNearestEvents(t *testing.T) {
	now := time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	skipped := 0
	rows, err := parseFeed("BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;VALUE=DATE:20260310\nDTEND;VALUE=DATE:20260310\nSUMMARY:Trip\nEND:VEVENT\nBEGIN:VEVENT\nDTSTART:20260310T100000Z\nDTEND:20260310T090000Z\nSUMMARY:Wrong\nEND:VEVENT\nEND:VCALENDAR", "id", now, &skipped)
	if err != nil || len(rows) != 1 || skipped != 1 || !rows[0].AllDay || rows[0].End-rows[0].Start != daySeconds {
		t.Fatal(err, skipped, rows)
	}
	skipped = 0
	feed := "BEGIN:VCALENDAR\n"
	add := func(at time.Time, title string) {
		feed += "BEGIN:VEVENT\nDTSTART:" + at.Format("20060102T150405Z") + "\nDURATION:PT5M\nSUMMARY:" + title + "\nEND:VEVENT\n"
	}
	for i := 330; i > 0; i-- { // the furthest first
		add(now.Add(time.Duration(i)*time.Hour), "Tick")
	}
	add(now.Add(-20*time.Hour), "Yesterday")
	add(now.Add(30*time.Minute), "Lunch")
	rows, err = parseFeed(feed+"END:VCALENDAR", "id", now, &skipped)
	if err != nil || len(rows) != maxAgendaEvents {
		t.Fatal(err, len(rows))
	}
	if !slices.ContainsFunc(rows, func(e feedEvent) bool { return e.Title == "Lunch" }) || rows[0].Title != "Lunch" || rows[len(rows)-1].Start != now.Unix()+299*3600 {
		t.Fatal("not the nearest events")
	}
}
