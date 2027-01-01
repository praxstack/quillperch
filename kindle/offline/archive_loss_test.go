package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const oldDay = "2019-03-04"

func oldNote(words string, minutes int64) oldYears {
	return oldYears{"2019": {map[string]string{oldDay: words}, map[string]int64{oldDay: minutes}, nil, nil}}
}

func noteOp(day, words string) fields {
	return fields{"kind": encoded("SaveNote"), "name": encoded(day), "value": encoded(words)}
}

func TestJoinNotes(t *testing.T) {
	for _, c := range [][3]string{
		{"unpaid", "paid", "unpaid\n\npaid"},
		{"Read", "Reading", "Read\n\nReading"},
		{"Read", "Read chapter six", "Read chapter six"},
		{"Read chapter six", "Read", "Read chapter six"},
		{"chess\n\nmove one", "move one\nmove two", "chess\n\nmove one\nmove two"},
		{"a\n\nb", "a\n\nc", "a\n\nb\n\nc"},
		{"", "a", "a"}, {"a", "", "a"}, {"", "", ""},
	} {
		got := joinNotes(c[0], c[1])
		if got != c[2] {
			t.Errorf("%q and %q: %q", c[0], c[1], got)
		}
		// The other device joins the result to what it had. Then both agree.
		if joinNotes(c[1], got) != got || joinNotes(got, c[0]) != got {
			t.Errorf("%q does not settle", got)
		}
	}
}

