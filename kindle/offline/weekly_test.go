package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func noon(day string) time.Time {
	at, _ := time.ParseInLocation(time.DateOnly, day, deskZone())
	return at.Add(12 * time.Hour)
}

func TestWeekTextSaysOnlyWhatWasDone(t *testing.T) {
	days := map[string]weekDay{
		"2026-12-28": {Tasks: []string{"Read", "Missed", "", ""}, Done: []string{"Read"}},
		"2026-12-29": {Tasks: []string{"Missed", "", "", ""}},
		"2027-01-01": {Done: []string{"From the future"}},
	}
	got := weekText(mondayOf(noon("2026-12-30")), "2026-12-30", days, map[string]int{"2026-12-28": 50, "2026-12-30": 75, "2026-12-27": 500})
	want := "\nWeek 53, 28 December 2026 to 3 January 2027\nFocus: 2 h 5 min\n" +
		"\nMonday 28 December, 50 min of focus\n- Read\n\nWednesday 30 December, 1 h 15 min of focus\n"
	if got != want {
		t.Fatalf("%q", got)
	}
	twice := map[string]weekDay{"2026-12-29": {Done: []string{"Read book", "Read\nbook"}}}
	if text := weekText(mondayOf(noon("2026-12-30")), "2026-12-30", twice, nil); strings.Count(text, "Read book") != 1 {
		t.Fatal(text)
	}
	if text := weekText(mondayOf(noon("2026-12-30")), "2026-12-30", map[string]weekDay{"2026-12-29": days["2026-12-29"]}, nil); text != "" {
		t.Fatal("a week with nothing done needs no note", text)
	}
	for day, week := range map[string]string{"2027-01-03": "2026-W53", "2027-01-04": "2027-W01", "2026-12-27": "2026-W52"} {
		if got := weekName(mondayOf(noon(day))); got != week {
			t.Error(day, got)
		}
	}
}

func TestWeekRemembersReplacedAndLatePriorities(t *testing.T) {
	var l noteLink
	desk := func(tasks []string, done ...bool) fields {
		return fields{"day": encoded("2026-12-28"), "tasks": encoded(tasks), "done": encoded(done)}
	}
	l.noteDone(desk([]string{"One", "Two", "", ""}, true, true))
	l.noteDone(desk([]string{"Three", "Two", "", ""}, false, false))
	if got := strings.Join(l.Days["2026-12-28"].Done, ","); got != "One" {
		t.Fatal(got)
	}
	ids := []string{tickID("2026-12-28", 0, "Three"), tickID("2026-12-27", 1, "Two")}
	l.noteLate("2026-12-28", ids)
	if len(l.Days["2026-12-28"].Done) != 1 {
		t.Fatal("today is still open")
	}
	l.noteLate("2026-12-29", ids)
	l.noteLate("2026-12-29", ids)
	if got := strings.Join(l.Days["2026-12-28"].Done, ","); got != "One,Three" {
		t.Fatal(got)
	}
}

