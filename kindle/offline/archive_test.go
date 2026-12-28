package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// bigDesk is a desk of today with full notes for every day of some years.
func bigDesk(years int) []byte { return deskOf(years, 210) }

func deskOf(years, words int) []byte {
	var s fields
	deskDecode(newDesk(time.Now()), &s)
	notes, minutes := map[string]string{}, map[string]int{}
	end := time.Now().UTC()
	for d := end.AddDate(-years, 0, 0); d.Before(end); d = d.AddDate(0, 0, 1) {
		day := d.Format(time.DateOnly)
		notes[day] = day + strings.Repeat(" review", words)
		minutes[day] = d.YearDay()
	}
	s["journal"], s["history"] = encoded(notes), encoded(minutes)
	return encoded(s)
}

// agedDesk is large enough to be trimmed. Reading 4 MB is about twenty times
// slower with the race detector, so a sync takes longer than a device waits for
// its answer. With it the desk and both sizes are a sixteenth. Every other run
// uses the real ones.
func agedDesk(t *testing.T) []byte {
	t.Helper()
	if !raceDetector {
		return bigDesk(7)
	}
	above, below := archiveAbove, archiveBelow
	archiveAbove, archiveBelow = above/16, below/16
	t.Cleanup(func() { archiveAbove, archiveBelow = above, below })
	raw := deskOf(7, 7)
	if len(raw) <= archiveAbove {
		t.Fatal("this desk was meant to be trimmed", len(raw))
	}
	return raw
}

func pastDays(raw json.RawMessage) oldYears {
	var s fields
	deskDecode(raw, &s)
	return s.takeOld("9999-12-31")
}

func yearsBeside(t *testing.T, a *app) []string {
	t.Helper()
	years, err := archivedYears(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	return years
}

// everything is all days that a device can show, on the desk or beside it.
func everything(t *testing.T, a *app) oldYears {
	t.Helper()
	all, err := allYears(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.current()
	if err != nil {
		t.Fatal(err)
	}
	all.join(pastDays(r.State))
	return all
}

func wantDays(t *testing.T, a *app, want oldYears) {
	t.Helper()
	if got := everything(t, a); !bytes.Equal(encoded(got), encoded(want)) {
		for year := range want {
			t.Log(year, len(want[year].Journal), len(got[year].Journal), len(want[year].History), len(got[year].History))
		}
		t.Fatal("days were lost or changed")
	}
}

func boundary(t *testing.T, a *app) string {
	t.Helper()
	r, err := a.current()
	if err != nil {
		t.Fatal(err)
	}
	var s fields
	deskDecode(r.State, &s)
	return archivedTo(s)
}

func TestOldYearsLeaveAFullDesk(t *testing.T) {
	raw := bigDesk(10)
	if len(raw) <= maxDesk {
		t.Fatal("this desk was meant to be over the limit", len(raw))
	}
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), raw)
	if _, err := a.apply([]fields{set("pet", "owl")}); err == nil {
		t.Fatal("an edit was accepted over the limit")
	}
	if err := a.archiveOld(); err != nil {
		t.Fatal(err)
	}
	edit(t, a, set("pet", "owl"))
	r, _ := a.current()
	if len(r.State) > archiveBelow {
		t.Fatal(len(r.State))
	}
	wantDays(t, a, pastDays(raw))
	// This year and the last stay, and a second pass finds nothing to do.
	left := pastDays(r.State)
	this := time.Now().UTC().Year()
	for _, year := range []int{this, this - 1} {
		name := fmt.Sprint(year)
		if len(left[name].Journal) != len(pastDays(raw)[name].Journal) {
			t.Fatal("a recent year was moved", name)
		}
	}
	if err := a.archiveOld(); err != nil {
		t.Fatal(err)
	}
	if again, _ := a.current(); again.Revision != r.Revision {
		t.Fatal("a small desk was written again")
	}
}

func TestASmallDeskIsLeftAlone(t *testing.T) {
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), bigDesk(4))
	if err := a.archiveOld(); err != nil {
		t.Fatal(err)
	}
	if boundary(t, a) != "" || len(yearsBeside(t, a)) != 0 {
		t.Fatal("moved too early")
	}
}

func TestADeskStaysWholeWhenTheArchiveCannotBeWritten(t *testing.T) {
	raw := bigDesk(10)
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), raw)
	// Something else has the folder's name.
	folder := filepath.Join(a.dir, "archive")
	if err := os.WriteFile(folder, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if a.archiveOld() == nil || boundary(t, a) != "" {
		t.Fatal("years left the desk without a copy")
	}
	r, _ := a.current()
	if !bytes.Equal(encoded(pastDays(r.State)), encoded(pastDays(raw))) {
		t.Fatal("the desk changed")
	}
	// The same after the folder is right again, with one year already written.
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	year := fmt.Sprint(time.Now().UTC().Year() - 9)
	if err := storeYears(a.dir, oldYears{year: pastDays(raw)[year]}); err != nil {
		t.Fatal(err)
	}
	if err := a.archiveOld(); err != nil {
		t.Fatal(err)
	}
	wantDays(t, a, pastDays(raw))
}

