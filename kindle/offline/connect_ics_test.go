package main

import (
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectICS(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "::ffff:192.168.0.2", "fe80::1", "::1", "169.254.169.254", "100.64.0.1", "fd00::1"} {
		if publicIP(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	if !publicIP(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public")
	}
	client := feedClient()
	if client.Timeout != 15*time.Second {
		t.Fatal(client.Timeout)
	}
	for _, s := range []string{"http://example.com", "https://127.0.0.1", "https://[::1]", "https://user@example.com"} {
		r, _ := http.NewRequest("GET", s, nil)
		if client.CheckRedirect(r, nil) == nil {
			t.Error(s)
		}
	}
	now := time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	data := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;TZID=America/New_York:20260307T090000\r\nDTEND;TZID=America/New_York:20260307T100000\r\nRRULE:FREQ=DAILY;COUNT=3\r\nEXDATE;TZID=America/New_York:20260309T090000\r\nSUMMARY:Read\r\n more\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20260308\r\nSUMMARY:Day\r\nEND:VEVENT\r\nEND:VCALENDAR"
	events, err := parseICS(data, "id", now)
	if err != nil || len(events) != 3 || events[1].Start-events[0].Start != 23*3600 || events[0].Title != "Readmore" || !events[2].AllDay || events[2].End-events[2].Start != 86400 {
		t.Fatal(err, events)
	}
	if _, err := readFeed(strings.NewReader(strings.Repeat("x", 5<<20+1))); err == nil {
		t.Fatal("too large")
	}
}

func TestConnectLastGood(t *testing.T) {
	a, keys := fixtureConnect(t)
	c := a.connectors.byID("ics")
	c.fetch = func(s string) (string, error) {
		if !strings.HasPrefix(s, "https://") {
			t.Fatal("webcal")
		}
		return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;VALUE=DATE:" + time.Now().Format("20060102") + "\nSUMMARY:Class\nEND:VEVENT\nEND:VCALENDAR", nil
	}
	for _, name := range []string{"School", "Work"} {
		connectCall(t, a, connectRequest{Action: "add", ID: "ics", Name: name, Secret: "webcal://example.org/private/" + name})
	}
	c.fetch = func(s string) (string, error) { return "", errors.New(s) }
	v := connectCall(t, a, connectRequest{Action: "check", ID: "ics"})
	if len(v.Choices) != 2 || len(keys) != 2 || v.Choices[0].Last == 0 || v.Status != "needs attention" {
		t.Fatal(v)
	}
	files, _ := os.ReadDir(a.dir)
	for _, f := range files {
		b, _ := os.ReadFile(filepath.Join(a.dir, f.Name()))
		if strings.Contains(string(b), "example.org") {
			t.Fatal("leaked")
		}
	}
	data, err := loadAgenda(a.dir)
	if err != nil || strings.Count(string(data), "Class") != 2 {
		t.Fatal(err, string(data))
	}
	connectCall(t, a, connectRequest{Action: "remove", ID: "ics", Target: v.Choices[0].ID})
	data, _ = loadAgenda(a.dir)
	if len(keys) != 1 || strings.Count(string(data), "Class") != 1 {
		t.Fatal("remove")
	}
}

func TestConnectFeedWithdrawalAndRetry(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("ics")
	c.fetch = func(string) (string, error) {
		return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;VALUE=DATE:" + time.Now().Format("20060102") + "\nSUMMARY:Class\nEND:VEVENT\nEND:VCALENDAR", nil
	}
	connectCall(t, a, connectRequest{Action: "add", ID: "ics", Name: "Course", Secret: "https://example.org/link"})
	data, _ := loadAgenda(a.dir)
	c.fetch = func(string) (string, error) { return "", errConnect }
	c.refresh(false)
	after, _ := loadAgenda(a.dir)
	if string(after) != string(data) {
		t.Fatal("failed refresh made a stale copy look fresh")
	}
	if err := a.acceptNativeAgenda(encoded(combinedAgenda{AsOf: time.Now().Unix(), Calendars: []map[string]string{{"id": "one", "name": "Home", "account": "Test"}}, Events: []feedEvent{}})); err != nil {
		t.Fatal(err)
	}
	connectCall(t, a, connectRequest{Action: "remove", ID: "ics"})
	after, _ = loadAgenda(a.dir)
	if strings.Contains(string(after), "Class") || !strings.Contains(string(after), "Home") {
		t.Fatal("withdrawal", string(after))
	}
}

func TestConnectMovedOccurrenceAndDuration(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	data := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:practice
DTSTART:20260302T090000Z
DURATION:PT45M
RRULE:FREQ=WEEKLY;BYDAY=MO,WE;COUNT=3
END:VEVENT
BEGIN:VEVENT
UID:practice
RECURRENCE-ID:20260304T090000Z
DTSTART:20260304T110000Z
DURATION:PT45M
SUMMARY:Moved
END:VEVENT
BEGIN:VEVENT
UID:practice
RECURRENCE-ID:20260309T090000Z
STATUS:CANCELLED
END:VEVENT
END:VCALENDAR`
	rows, err := parseICS(data, "series", now)
	if err != nil || len(rows) != 2 || rows[0].End-rows[0].Start != 2700 || rows[1].Title != "Moved" || time.Unix(rows[1].Start, 0).UTC().Hour() != 11 {
		t.Fatal(rows, err)
	}
}

func TestCalendarRules(t *testing.T) {
	for _, tc := range []struct{ start, rule, now, want string }{
		{":20260307T230000Z", "FREQ=WEEKLY;INTERVAL=2;WKST=SU;BYDAY=SA,SU", "20260307", "07 23:00,15 23:00"},
		{":20260210T100000Z", "FREQ=MONTHLY;BYDAY=2TU;WKST=SU", "20260301", "10 10:00"},
		{":20260227T100000Z", "FREQ=MONTHLY;BYDAY=-1FR", "20260320", "27 10:00"},
		{":19400303T100000Z", "FREQ=YEARLY;BYMONTH=3", "20260301", "03 10:00"},
		{":20260105T100000Z", "FREQ=YEARLY;BYMONTHDAY=5", "20260301", "05 10:00"},
		{";TZID=India Standard Time:20260305T100000", "FREQ=DAILY;COUNT=1;WKST=SA", "20260301", "05 04:30"},
		{";TZID=America/New_York:20260307T023000", "FREQ=DAILY;COUNT=3\nEXDATE;VALUE=DATE:20260308", "20260307", "07 07:30,09 06:30"},
		{";TZID=America/New_York:20260307T233000", "FREQ=DAILY;UNTIL=20260308", "20260307", "08 04:30,09 03:30"},
		{":20260302T090000Z", "FREQ=DAILY;COUNT=2\nRDATE:20260302T090000Z", "20260301", "02 09:00,03 09:00"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			now, _ := time.Parse("20060102", tc.now)
			rows, err := parseICS("BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART"+tc.start+"\nRRULE:"+tc.rule+"\nEND:VEVENT\nEND:VCALENDAR", "id", now)
			var got []string
			for _, row := range rows {
				got = append(got, time.Unix(row.Start, 0).UTC().Format("02 15:04"))
			}
			if err != nil || strings.Join(got, ",") != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}

func TestOldBirthdays(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, rule := range []string{"FREQ=YEARLY", "FREQ=DAILY;UNTIL=20000301"} {
		data := "BEGIN:VCALENDAR\n" + strings.Repeat("BEGIN:VEVENT\nDTSTART:19000302T090000Z\nRRULE:"+rule+"\nEND:VEVENT\n", 50) + "END:VCALENDAR"
		rows, err := parseICS(data, "id", now)
		if err != nil || rule == "FREQ=YEARLY" && len(rows) != 50 || rule != "FREQ=YEARLY" && len(rows) != 0 {
			t.Fatal(rule, len(rows), err)
		}
	}
}

func TestPartialFeed(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("ics")
	now := time.Now().UTC().Format("20060102")
	c.fetch = func(string) (string, error) {
		return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART:" + now + "\nSUMMARY:Class\nEND:VEVENT\nBEGIN:VEVENT\nDTSTART:" + now + "\nSUMMARY:Secret\nRRULE:FREQ=HOURLY\nEND:VEVENT\nEND:VCALENDAR", nil
	}
	v := connectCall(t, a, connectRequest{ID: "ics", Action: "add", Name: "Course", Secret: "https://example.org/private"})
	data, _ := loadAgenda(a.dir)
	reader := liveApp(t)
	reader.takeConnectorStatus(a.connectorStatus())
	body := call(reader, "POST", "/v2/connect", reader.write, []byte(`{"action":"list"}`)).Body.String()
	for _, s := range []string{string(encoded(v)), body} {
		if !strings.Contains(s, "1 event could not be read") || strings.Contains(s, "Secret") {
			t.Error(s)
		}
	}
	if !strings.Contains(string(data), "Class") || strings.Contains(string(data), "Secret") {
		t.Fatal(string(data))
	}
}

func TestInvalidLinkCannotBlockMac(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("ics")
	c.fetch = func(string) (string, error) {
		return "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART:19690101\nDTEND:20400101\nSUMMARY:Long\nEND:VEVENT\nEND:VCALENDAR", nil
	}
	connectCall(t, a, connectRequest{ID: "ics", Action: "add", Name: "Course", Secret: "https://example.org/private"})
	native := encoded(combinedAgenda{AsOf: time.Now().Unix(), Calendars: []map[string]string{{"id": "one", "name": "Home", "account": "Test"}}, Events: []feedEvent{}})
	if err := a.acceptNativeAgenda(native); err != nil {
		t.Error(err)
	}
	data, _ := loadAgenda(a.dir)
	if !strings.Contains(string(data), "Long") || !strings.Contains(string(data), "Home") {
		t.Error(string(data))
	}
	c.fetch = func(string) (string, error) {
		row := "BEGIN:VEVENT\nDTSTART:" + time.Now().UTC().Format("20060102") + "\nSUMMARY:" + strings.Repeat("&", 240) + "\nEND:VEVENT\n"
		return "BEGIN:VCALENDAR\n" + strings.Repeat(row, 250) + "END:VCALENDAR", nil
	}
	c.refresh(true)
	if c.view.Status != attention || len(c.cfg.Links[0].Events) != 1 || c.cfg.Links[0].Events[0].Title != "Long" {
		t.Error(c.view)
	}
}

func TestLinkFetches(t *testing.T) {
	a, keys := fixtureConnect(t)
	c := a.connectors.byID("ics")
	var active, peak, calls atomic.Int32
	c.fetch = func(s string) (string, error) {
		calls.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); p < n && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(15 * time.Millisecond)
		return "BEGIN:VCALENDAR\nEND:VCALENDAR", nil
	}
	for _, suffix := range []string{"a", "b", "c", "d", "e", "f"} {
		connectCall(t, a, connectRequest{ID: "ics", Action: "add", Name: suffix, Secret: "webcal://example.org/" + suffix})
	}
	if calls.Load() != 6 {
		t.Error("adding refetched other links", calls.Load())
	}
	if c.act(connectRequest{Action: "add", Name: "again", Secret: "https://example.org/a"}) == nil || len(keys) != 6 {
		t.Error("duplicate accepted")
	}
	calls.Store(0)
	c.refresh(true)
	if calls.Load() != 6 || peak.Load() < 2 || peak.Load() > 4 {
		t.Fatal(calls.Load(), peak.Load())
	}
}

func TestUnusableSeriesKeepsOtherEvents(t *testing.T) {
	data := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:study
DTSTART:20260302T110000Z
SUMMARY:Study
END:VEVENT
BEGIN:VEVENT
UID:a
DTSTART:20260301T090000Z
RRULE:FREQ=DAILY
SUMMARY:Private
END:VEVENT
BEGIN:VEVENT
UID:a
RECURRENCE-ID;RANGE=THISANDFUTURE:20260302T090000Z
DTSTART:20260302T080000Z
SUMMARY:Private
END:VEVENT
BEGIN:VEVENT
UID:b
DTSTART;TZID=Custom:20260301T090000
RRULE:FREQ=WEEKLY
SUMMARY:Private
END:VEVENT
END:VCALENDAR`
	skipped := 0
	rows, err := parseFeed(data, "id", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), &skipped)
	if err != nil || len(rows) != 1 || rows[0].Title != "Study" || repeatNotice(skipped) != "2 events could not be read" {
		t.Fatal(rows, skipped, err)
	}
}

func TestCachedLinkIsolation(t *testing.T) {
	a, _ := fixtureConnect(t)
	now := time.Now().Unix()
	a.connectors.feeds = []feedLink{{ID: "ics:old", Name: "Old", Last: now, Events: []feedEvent{{"bad", "ics:old", "Bad", now, now + 1, true, nil}}}}
	native := combinedAgenda{AsOf: now, Calendars: []map[string]string{{"id": "one", "name": "Home", "account": "Test"}}, Events: []feedEvent{}}
	if err := a.acceptNativeAgenda(encoded(native)); err != nil {
		t.Fatal(err)
	}
	data, _ := loadAgenda(a.dir)
	if !strings.Contains(string(data), "Home") || strings.Contains(string(data), "Bad") {
		t.Fatal(string(data))
	}
}

func TestUnsupportedMasterAlsoHidesChanges(t *testing.T) {
	data := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:private
RECURRENCE-ID:20260302T090000Z
DTSTART:20260302T080000Z
SUMMARY:Private
END:VEVENT
BEGIN:VEVENT
UID:private
DTSTART:20260301T090000Z
RRULE:FREQ=HOURLY
SUMMARY:Private
END:VEVENT
END:VCALENDAR`
	skipped := 0
	rows, err := parseFeed(data, "id", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), &skipped)
	if err != nil || len(rows) != 0 || skipped != 1 {
		t.Fatal(rows, skipped, err)
	}
}

func TestWindowsZoneDefaults(t *testing.T) {
	if len(windowsZones) < 142 {
		t.Errorf("only %d zones", len(windowsZones))
	}
	for name, zone := range windowsZones {
		if _, err := time.LoadLocation(zone); err != nil {
			t.Error(name, err)
		}
	}
	for name, want := range map[string]string{
		"Alberta Standard Time": "19:00", "Nepal Standard Time": "06:15", "Chatham Islands Standard Time": "22:15",
		"Central Europe Standard Time": "11:00", "Arabian Standard Time": "08:00",
		"US Mountain Standard Time": "19:00", "Pacific Daylight Time": "20:00",
		"India Standard Time": "06:30", "Coordinated Universal Time": "12:00",
	} {
		d, err := parseDate(`DTSTART;TZID="`+name+`"`, "20260302T120000")
		if err != nil || d.UTC().Format("15:04") != want {
			t.Error(name, d, err)
		}
	}
}

func TestEventErrorsStayLocal(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, bad := range []string{
		";TZID=Nowhere:20260302T100000", ":20260302T100000Z\nDTEND:20260302T095959Z",
		":20260302T100000Z\nDURATION:PT0S", ":20260302T100000Z\nDURATION:PT1H1H",
		":20260302T100000Z\nDURATION:P1DT", ":20260302T100000Z\nDURATION:PT1.5H",
		":20260302T100000Z\nDURATION:PT10ms", ":20260302T100000Z\nDURATION:PT1M1H",
		":20260302\nDURATION:PT1H", ":20260302T100000Z\nDURATION:P999999999999999999D",
	} {
		data := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:bad\nDTSTART" + bad + "\nEND:VEVENT\nBEGIN:VEVENT\nDTSTART:20260302T120000Z\nSUMMARY:Keep\nEND:VEVENT\nEND:VCALENDAR"
		skipped := 0
		rows, err := parseFeed(data, "id", now, &skipped)
		if err != nil || len(rows) != 1 || rows[0].Title != "Keep" || skipped != 1 {
			t.Error(bad, rows, err, skipped)
		}
	}
	for value, want := range map[string]time.Duration{"P1DT2H": 26 * time.Hour, "P2DT3H4M5S": 51*time.Hour + 4*time.Minute + 5*time.Second, "P1W": 168 * time.Hour} {
		if got, err := icalDuration(value); err != nil || got != want {
			t.Error(value, got, err)
		}
	}
}

func TestExpiredSeriesBeforeUnsupportedParts(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, rule := range []string{"BYSETPOS=1;UNTIL=20240201", "UNTIL=20240201T000000Z;BYDAY=XX", "BYDAY=XX;UNTIL=20240201",
		"UNTIL=20240201\nEXDATE;TZID=Unknown:20240102T090000"} {
		data := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:a\nDTSTART:20240101T090000Z\nRRULE:FREQ=MONTHLY;" + rule + "\nEND:VEVENT\nEND:VCALENDAR"
		skipped := 0
		rows, err := parseFeed(data, "id", now, &skipped)
		if err != nil || len(rows) != 0 || skipped != 0 {
			t.Error(rule, rows, err, skipped)
		}
	}
}

func TestCalendarClockChanges(t *testing.T) {
	for _, tc := range []struct{ zone, start, want string }{
		{"America/New_York", "20260307T023000", "07 07:30,08 07:30,09 06:30"},
		{"America/New_York", "20260308T023000", "08 07:30,09 06:30,10 06:30"},
		{"Europe/Berlin", "20261024T023000", "24 00:30,25 00:30,26 01:30"},
		{"Europe/Berlin", "20261025T023000", "25 00:30,26 01:30,27 01:30"},
		{"America/Santiago", "20260905T003000", "05 04:30,06 04:30,07 03:30"},
		{"Pacific/Apia", "20111229T120000", "29 22:00,30 22:00,31 22:00"},
	} {
		now, _ := time.Parse("20060102", tc.start[:8])
		data := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;TZID=" + tc.zone + ":" + tc.start + "\nRRULE:FREQ=DAILY;COUNT=3\nEND:VEVENT\nEND:VCALENDAR"
		rows, err := parseICS(data, "id", now)
		var got []string
		for _, row := range rows {
			got = append(got, time.Unix(row.Start, 0).UTC().Format("02 15:04"))
		}
		if err != nil || strings.Join(got, ",") != tc.want {
			t.Error(tc.zone, tc.start, got, err)
		}
	}
}

func TestUnreadableFeedThenEmpty(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("ics")
	today := time.Now().UTC().Format("20060102")
	body := "BEGIN:VEVENT\nDTSTART:" + today + "\nSUMMARY:Class\nEND:VEVENT\n"
	c.fetch = func(string) (string, error) { return "BEGIN:VCALENDAR\n" + body + "END:VCALENDAR", nil }
	good := connectCall(t, a, connectRequest{Action: "add", ID: "ics", Name: "Course", Secret: "https://example.org/course"})
	before, err := loadAgenda(a.dir)
	if err != nil || !strings.Contains(string(before), "Class") {
		t.Fatal(err, string(before))
	}
	body = "BEGIN:VEVENT\nDTSTART;TZID=Unknown:" + today + "T120000\nEND:VEVENT\n"
	check := connectRequest{Action: "check", ID: "ics"}
	v := connectCall(t, a, check)
	after, err := loadAgenda(a.dir)
	if err != nil || string(after) != string(before) || v.Last != good.Last || v.Status != attention || v.Notice != "1 event could not be read" {
		t.Error(err, string(after), v)
	}
	body = ""
	v = connectCall(t, a, check)
	after, err = loadAgenda(a.dir)
	if err != nil || strings.Contains(string(after), "Class") || v.Status != "connected" || v.Notice != "" {
		t.Fatal(err, string(after), v)
	}
}

func TestOldSingleUnknownZone(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for extra, want := range map[string]int{
		"": 0, "\nDTEND;TZID=Unknown:20240101T130000": 0,
		"\nDTEND;TZID=Unknown:20260302T130000": 1, "\nDURATION:P800D": 1,
		"\nRRULE:FREQ=DAILY": 1, "\nRDATE:20260302T120000Z": 1,
		"\nRDATE;TZID=Unknown:20260302T120000": 1,
	} {
		data := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;TZID=Unknown:20240101T120000" + extra + "\nEND:VEVENT\nEND:VCALENDAR"
		skipped := 0
		rows, err := parseFeed(data, "id", now, &skipped)
		if err != nil || len(rows) != 0 || skipped != want {
			t.Error(extra, rows, skipped, err)
		}
	}
}

func TestQuotedCalendarParameters(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for params, want := range map[string]string{
		`TZID="(UTC+05:30) India Standard Time"`:            "06:30",
		`TZID="(UTC-08:00) Pacific Time (US &amp; Canada)"`: "20:00",
		`TZID="Eastern Time (US &amp; Canada)"`:             "17:00",
		`X-LABEL="a;b:c";TZID="Europe/Berlin"`:              "11:00",
		`TZID="Asia/Kolkata";X-LABEL="a;TZID=Unknown"`:      "06:30",
	} {
		data := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;" + params + ":20260302T120000\nEND:VEVENT\nEND:VCALENDAR"
		skipped := 0
		rows, err := parseFeed(data, "id", now, &skipped)
		if err != nil || skipped != 0 || len(rows) != 1 || time.Unix(rows[0].Start, 0).UTC().Format("15:04") != want {
			t.Error(params, rows, skipped, err)
		}
	}
}

func TestPartialFeedWithdrawal(t *testing.T) {
	for _, past := range []string{"", "BEGIN:VEVENT\nDTSTART:20190101\nEND:VEVENT\n"} {
		a, _ := fixtureConnect(t)
		c := a.connectors.byID("ics")
		today := time.Now().UTC().Format("20060102")
		bad := "BEGIN:VEVENT\nDTSTART:" + today + "\nRRULE:FREQ=HOURLY\nEND:VEVENT\n"
		body := "BEGIN:VEVENT\nDTSTART:" + today + "\nSUMMARY:Class\nEND:VEVENT\n" + bad
		c.fetch = func(string) (string, error) { return "BEGIN:VCALENDAR\n" + body + "END:VCALENDAR", nil }
		connectCall(t, a, connectRequest{Action: "add", ID: "ics", Name: "School", Secret: "https://example.org/school"})
		before, err := loadAgenda(a.dir)
		if err != nil || !strings.Contains(string(before), "Class") {
			t.Fatal(err, string(before))
		}
		body = bad + bad
		for _, want := range []string{attention, attention, "connected"} {
			key, fetch := c.key, c.fetch
			a.connectors = newConnectors(a)
			c = a.connectors.byID("ics")
			c.key, c.fetch = key, fetch
			if want == "connected" {
				body = past + bad
			}
			v := connectCall(t, a, connectRequest{Action: "check", ID: "ics"})
			data, err := loadAgenda(a.dir)
			if err != nil || v.Status != want || want == attention && (v.Notice != "2 events could not be read" || string(data) != string(before)) ||
				want == "connected" && (v.Notice != "1 event could not be read" || strings.Contains(string(data), "Class")) {
				t.Errorf("past %q, want %s, got %v %s %v", past, want, v, data, err)
			}
		}
	}
}

func TestOldMovedUnknownZone(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for start, want := range map[string]int{"20190103": 0, "20260302": 1} {
		data := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:a
DTSTART;TZID=Unknown:20190101T100000
RRULE:FREQ=DAILY;UNTIL=20190108
END:VEVENT
BEGIN:VEVENT
UID:a
RECURRENCE-ID;TZID=Unknown:20190102T100000
DTSTART;TZID=Unknown:` + start + `T120000
END:VEVENT
END:VCALENDAR`
		skipped := 0
		rows, err := parseFeed(data, "id", now, &skipped)
		if err != nil || len(rows) != 0 || skipped != want {
			t.Error(start, rows, skipped, err)
		}
	}
}