func TestWeeklyNote(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(weekPath(mondayOf(deskNow()))))
	notesCall(t, a, "weekly", "on", false)
	notesCall(t, a, "link", root, true)
	edit(t, a, priority("Read"), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(true), "day": encoded(deskToday())})
	notesCall(t, a, "status", "", true)
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("off until chosen")
	}
	notesCall(t, a, "weekly", "maybe", false)
	if got := notesCall(t, a, "weekly", "on", true); !strings.Contains(got, `"weekly":"Pixel/Weekly/`) || strings.Contains(got, "problem") {
		t.Fatal(got)
	}
	text := readMD(t, path)
	if strings.Count(text, "- Read\n") != 1 || strings.Contains(text, "[") {
		t.Fatal(text)
	}
	// With the only finished priority unticked, the note claims nothing.
	tick := func(on bool) {
		edit(t, a, fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(on), "day": encoded(deskToday())})
		notesCall(t, a, "status", "", true)
	}
	tick(false)
	if text = readMD(t, path); strings.Contains(text, "Read") || strings.Contains(text, "Week ") {
		t.Fatal(text)
	}
	tick(true)
	if text = readMD(t, path); strings.Count(text, "- Read\n") != 1 {
		t.Fatal(text)
	}
	// Words around the block stay, and unticking takes the line away again.
	writeMD(t, path, "Mine\n"+text+"\nAlso mine")
	tick(false)
	tick(true)
	edit(t, a, priority("Write"), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(false), "day": encoded(deskToday())})
	tick(true)
	notesCall(t, a, "status", "", true)
	text = readMD(t, path)
	if !strings.HasPrefix(text, "Mine\n") || !strings.HasSuffix(text, "\nAlso mine") || strings.Count(text, "pixel:start") != 1 ||
		!strings.Contains(text, "- Read\n- Write\n") {
		t.Fatal(text)
	}
	// Linking the folder again must not mistake the desk's own text for an edit.
	notesCall(t, a, "unlink", "", true)
	notesCall(t, a, "link", root, true)
	notesCall(t, a, "weekly", "on", true)
	edit(t, a, priority("Third"), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(true), "day": encoded(deskToday())})
	notesCall(t, a, "status", "", true)
	if text = readMD(t, path); !strings.Contains(text, "- Third\n") {
		t.Fatal(text)
	}
	// What a person changes, or removes, is theirs.
	for _, theirs := range []string{strings.Replace(text, "Third", "My words", 1), "Only mine\n"} {
		writeMD(t, path, theirs)
		edit(t, a, priority("Later "+theirs[:3]), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(true), "day": encoded(deskToday())})
		if got := notesCall(t, a, "status", "", true); readMD(t, path) != theirs || strings.Contains(got, "problem") {
			t.Fatal(readMD(t, path), got)
		}
	}
	// Finished and replaced between two passes still counts. Corrected words
	// count once.
	done := func(on bool) fields {
		return fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(on), "day": encoded(deskToday())}
	}
	b := liveApp(t)
	quick := t.TempDir()
	notesCall(t, b, "link", quick, true)
	notesCall(t, b, "weekly", "on", true)
	edit(t, b, priority("Quick"), done(true))
	edit(t, b, priority("Slow"), done(false))
	notesCall(t, b, "status", "", true)
	quickNote := filepath.Join(quick, filepath.FromSlash(weekPath(mondayOf(deskNow()))))
	if text = readMD(t, quickNote); !strings.Contains(text, "- Quick\n") || strings.Contains(text, "Slow") {
		t.Fatal(text)
	}
	edit(t, b, priority("Tpyo"), done(true))
	notesCall(t, b, "status", "", true)
	edit(t, b, priority("Typo"), done(true))
	notesCall(t, b, "status", "", true)
	if text = readMD(t, quickNote); !strings.Contains(text, "- Quick\n- Typo\n") || strings.Contains(text, "Tpyo") {
		t.Fatal(text)
	}
	// A week from before the switch is left alone, whatever is there.
	now := deskNow()
	last := filepath.Join(root, filepath.FromSlash(weekPath(mondayOf(now).AddDate(0, 0, -7))))
	os.MkdirAll(last, 0700)
	os.Remove(path)
	notesCall(t, a, "weekly", "off", true)
	notesCall(t, a, "weekly", "on", true)
	if text = readMD(t, path); !strings.Contains(text, "- Later") {
		t.Fatal(text)
	}
	os.Remove(last)
	notesCall(t, a, "status", "", true)
	if _, err := os.Stat(last); !os.IsNotExist(err) {
		t.Fatal("wrote a week from before the switch")
	}
	// Another folder needs its own choice.
	other := t.TempDir()
	notesCall(t, a, "link", other, true)
	if got := notesCall(t, a, "status", "", true); strings.Contains(got, `"weekly"`) {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(other, "Pixel/Weekly")); !os.IsNotExist(err) {
		t.Fatal("one folder's week reached another")
	}
	notesCall(t, a, "weekly", "off", true)
	if got := notesCall(t, a, "status", "", true); strings.Contains(got, "weekly") {
		t.Fatal(got)
	}
}