func oldPair(t *testing.T, words string) *syncPair {
	t.Helper()
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	for _, a := range []*app{p.mac, p.reader} {
		if err := storeYears(a.dir, oldNote(words, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.mac.update(func(state json.RawMessage) (json.RawMessage, error) {
		var s fields
		deskDecode(state, &s)
		s[archiveFeature] = encoded("2019-12-31")
		return encoded(s), nil
	}); err != nil {
		t.Fatal(err)
	}
	p.meet()
	return p
}

func (p *syncPair) wantOld(want string) {
	p.t.Helper()
	for name, a := range map[string]*app{"computer": p.mac, "Kindle": p.reader} {
		if got := everything(p.t, a)["2019"].Journal[oldDay]; got != want {
			p.t.Errorf("%s: %q, not %q", name, got, want)
		}
	}
}

func TestACorrectedOldNoteStays(t *testing.T) {
	p := oldPair(t, "unpaid")
	defer func() { p.stopHub() }()
	edit(t, p.reader, noteOp(oldDay, "paid"))
	p.meet()
	p.wantOld("paid")
}

func TestALostAnswerDoublesNoWords(t *testing.T) {
	p := oldPair(t, "chess")
	defer func() { p.stopHub() }()
	edit(t, p.reader, noteOp(oldDay, "chess\nmove one"))
	p.twin.loseReply = func() bool { return true }
	_ = p.twin.round(context.Background())
	edit(t, p.reader, noteOp(oldDay, "chess\nmove one\nmove two"))
	p.meet()
	p.wantOld("chess\nmove one\nmove two")
}

func TestBothSidesOldEditsArriveEverywhere(t *testing.T) {
	p := oldPair(t, "chess")
	defer func() { p.stopHub() }()
	edit(t, p.mac, noteOp(oldDay, "new sentence"))
	edit(t, p.reader, set("pet", "owl"))
	p.meet()
	p.wantOld("new sentence")
}

// A year file can have its name before the folder is safely on the disk. The
// desk must not let go of the days until it is.
func TestARetrySyncsTheArchiveAgain(t *testing.T) {
	dir := privateRoot(t)
	if storeYears(dir, oldNote("first", 1)) != nil {
		t.Fatal("no archive")
	}
	was := syncFolder
	defer func() { syncFolder = was }()
	syncFolder = func(*os.File) error { return errors.New("synthetic") }
	for try := 0; try < 2; try++ {
		if storeYears(dir, oldNote("first\nsecond", 1)) == nil {
			t.Fatal("called safe on try", try)
		}
	}
}

func TestABackupHoldsADayOnce(t *testing.T) {
	raw := newDesk(time.Now())
	var s fields
	deskDecode(raw, &s)
	s["journal"], s["history"] = encoded(map[string]string{oldDay: "chess"}), encoded(map[string]int{oldDay: 25})
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), encoded(s))
	// The trim wrote the year, and was cut off before it saved the desk.
	years := oldNote("chess", 25)
	years["2018"] = oldYear{map[string]string{"2018-01-01": "only here"}, map[string]int64{}, nil, nil}
	if err := storeYears(a.dir, years); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(privateRoot(t), "a.json")
	if err := a.backUp(file); err != nil {
		t.Fatal(err)
	}
	if p, _, err := inspectDesk(file); err != nil || p.Entries != 2 || p.Minutes != 25 {
		t.Fatal(p.Entries, p.Minutes, err)
	}
	if got := oldNote("other words", 25).besides(encoded(s)); got["2019"].Journal[oldDay] != "other words" {
		t.Fatal("left out words that the desk lacks", got)
	}
}

// The trim can come between the two looks that a round takes at the desk.
func TestATrimDuringARoundIsNotSentToAnOlderDevice(t *testing.T) {
	raw := agedDesk(t)
	p := newSyncPair(t, raw, raw)
	defer func() { p.stopHub() }()
	p.meet()
	p.olderHub()
	p.twin.betweenReads = func() {
		p.twin.betweenReads = nil
		p.reader.peerArchives.Store(true) // as the last connection said
		if err := p.reader.archiveOld(); err != nil {
			t.Error(err)
		}
	}
	before := p.desk(p.mac).ID
	if err := p.twin.round(context.Background()); !errors.Is(err, errRefused) {
		t.Fatal("a trimmed desk went out", err)
	}
	if p.desk(p.mac).ID != before {
		t.Fatal("the other desk changed")
	}
}

func TestARestoredDeskAppearsWhole(t *testing.T) {
	root := privateRoot(t)
	dir := filepath.Join(root, "Restored now")
	was := syncFolder
	defer func() { syncFolder = was }()
	seen := false
	syncFolder = func(f *os.File) error {
		if strings.HasSuffix(filepath.Clean(f.Name()), "archive") {
			seen = true
			if _, err := os.Lstat(dir); err == nil {
				t.Error("the desk can be opened before its old years are there")
			}
		}
		return was(f)
	}
	if err := restoreVerified(dir, newDesk(time.Now()), transferRecord{Archive: oldNote("chess", 25)}); err != nil || !seen {
		t.Fatal(err, seen)
	}
	left, _ := os.ReadDir(root)
	if days, err := allYears(dir); err != nil || days["2019"].Journal[oldDay] != "chess" || len(left) != 1 {
		t.Fatal(days, err, left)
	}
	if restoreVerified(dir, newDesk(time.Now()), transferRecord{}) == nil {
		t.Fatal("wrote over a desk")
	}
	bad := transferRecord{Pictures: map[string][]byte{strings.Repeat("0", 64): []byte("x")}}
	if restoreVerified(filepath.Join(root, "Restored later"), newDesk(time.Now()), bad) == nil {
		t.Fatal("restored without a picture")
	}
	if left, _ = os.ReadDir(root); len(left) != 1 {
		t.Fatal("left a part behind", left)
	}
}

func TestCorrectingTheDateKeepsTheArchiveInView(t *testing.T) {
	this := time.Now().Format("2006")
	var s fields
	deskDecode(newDesk(time.Now().AddDate(2, 0, 0)), &s)
	s[archiveFeature] = encoded(this + "-12-31")
	years := oldNote("chess", 25)
	years[this] = oldYear{map[string]string{this + "-01-02": "present"}, map[string]int64{this + "-01-02": 50}, nil, nil}
	data, err := backupBytes(encoded(s), time.Now(), nil, years)
	if err != nil {
		t.Fatal(err)
	}
	root := privateRoot(t)
	file, dir := filepath.Join(root, "a.json"), filepath.Join(root, "Restored now")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, _, err := inspectDesk(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = restoreCurrent(file, dir, p.Digest+":"+p.Today); err != nil {
		t.Fatal(err)
	}
	a := openDesk(t, dir, nil)
	r, _ := a.current()
	live, beside := pastDays(r.State), yearsBeside(t, a)
	if boundary(t, a) != "2019-12-31" || live[this].Journal[this+"-01-02"] != "present" || live[this].History[this+"-01-02"] != 50 || len(beside) != 1 {
		t.Fatal(boundary(t, a), live, beside)
	}
}

func TestMeetingTheOtherDeviceStartsAPass(t *testing.T) {
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), newDesk(time.Now()))
	a.meets(announced)
	if a.agrees(""); len(a.tidyNow) != 0 {
		t.Fatal("a pass before both hold the same desk")
	}
	a.agrees(announced)
	a.agrees(announced)
	if len(a.tidyNow) != 1 {
		t.Fatal("no pass was asked for")
	}
}