// A meeting of tomorrow that was moved into the past must not show at the time
// it was moved from, also when its zone is unknown.
func TestMovedAwayFromTomorrowUnknownZone(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	data := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:a
DTSTART:20260201T100000Z
RRULE:FREQ=DAILY;COUNT=60
END:VEVENT
BEGIN:VEVENT
UID:a
RECURRENCE-ID;TZID=Unknown:20260302T100000
DTSTART;TZID=Unknown:20260210T100000
END:VEVENT
END:VCALENDAR`
	skipped := 0
	rows, err := parseFeed(data, "id", now, &skipped)
	if err != nil || skipped != 1 || slices.ContainsFunc(rows, func(e feedEvent) bool { return e.Start == now.Add(34*time.Hour).Unix() }) {
		t.Fatal(rows, skipped, err)
	}
}

func TestReservedNetworksAreNotPublic(t *testing.T) {
	// The same list as text, with the first and last address of each network.
	for _, text := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/32", "2001:db8::/32", "2002::/16"} {
		want, found := netip.MustParsePrefix(text), false
		for _, got := range reservedNetworks {
			found = found || got == want
		}
		if !found || publicIP(want.Addr()) || publicIP(want.Addr().Next()) {
			t.Error(text)
		}
	}
	if len(reservedNetworks) != 11 {
		t.Error(len(reservedNetworks))
	}
	for _, text := range []string{"1.1.1.1", "100.63.255.255", "100.128.0.1", "198.17.255.255", "198.20.0.1", "2606:4700::1111"} {
		if !publicIP(netip.MustParseAddr(text)) {
			t.Error(text)
		}
	}
}