func TestWeekSwitchedOffAndOnKeepsWhatItSaid(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.MkdirAll(filepath.Join(root, "Pixel/Weekly"), 0700)
	last := mondayOf(noon("2026-12-27"))
	days := map[string]weekDay{"2026-12-27": {Done: []string{"Read", "- odd one"}}}
	text := weekText(last, "2026-12-28", days, map[string]int{"2026-12-27": 25})
	file := filepath.Join(root, filepath.FromSlash(weekPath(last)))
	writeMD(t, file, "Mine\n"+blockStart+sealWeek(text)+blockEnd)
	l := noteLink{Folder: root, Daily: "YYYY-MM-DD"}
	if err := l.startWeeks(markdownFolder(root), noon("2026-12-28")); err != nil {
		t.Fatal(err)
	}
	if l.WeeksFrom != "2026-12-21" || weekText(last, "2026-12-28", l.Days, map[string]int{"2026-12-27": 25}) != text {
		t.Fatal(l.WeeksFrom, l.Days)
	}
	writeMD(t, file, "Mine\n"+blockStart+strings.Replace(sealWeek(text), "Read", "Changed", 1)+blockEnd)
	l = noteLink{Folder: root, Daily: "YYYY-MM-DD"}
	if err := l.startWeeks(markdownFolder(root), noon("2026-12-28")); err != nil {
		t.Fatal(err)
	}
	if l.WeeksFrom != "2026-12-28" || len(l.Days) != 0 {
		t.Fatal(l.WeeksFrom, l.Days)
	}
}

func TestWeekStartsFromTheDailyNotes(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.MkdirAll(filepath.Join(root, "Pixel"), 0700)
	writeMD(t, filepath.Join(root, "Pixel/2026-12-28.md"), blockStart+"\n2026-12-28\n- [x] Read\n- [ ] Missed\n- [X] Write\n- [x] \n\nFocus: 5 min\n"+blockEnd)
	writeMD(t, filepath.Join(root, "Pixel/2026-12-29.md"), blockStart+"\n2026-12-01\n- [x] Another day\n- [ ] \n- [ ] \n- [ ] \n\n"+blockEnd)
	l := noteLink{Folder: root, Daily: "YYYY-MM-DD"}
	l.startWeek(markdownFolder(root), noon("2026-12-30"))
	if got := strings.Join(l.Days["2026-12-28"].Done, ","); got != "Read,Write" || len(l.Days) != 1 {
		t.Fatal(got, l.Days)
	}
	l.noteLate("2026-12-30", []string{tickID("2026-12-28", 1, "Missed")})
	if got := strings.Join(l.Days["2026-12-28"].Done, ","); got != "Read,Write,Missed" {
		t.Fatal("a late tick was not matched", got)
	}
}

func TestWeekWaitsForANoteItCannotRead(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	path := filepath.Join(root, filepath.FromSlash(weekPath(mondayOf(noon("2026-12-28")))))
	os.MkdirAll(filepath.Dir(path), 0700)
	writeMD(t, filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".icloud"), "")
	l := noteLink{Folder: root, Daily: "YYYY-MM-DD"}
	if err := l.startWeeks(markdownFolder(root), noon("2026-12-28")); err != errCloud {
		t.Fatal("its words would be lost", err)
	}
}

func TestReplacedPrioritiesStayTrueAndInTheirFolder(t *testing.T) {
	desk := func(day, task string, done bool) []byte {
		return encoded(fields{"day": encoded(day), "tasks": encoded([]string{task, "", "", ""}), "done": encoded([]bool{done, false, false, false})})
	}
	var p replacedPriorities
	p.note(desk("2026-12-28", "Private", true), desk("2026-12-28", "Other", false))
	if len(p.waiting()) != 0 {
		t.Fatal("kept while off")
	}
	p.follow("/a")
	p.note(desk("2026-12-28", "Private", true), desk("2026-12-28", "Other", false))
	if got := p.waiting(); len(got) != 1 || got[0].text != "Private" {
		t.Fatal(got)
	}
	p.follow("/a")
	if len(p.waiting()) != 1 {
		t.Fatal("lost before it was saved")
	}
	// Put back on the desk without its tick.
	p.note(desk("2026-12-28", "Other", false), desk("2026-12-28", "Private", false))
	if got := p.waiting(); len(got) != 0 {
		t.Fatal(got)
	}
	// Unticked just before the new day, so it is carried over as open.
	untick := fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(false), "day": encoded("2026-12-28")}
	p.note(desk("2026-12-28", "Read", true), desk("2026-12-29", "Read", false), untick)
	p.note(desk("2026-12-28", "Read", true), desk("2026-12-29", "", false), untick)
	if got := p.waiting(); len(got) != 0 {
		t.Fatal(got)
	}
	// Finished, and planned again for the next day.
	p.note(desk("2026-12-28", "Read", true), desk("2026-12-29", "Read", false))
	if got := p.waiting(); len(got) != 1 || got[0] != (replacedPriority{day: "2026-12-28", text: "Read", tick: tickID("2026-12-28", 0, "Read")}) {
		t.Fatal(got)
	}
	p.follow("/b")
	if len(p.waiting()) != 0 {
		t.Fatal("one folder's words reached another")
	}
}