// Two devices that were apart for years add their minutes up before a year
// moves. In the year files only the larger number would stay.
func TestMinutesEarnedApartAddUpBeforeTheyMove(t *testing.T) {
	raw := agedDesk(t)
	p := newSyncPair(t, raw, raw)
	defer func() { p.stopHub() }()
	p.linked()
	p.meet()
	day := fmt.Sprint(time.Now().UTC().Year()-6, "-05-06")
	earn := func(a *app, minutes int64) {
		if _, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
			var s fields
			history := map[string]int64{}
			deskDecode(state, &s)
			deskDecode(s["history"], &history)
			history[day] += minutes
			s["history"] = encoded(history)
			return encoded(s), nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	before := pastDays(raw)[day[:4]].History[day]
	earn(p.mac, 25)
	earn(p.reader, 30)
	// Both start again, and look at the desk as soon as they hear of each other.
	for _, a := range []*app{p.mac, p.reader} {
		a.peerArchives.Store(false)
		a.meets(announced)
		if err := a.archiveOld(); err != nil || boundary(t, a) != "" {
			t.Fatal("moved before both agreed", err)
		}
	}
	p.meet()
	p.meet() // the next request tells the Mac that its answer arrived
	for _, a := range []*app{p.mac, p.reader} {
		if err := a.archiveOld(); err != nil || boundary(t, a) == "" {
			t.Fatal("nothing moved", err)
		}
	}
	p.meet()
	for _, a := range []*app{p.mac, p.reader} {
		if days, err := loadYear(a.dir, day[:4]); err != nil || days.History[day] != before+55 {
			t.Error("minutes", days.History[day], "of", before+55, err)
		}
	}
}

func noted(text string, was ...string) dayNote {
	d := dayNote{text: text}
	for i, old := range was {
		d.was = append(d.was, oldText{int64(i), old})
	}
	return d.after()
}

func TestAnEditReplacesWhatItWasMadeFrom(t *testing.T) {
	for _, c := range []struct {
		x, y dayNote
		want string
	}{
		{noted("Meet at 10:30"), noted("Meet at 10", "Meet at 10:30"), "Meet at 10"},
		{noted("", "chess"), noted("chess"), ""},
		{noted("chess", "chess", "castle"), noted("castle", "chess"), "chess"}, // taken back
		{noted("chess\ncastle", "chess"), noted("chess\npin", "chess"), "chess\ncastle\npin"},
		{noted("a\n\nb"), noted("b\n\na"), "a\n\nb"},
		{noted("one"), noted("two"), "one\n\ntwo"},
		{noted("heading\nleft"), noted("heading\nright"), "heading\nleft\nright"},
		{noted("a\n\nb"), noted("a\n\nc"), "a\n\nb\n\nc"},
	} {
		both, turned := joinDay(c.x, c.y), joinDay(c.y, c.x)
		if both.text != c.want || string(encoded(both.was)) != string(encoded(turned.was)) || turned.text != both.text {
			t.Errorf("%q and %q: %q, %q", c.x.text, c.y.text, both.text, turned.text)
		}
		for _, one := range []dayNote{c.x, c.y, both} {
			again := joinDay(one, both)
			if again.text != both.text || string(encoded(again.was)) != string(encoded(both.was)) {
				t.Errorf("%q does not settle: %q", both.text, again.text)
			}
		}
	}
	// A long line of edits still replaces the first text, and stays short.
	d := noted("0")
	for i := 1; i < 100; i++ {
		d = dayNote{text: strconv.Itoa(i)}.after(d)
	}
	if len(d.was) != maxOldTexts || d.n() != 99 || joinDay(d, noted("98", "97")).text != "99" {
		t.Fatal(d)
	}
}

func TestBothAddToAnOldNoteAndAnAnswerIsLost(t *testing.T) {
	p := oldPair(t, "chess")
	defer func() { p.stopHub() }()
	edit(t, p.mac, noteOp(oldDay, "chess\ncastle"))
	edit(t, p.reader, noteOp(oldDay, "chess\npin"))
	p.twin.loseReply = func() bool { return true }
	_ = p.twin.round(context.Background())
	edit(t, p.reader, noteOp(oldDay, "chess\npin\nfork"))
	p.meet()
	for _, a := range []*app{p.mac, p.reader} {
		got := everything(t, a)["2019"].Journal[oldDay]
		for _, word := range []string{"chess", "castle", "pin", "fork"} {
			if strings.Count(got, word) != 1 {
				t.Errorf("%q", got)
			}
		}
	}
	p.wantOld(everything(t, p.mac)["2019"].Journal[oldDay])
}

// One side let a year go while the other edited it.
func TestAnEditMeetsAYearThatMoved(t *testing.T) {
	raw := agedDesk(t)
	day := fmt.Sprint(time.Now().UTC().Year()-6, "-05-06")
	for _, words := range []string{"No", ""} {
		p := newSyncPair(t, raw, raw)
		p.meet()
		if err := p.mac.archiveOld(); err != nil || boundary(t, p.mac) == "" {
			t.Fatal(err)
		}
		edit(t, p.reader, noteOp(day, words))
		p.meet()
		p.meet()
		for _, a := range []*app{p.mac, p.reader} {
			if got := everything(t, a)[day[:4]].Journal[day]; got != words {
				t.Errorf("%q, not %q", got[:min(len(got), 40)], words)
			}
		}
		p.stopHub()
	}
}

// Without a wait, or after the wait that follows a failure.
func TestLaterEditsOfOldYearsTravelAtOnce(t *testing.T) {
	p := oldPair(t, "one")
	defer func() { p.stopHub() }()
	for _, words := range []string{"two", "three"} {
		for _, a := range []*app{p.mac, p.reader} {
			edit(t, a, noteOp(oldDay, words+" "+fmt.Sprint(a == p.mac)))
			if err := p.twin.round(context.Background()); err != nil {
				t.Fatal(err)
			}
			p.wantOld(words + " " + fmt.Sprint(a == p.mac))
		}
	}
	// A waiting round ends when either side edits an old year.
	p.twin.status.set("connected")
	for _, a := range []*app{p.mac, p.reader} {
		words := "four " + fmt.Sprint(a == p.mac)
		began, saved := time.Now(), make(chan error, 1)
		time.AfterFunc(300*time.Millisecond, func() {
			_, err := a.apply([]fields{noteOp(oldDay, words)})
			saved <- err
		})
		rounds := 0
		for ; p.mac.yearSums().digest() != p.reader.yearSums().digest() || everything(t, p.reader)["2019"].Journal[oldDay] != words; rounds++ {
			if err := p.twin.round(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if err := <-saved; err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > 5*time.Second || rounds > 4 {
			t.Error("took", took, "and rounds", rounds)
		}
		p.wantOld(words)
	}
}

func TestOneBadYearHoldsUpNoOther(t *testing.T) {
	p := oldPair(t, "one")
	defer func() { p.stopHub() }()
	// A folder in the place of a newer year cannot be written.
	if storeYears(p.mac.dir, oldYears{"2018": {map[string]string{"2018-01-02": "older"}, map[string]int64{}, nil, nil}, "2020": {map[string]string{"2020-01-02": "newer"}, map[string]int64{}, nil, nil}}) != nil ||
		os.MkdirAll(filepath.Join(yearPath(p.reader.dir, "2020"), "x"), 0700) != nil {
		t.Fatal("no archive")
	}
	if err := p.twin.round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if days, err := loadYear(p.reader.dir, "2018"); err != nil || days.Journal["2018-01-02"] != "older" {
		t.Fatal(days, err)
	}
	// Once it can be written, the next try brings it.
	os.RemoveAll(yearPath(p.reader.dir, "2020"))
	p.twin.yearsAfter = time.Time{}
	if err := p.twin.round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if days, err := loadYear(p.reader.dir, "2020"); err != nil || days.Journal["2020-01-02"] != "newer" {
		t.Fatal(days, err)
	}
}

func TestAYearThatMayNotBeOnTheDiskIsSavedAgain(t *testing.T) {
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), newDesk(time.Now()))
	was := syncFolder
	defer func() { syncFolder = was }()
	if storeYears(a.dir, oldNote("one", 1)) != nil {
		t.Fatal("no archive")
	}
	syncFolder = func(*os.File) error { return errors.New("synthetic") }
	if _, err := a.addYear("2019", oldNote("two", 1)["2019"]); err == nil || len(a.yearSums()) != 0 {
		t.Fatal("named a year that may be gone", err)
	}
	syncFolder = was
	if _, err := a.addYear("2019", oldNote("two", 1)["2019"]); err != nil || len(a.yearSums()) != 1 {
		t.Fatal(err)
	}
}

func TestABackupCountsADayOnce(t *testing.T) {
	var s fields
	deskDecode(newDesk(time.Now()), &s)
	s["journal"], s["history"] = encoded(map[string]string{oldDay: "Meet at 10:30"}), encoded(map[string]int{oldDay: 25})
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), encoded(s))
	if err := storeYears(a.dir, oldNote("Meet at 10", 50)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(privateRoot(t), "a.json")
	if err := a.backUp(file); err != nil {
		t.Fatal(err)
	}
	p, _, record, err := inspectBackup(file)
	if err != nil || p.Minutes != 50 || p.Entries != 1 || record.Archive["2019"].Journal[oldDay] != "Meet at 10" {
		t.Fatal(p.Minutes, p.Entries, err)
	}
}