func TestADamagedYearIsSetAside(t *testing.T) {
	a := liveApp(t)
	day := "2019-03-04"
	first := oldYears{"2019": {map[string]string{day: "First words"}, map[string]int64{day: 25}, nil, nil}}
	if err := storeYears(a.dir, first); err != nil {
		t.Fatal(err)
	}
	broken := []byte(`{"year":"2019","record":{"journal":{"2019-03-04":"First w`)
	if err := os.WriteFile(yearPath(a.dir, "2019"), broken, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadYear(a.dir, "2019"); err != store.ErrInvalid {
		t.Fatal(err)
	}
	// A backup says so instead of leaving the year out.
	if exportDesk(a.dir, filepath.Join(privateRoot(t), "desk.json"), time.Now()) == nil {
		t.Fatal("a backup left a year out without a word")
	}
	if err := storeYears(a.dir, first); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(filepath.Join(a.dir, "archive", "damaged-2019-*.json"))
	if len(kept) != 1 {
		t.Fatal(kept)
	}
	if raw, _ := os.ReadFile(kept[0]); !bytes.Equal(raw, broken) {
		t.Fatal("the damaged file changed")
	}
	if years := yearsBeside(t, a); len(years) != 1 {
		t.Fatal(years)
	}
}

func TestJoiningOldDays(t *testing.T) {
	day := "2019-03-04"
	year := func(note string, minutes int64) oldYears {
		return oldYears{"2019": {map[string]string{day: note}, map[string]int64{day: minutes}, nil, nil}}
	}
	got := oldYears{}
	for _, more := range []oldYears{year("Read", 25), year("Read chapter six", 50), year("Read", 10), year("Slept well", 0), year("Slept well", 0)} {
		got.join(more)
	}
	if got["2019"].Journal[day] != "Read chapter six\n\nSlept well" || got["2019"].History[day] != 50 {
		t.Fatal(got)
	}
	// A note that was emptied stays known, and gains words that come later.
	got = oldYears{}
	got.join(year("", 0))
	if note, ok := got["2019"].Journal[day]; !ok || note != "" {
		t.Fatal(got)
	}
	got.join(year("Later", 0))
	if got["2019"].Journal[day] != "Later" {
		t.Fatal(got)
	}
}

// linked marks both desks as paired, as startSync does.
func (p *syncPair) linked() {
	p.mac.peerStatus, p.reader.peerStatus = p.hub.status.get, p.twin.status.get
}

func TestOldYearsLeaveBothDesks(t *testing.T) {
	raw := agedDesk(t)
	p := newSyncPair(t, raw, newDesk(time.Now()))
	defer func() { p.stopHub() }()
	p.linked()
	// Before the first meeting it is unknown whether the other one can follow.
	if err := p.mac.archiveOld(); err != nil || boundary(t, p.mac) != "" {
		t.Fatal("moved before the Kindle was met", err)
	}
	p.meet()
	p.meet() // the next request tells the Mac that its answer arrived
	if err := p.mac.archiveOld(); err != nil || boundary(t, p.mac) == "" {
		t.Fatal("nothing moved", err)
	}
	p.meet()
	if boundary(t, p.reader) != boundary(t, p.mac) {
		t.Fatal(boundary(t, p.reader), boundary(t, p.mac))
	}
	wantDays(t, p.mac, pastDays(raw))
	wantDays(t, p.reader, pastDays(raw))
	// Both keep working.
	edit(t, p.reader, set("pet", "owl"))
	p.meet()
}

func TestBothDesksArchiveApart(t *testing.T) {
	raw := agedDesk(t)
	p := newSyncPair(t, raw, raw)
	defer func() { p.stopHub() }()
	p.meet()
	old := fmt.Sprint(time.Now().UTC().Year()-6, "-05-06")
	edit(t, p.mac, fields{"kind": encoded("SaveNote"), "name": encoded(old), "value": encoded("Written on the Mac")})
	edit(t, p.reader, fields{"kind": encoded("SaveNote"), "name": encoded(old), "value": encoded("Written on the Kindle")})
	if err := p.mac.archiveOld(); err != nil {
		t.Fatal(err)
	}
	// The Kindle stopped at an earlier year.
	if _, err := p.reader.update(func(state json.RawMessage) (json.RawMessage, error) {
		var s fields
		deskDecode(state, &s)
		last := old[:4] + "-12-31"
		moved := s.takeOld(last)
		s[archiveFeature] = encoded(last)
		return encoded(s), storeYears(p.reader.dir, moved)
	}); err != nil {
		t.Fatal(err)
	}
	p.meet()
	if boundary(t, p.reader) != boundary(t, p.mac) || boundary(t, p.mac) <= old {
		t.Fatal(boundary(t, p.reader), boundary(t, p.mac))
	}
	for _, c := range []struct {
		a    *app
		text string
	}{{p.mac, "Written on the Mac"}, {p.reader, "Written on the Kindle"}} {
		got, want := everything(t, c.a), pastDays(raw)
		if note := got[old[:4]].Journal[old]; !strings.Contains(note, c.text) {
			t.Fatal(c.text, "is gone:", note)
		}
		for year := range want {
			if len(got[year].Journal) != len(want[year].Journal) || len(got[year].History) != len(want[year].History) {
				t.Fatal("lost days of", year)
			}
		}
	}
}

// Notes for old days are written on both sides while the two archive, restart
// and lose answers. No words may go missing from the pair.
func TestArchivingSurvivesFaults(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		rng := rand.New(rand.NewSource(seed))
		start := newDesk(time.Now())
		p := newSyncPair(t, start, start)
		p.meet()
		this := time.Now().UTC().Year()
		wrote := map[string]string{} // words to day
		write := func() {
			a := p.mac
			if rng.Intn(2) == 0 {
				a = p.reader
			}
			day := fmt.Sprintf("%d-0%d-1%d", this-rng.Intn(6), 1+rng.Intn(9), rng.Intn(9))
			words := fmt.Sprintf("words %d.", len(wrote))
			if old := everything(t, a)[day[:4]].Journal[day]; old != "" {
				words = old + "\n" + words
			}
			edit(t, a, fields{"kind": encoded("SaveNote"), "name": encoded(day), "value": encoded(words)})
			wrote[words[strings.LastIndex(words, "words"):]] = day
		}
		archive := func(a *app) {
			last := fmt.Sprint(this-2-rng.Intn(4), "-12-31")
			fail := rng.Intn(3) == 0
			_, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
				var s fields
				deskDecode(state, &s)
				last = max(last, archivedTo(s))
				moved := s.takeOld(last)
				s[archiveFeature] = encoded(last)
				if err := changeYears(a.dir, moved, true); err != nil {
					return nil, err
				}
				if fail { // The power goes after the files and before the desk.
					return nil, errSave
				}
				return encoded(s), nil
			})
			if err != nil && !fail {
				t.Fatal(err)
			}
		}
		for step := 0; step < 50; step++ {
			switch n := rng.Intn(12); {
			case n < 6:
				write()
			case n == 6:
				p.restartHub()
			case n == 7:
				p.restartTwin()
			case n == 8:
				archive(p.mac)
			case n == 9:
				archive(p.reader)
			default:
				lose := rng.Intn(2) == 0
				p.twin.loseReply = func() bool {
					for i := rng.Intn(3); i > 0; i-- {
						write()
					}
					return lose
				}
				_ = p.twin.round(context.Background())
			}
		}
		p.meet()
		both := everything(t, p.mac)
		both.join(everything(t, p.reader))
		for words, day := range wrote {
			if !strings.Contains(both[day[:4]].Journal[day], words) {
				t.Errorf("seed %d lost %q of %s", seed, words, day)
			}
		}
		if last := boundary(t, p.mac); last != "" {
			r, _ := p.mac.current()
			for _, days := range pastDays(r.State) {
				for day := range days.Journal {
					if day <= last {
						t.Errorf("seed %d brought %s back to the desk", seed, day)
					}
				}
			}
		}
		p.stopHub()
	}
}

