package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const oldDay = "2019-03-04"

func oldNote(words string, minutes int64) oldYears {
	return oldYears{"2019": {map[string]string{oldDay: words}, map[string]int64{oldDay: minutes}}}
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
	p.wantOld("unpaid\n\npaid")
}

func TestALostAnswerDoublesNoWords(t *testing.T) {
	p := oldPair(t, "chess")
	defer func() { p.stopHub() }()
	edit(t, p.reader, noteOp(oldDay, "move one"))
	p.twin.loseReply = func() bool { return true }
	_ = p.twin.round(context.Background())
	edit(t, p.reader, noteOp(oldDay, "move one\nmove two"))
	p.meet()
	p.wantOld("chess\n\nmove one\nmove two")
}

func TestBothSidesOldEditsArriveEverywhere(t *testing.T) {
	p := oldPair(t, "chess")
	defer func() { p.stopHub() }()
	edit(t, p.mac, noteOp(oldDay, "new sentence"))
	edit(t, p.reader, set("pet", "owl"))
	p.meet()
	p.wantOld("chess\n\nnew sentence")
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
	years["2018"] = oldYear{map[string]string{"2018-01-01": "only here"}, map[string]int64{}}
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
	raw := bigDesk(7)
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
	sent := p.hub.a.changed()
	if err := p.twin.round(context.Background()); !errors.Is(err, errRefused) {
		t.Fatal("a trimmed desk went out", err)
	}
	select {
	case <-sent:
		t.Fatal("the other desk changed")
	default:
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
	years[this] = oldYear{map[string]string{this + "-01-02": "present"}, map[string]int64{this + "-01-02": 50}}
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
	raw := bigDesk(7)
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