// A corrected date can join two notes of this year to one that is too long.
func TestALongJoinedNoteIsShownInFull(t *testing.T) {
	this := time.Now().Format("2006")
	day := this + "-01-02"
	var s fields
	deskDecode(newDesk(time.Now()), &s)
	s["journal"], s[archiveFeature] = encoded(map[string]string{day: strings.Repeat("a", 800)}), encoded(this+"-12-31")
	older, left := bringBack(s, oldYears{this: {map[string]string{day: strings.Repeat("b", 800)}, map[string]int64{}, nil, nil}}, this)
	if len(older) != 0 || len(left) != 1 || deskUTF16Len(left[0].Text) != 1602 || !validDesk(encoded(s)) {
		t.Fatal(older, left)
	}
	dir := filepath.Join(privateRoot(t), "Restored now")
	if err := restoreVerified(dir, encoded(s), transferRecord{left: left}); err != nil {
		t.Fatal(err)
	}
	if names := openDesk(t, dir, nil).keptNames(); len(names) != 1 {
		t.Fatal("the whole note is not shown", names)
	}
}

// largeSync passes desks to the real handler without the network, so a busy
// computer cannot turn a slow request into the result.
type largeSync struct{ p *syncPair }

func (s largeSync) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "POST" || r.URL.Path != "/v2/sync" {
		return s.p.twin.link.RoundTrip(r)
	}
	w := httptest.NewRecorder()
	w.Header().Set(featuresHeader, announced)
	w.Header().Set(awakeHeader, "1")
	w.Header().Set(timerHeader, timerAny)
	s.p.hub.sync(w, r.Clone(context.Background()))
	return w.Result(), nil
}