// olderHub makes the computer answer as a version that knows no archive.
func (p *syncPair) olderHub() {
	p.stopHub()
	server := p.hub.server()
	inner := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(featuresHeader, strings.ReplaceAll(r.Header.Get(featuresHeader), archiveFeature, "older"))
		inner.ServeHTTP(olderAnswer{w}, r)
	})
	p.address, p.stopHub = serveFixture(p.t, server, p.address)
	if err := saveAddresses(p.readerPeer.home, []string{p.address}); err != nil {
		p.t.Fatal(err)
	}
}

// An older version would take the missing years for its own to put back.
func TestAnOlderDeviceNeverSeesATrimmedDesk(t *testing.T) {
	raw := agedDesk(t)
	p := newSyncPair(t, raw, newDesk(time.Now()))
	defer func() { p.stopHub() }()
	p.linked()
	p.olderHub()
	p.meet()
	for _, a := range []*app{p.mac, p.reader} {
		if err := a.archiveOld(); err != nil || boundary(t, a) != "" {
			t.Fatal("moved although the other is older", err)
		}
	}
	// A desk that was trimmed alone and then meets an older device.
	for _, trim := range []func(*syncPair) *app{func(p *syncPair) *app { return p.mac }, func(p *syncPair) *app { return p.reader }} {
		q := newSyncPair(t, raw, raw)
		q.meet()
		a := trim(q)
		a.peerArchives.Store(true)
		if err := a.archiveOld(); err != nil || boundary(t, a) == "" {
			t.Fatal(err)
		}
		q.olderHub()
		if q.twin.round(context.Background()) == nil {
			t.Fatal("a trimmed desk was shared with an older device")
		}
		wantDays(t, q.mac, pastDays(raw))
		wantDays(t, q.reader, pastDays(raw))
		q.stopHub()
	}
}