func TestWeekKeepsAReplacedPriorityUntilTheClockIsChecked(t *testing.T) {
	a := liveApp(t)
	notesCall(t, a, "link", t.TempDir(), true)
	notesCall(t, a, "weekly", "on", true)
	edit(t, a, priority("Quick"), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(true), "day": encoded(deskToday())})
	edit(t, a, priority("Next"), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(false), "day": encoded(deskToday())})
	hold := func(on string) {
		if err := a.updateNotes(func(s fields) error { s["clockHold"] = []byte(on); return nil }); err != nil {
			t.Fatal(err)
		}
		notesCall(t, a, "status", "", true)
	}
	hold("true")
	if got := a.replaced.waiting(); len(got) != 1 {
		t.Fatal("lost while the clock was held", got)
	}
	hold("false")
	if got := a.replaced.waiting(); len(got) != 0 {
		t.Fatal(got)
	}
}

// The other device turned the day. Only its saved ticks tell whether the same
// words are planned again or were never finished.
func TestWeekAsksTheSavedTicksAboutRepeatedWords(t *testing.T) {
	for _, ticked := range []bool{true, false} {
		a := liveApp(t)
		notesCall(t, a, "link", t.TempDir(), true)
		notesCall(t, a, "weekly", "on", true)
		yesterday := daysAgo(1)
		day := func(date string, done bool) []byte {
			return encoded(fields{"day": encoded(date), "tasks": encoded([]string{"Read", "", "", ""}), "done": encoded([]bool{done, false, false, false})})
		}
		a.replaced.note(day(yesterday, true), day(deskToday(), false))
		if ticked {
			if err := a.rememberTicks("reader-ticks.json", []string{tickID(yesterday, 0, "Read")}); err != nil {
				t.Fatal(err)
			}
		}
		notesCall(t, a, "status", "", true)
		var link noteLink
		raw, _ := os.ReadFile(filepath.Join(a.dir, "notes.json"))
		if !deskDecode(raw, &link) || (len(link.Days[yesterday].Done) == 1) != ticked {
			t.Fatal(ticked, link.Days)
		}
	}
}

func TestWeekFollowsQuickChangesBetweenPasses(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(weekPath(mondayOf(deskNow()))))
	notesCall(t, a, "link", root, true)
	notesCall(t, a, "weekly", "on", true)
	set := func(text string, done bool) {
		edit(t, a, priority(text), fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(done), "day": encoded(deskToday())})
	}
	pass := func() string {
		notesCall(t, a, "status", "", true)
		return readMD(t, path)
	}
	// Its own mark inside a priority is no edit by a person.
	set("Find <!-- pixel:week:", true)
	pass()
	set("Read", false)
	set("Read", true)
	if text := pass(); !strings.Contains(text, "- Read\n") || !strings.Contains(text, "- Find") {
		t.Fatal(text)
	}
	// Unticked and replaced before the next pass.
	set("Read", false)
	other := priority("Other")
	other["index"] = encoded(1)
	edit(t, a, other)
	set("Write", false)
	if text := pass(); strings.Contains(text, "Read") || !strings.Contains(text, "- Find") {
		t.Fatal(text)
	}
	// Unticked, ticked again and replaced: finished after all.
	set("Write", true)
	pass()
	set("Write", false)
	set("Write", true)
	set("Next", false)
	if text := pass(); strings.Count(text, "- Write\n") != 1 || strings.Contains(text, "Next") {
		t.Fatal(text)
	}
}