// fullNotes is a desk with the longest note on each of so many days.
func fullNotes(t *testing.T, year, days int) []byte {
	t.Helper()
	notes := map[string]string{}
	first := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range days {
		notes[first.AddDate(0, 0, i).Format(time.DateOnly)] = strings.Repeat("复习笔记", 375)
	}
	var s fields
	deskDecode(newDesk(time.Now()), &s)
	s["journal"] = encoded(notes)
	if raw := encoded(s); len(raw) <= maxDesk && validDesk(raw) {
		return raw
	}
	t.Fatal("not a desk")
	return nil
}

// Two desks can be larger together than one may be. They have to agree before
// old years move, so the joined desk has to fit in an answer.
func TestTwoLargeDesksMeetAndAreTrimmed(t *testing.T) {
	const first, second = 640, 560
	p := newSyncPair(t, fullNotes(t, 2011, first), fullNotes(t, 2016, second))
	defer func() { p.stopHub() }()
	p.linked()
	p.twin.client.Transport = largeSync{p}
	for range 2 {
		if err := p.twin.round(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, a := range []*app{p.mac, p.reader} {
			if err := a.archiveOld(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, a := range map[string]*app{"Mac": p.mac, "reader": p.reader} {
		notes := 0
		for _, year := range everything(t, a) {
			notes += len(year.Journal)
		}
		if size := len(p.desk(a).State); notes != first+second || size > archiveAbove {
			t.Errorf("%s: %d notes, desk of %d bytes", name, notes, size)
		}
	}
	if _, err := p.mac.apply([]fields{noteOp(deskToday(), "new note")}); err != nil {
		t.Error(err)
	}
}

// Minutes of a block that is confirmed late belong to the day it ended, also
// when that day has moved. Saying it again, there or here, adds nothing.
func TestLateMinutesOfAnArchivedDay(t *testing.T) {
	var s fields
	deskDecode(newDesk(time.Now()), &s)
	s[archiveFeature] = encoded("2019-12-31")
	end := time.Date(2019, 3, 4, 12, 0, 0, 0, deskNow().Location()).UnixMilli()
	s.keepEnded([]endedBlock{{"one", end, 30, false}, {"two", end, 10, false}})
	p := newSyncPair(t, encoded(s), encoded(s))
	defer p.stopHub()
	p.linked()
	for _, a := range []*app{p.mac, p.reader} {
		if err := storeYears(a.dir, oldNote("book", 25)); err != nil {
			t.Fatal(err)
		}
	}
	p.meet()
	// The desk was not saved after the year file was, so it is said again.
	state := p.desk(p.mac).State
	for range 2 {
		var next fields
		deskDecode(state, &next)
		if !next.confirm(confirmOp("one")) {
			t.Fatal("not confirmed")
		}
		if _, moved, err := p.mac.fileOld(state, encoded(next)); err != nil || !moved {
			t.Fatal(moved, err)
		}
	}
	edit(t, p.mac, confirmOp("one"))
	edit(t, p.reader, confirmOp("one"))
	edit(t, p.reader, confirmOp("two"))
	p.meet()
	p.meet()
	for name, a := range map[string]*app{"Mac": p.mac, "reader": p.reader} {
		if got := everything(t, a)["2019"].History[oldDay]; got != 65 {
			t.Errorf("%s: %d minutes, want 25+30+10", name, got)
		}
	}
	if p.mac.yearSums().digest() != p.reader.yearSums().digest() {
		t.Error("the year files differ")
	}
}

// Both writers read the same text. The second one has to look again, also when
// the first edit came from the other device.
func TestASecondWriterOfAnOldNoteLooksAgain(t *testing.T) {
	p := oldPair(t, "start")
	defer func() { p.stopHub() }()
	edit(t, p.mac, set("pet", "owl"))
	read, err := p.mac.current()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.mac.applyTo(read.Revision, []fields{noteOp(oldDay, "start\nleft")}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.mac.applyTo(read.Revision, []fields{noteOp(oldDay, "start\nright")}); err != errMoved {
		t.Fatal("not refused", err)
	}
	p.meet()
	if read, err = p.reader.current(); err != nil {
		t.Fatal(err)
	}
	edit(t, p.mac, noteOp(oldDay, "start\nleft\nmore"))
	p.meet()
	if _, err := p.reader.applyTo(read.Revision, []fields{noteOp(oldDay, "start\nleft\nother")}); err != errMoved {
		t.Fatal("not refused after a sync", err)
	}
	p.wantOld("start\nleft\nmore")
}

// Words that come back are a new edit. An edit of their first time does not
// replace them.
func TestAnOldNoteCanGoBackToEarlierWords(t *testing.T) {
	p := oldPair(t, "north")
	defer func() { p.stopHub() }()
	edit(t, p.mac, noteOp(oldDay, "south"))
	p.meet()
	edit(t, p.mac, noteOp(oldDay, "north"))
	p.meet()
	p.wantOld("north")
	edit(t, p.mac, noteOp(oldDay, "south"))
	edit(t, p.reader, noteOp(oldDay, "west"))
	p.meet()
	for _, a := range []*app{p.mac, p.reader} {
		if got := everything(t, a)["2019"].Journal[oldDay]; !strings.Contains(got, "south") || !strings.Contains(got, "west") {
			t.Errorf("got %q", got)
		}
	}
}

func TestManyEditsOfAnOldNoteReplaceIt(t *testing.T) {
	p := oldPair(t, "wrong")
	defer func() { p.stopHub() }()
	for i := range 40 {
		edit(t, p.reader, noteOp(oldDay, fmt.Sprint("correct ", i)))
	}
	p.restartTwin()
	p.meet()
	p.wantOld("correct 39")
}

// Each device confirms another block while only one of them has moved the year.
func TestLateMinutesWhileOneDeviceHasMovedTheYear(t *testing.T) {
	for _, readerFirst := range []bool{false, true} {
		var s fields
		deskDecode(newDesk(time.Now()), &s)
		s["history"] = encoded(map[string]int{oldDay: 25})
		end := time.Date(2019, 3, 4, 12, 0, 0, 0, deskNow().Location()).UnixMilli()
		s.keepEnded([]endedBlock{{"one", end, 30, false}, {"two", end + 60000, 10, false}})
		p := newSyncPair(t, encoded(s), encoded(s))
		p.linked()
		p.meet()
		moved, live := p.mac, p.reader
		if readerFirst {
			moved, live = live, moved
		}
		// What archiveOld does, without megabytes of other days.
		if _, err := moved.update(func(state json.RawMessage) (json.RawMessage, error) {
			var s fields
			deskDecode(state, &s)
			old := s.takeOld("2019-12-31")
			s[archiveFeature] = encoded("2019-12-31")
			return encoded(s), changeYears(moved.dir, old, true)
		}); err != nil {
			t.Fatal(err)
		}
		edit(t, moved, confirmOp("one"))
		edit(t, live, confirmOp("two"))
		p.meet()
		p.restartTwin()
		p.meet()
		for _, a := range []*app{p.mac, p.reader} {
			if y := everything(t, a)["2019"]; y.History[oldDay] != 65 {
				t.Errorf("reader first %t: %d minutes, want 25+30+10; %v", readerFirst, y.History[oldDay], y.Late)
			}
		}
		p.stopHub()
	}
}