type olderAnswer struct{ http.ResponseWriter }

func (o olderAnswer) WriteHeader(code int) {
	h := o.Header()
	h.Set(featuresHeader, strings.ReplaceAll(h.Get(featuresHeader), archiveFeature, "older"))
	o.ResponseWriter.WriteHeader(code)
}
func (o olderAnswer) Write(b []byte) (int, error) {
	h := o.Header()
	h.Set(featuresHeader, strings.ReplaceAll(h.Get(featuresHeader), archiveFeature, "older"))
	return o.ResponseWriter.Write(b)
}

func TestABackupCarriesTheArchive(t *testing.T) {
	raw := bigDesk(10)
	root := privateRoot(t)
	a := openDesk(t, filepath.Join(root, "desk"), raw)
	if err := a.archiveOld(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "desk.json")
	if err := exportDesk(a.dir, file, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, _, err := inspectDesk(file)
	if err != nil || p.ArchivedYears != len(yearsBeside(t, a)) || p.ArchivedYears == 0 {
		t.Fatal(p, err)
	}
	entries := 0
	for _, days := range pastDays(raw) {
		entries += len(days.Journal)
	}
	if p.Entries != entries {
		t.Fatal("the preview counts", p.Entries, "of", entries)
	}
	into := filepath.Join(root, "restored")
	if err := restoreDesk(file, into, p.Digest); err != nil {
		t.Fatal(err)
	}
	wantDays(t, openDesk(t, into, nil), pastDays(raw))

	// A year that does not hold together is refused.
	data, _ := os.ReadFile(file)
	var b portable
	json.Unmarshal(data, &b)
	for name, year := range map[string]oldYear{
		"another year": {map[string]string{"2011-01-01": "x"}, map[string]int64{}, nil, nil},
		"no minutes":   {map[string]string{"2012-01-01": "x"}, nil, nil, nil},
		"below zero":   {map[string]string{}, map[string]int64{"2012-01-01": -1}, nil, nil},
	} {
		b.Record.Archive = oldYears{"2012": year}
		body, _ := json.Marshal(b.Record)
		forged, _ := json.Marshal(portable{b.Record, fingerprint(body)})
		if _, _, err := inspectBytes(forged); err == nil {
			t.Error(name, "was accepted")
		}
	}
}

func TestReadingTheArchive(t *testing.T) {
	a := liveApp(t)
	if w := call(a, "POST", "/v2/archive", a.write, nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"years":[]}` {
		t.Fatal(w.Code, w.Body)
	}
	if err := storeYears(a.dir, oldYears{"2019": {map[string]string{"2019-03-04": "Read"}, map[string]int64{"2019-03-04": 25}, nil, nil}}); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]struct {
		code int
		text string
	}{"": {200, `{"years":["2019"]}`}, "2019": {200, `{"journal":{"2019-03-04":"Read"},"history":{"2019-03-04":25}}`}, "2018": {404, ""}, "../state.A": {422, ""}, "201": {422, ""}} {
		w := call(a, "POST", "/v2/archive", a.write, []byte(body))
		if w.Code != want.code || strings.TrimSpace(w.Body.String()) != want.text {
			t.Error(body, w.Code, w.Body)
		}
	}
	if w := call(a, "POST", "/v2/archive", "wrong", nil); w.Code == 200 {
		t.Fatal("read without the page's key")
	}
}

func TestADayThatRanAheadLeavesThePresentAlone(t *testing.T) {
	var s fields
	deskDecode(bigDesk(10), &s)
	s["day"] = encoded("2099-01-01")
	next, moved := trimmed(encoded(s))
	last := fmt.Sprint(time.Now().Year() - 1)
	for year := range moved {
		if year >= last {
			t.Fatal("moved", year)
		}
	}
	if !validDesk(next) {
		t.Fatal("not a desk")
	}
}
