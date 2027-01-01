package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clip(title, line, text string) string {
	return title + "\r\n- " + line + "\r\n\r\n" + text + "\r\n==========\r\n"
}

// Made-up books and words, in the shape the Kindle writes.
var clips = "\ufeff" + clip("Made Up Optics (Writer, Ann)", "Your Highlight on page 5 | Location 100-101 | Added on Monday, December 21, 2026 9:00:00 AM", "Light bends when it") +
	"\ufeff" + clip("Made Up Optics (Writer, Ann)", "Your Highlight on page 5 | Location 100-103 | Added on Monday, December 21, 2026 9:00:09 AM", "Light bends when it enters glass at an angle.") +
	clip("Made Up Optics (Writer, Ann)", "Your Note on page 5 | Location 103 | Added on Monday, December 21, 2026 9:01:00 AM", "Why does light bend?") +
	clip("Made Up Optics (Writer, Ann)", "Your Bookmark on page 9 | Location 180 | Added on Monday, December 21, 2026 9:02:00 AM", "") +
	clip("Erfundenes Buch: Teil 1/2", "Ihre Markierung auf Seite 12-13 | Hinzugefügt am Montag, 21. Dezember 2026 09:03:00", "Ein Satz mit genug Wörtern zum Lernen.") +
	clip("虚构的书", "您在位置 #1024-31的标注 | 添加于 2026年12月21日星期一 上午9:04:00", "一句话") +
	clip("Made Up Optics (Writer, Ann)", "Your Highlight on page 40 | Location 900-901 | Added on Monday, December 21, 2026 9:05:00 AM", " <You have reached the clipping limit for this item>") +
	"Unfinished (Entry)\r\n- Your Highlight on page 1 | Location 1-2 | Added on"

func TestReadClippings(t *testing.T) {
	rows := readClippings(clips)
	if len(rows) != 3 {
		t.Fatalf("%+v", rows)
	}
	for i, want := range []highlight{
		{Title: "Made Up Optics (Writer, Ann)", Text: "Light bends when it enters glass at an angle.", Note: "Why does light bend?", Place: "Locations 100 to 103"},
		{Title: "Erfundenes Buch: Teil 1/2", Text: "Ein Satz mit genug Wörtern zum Lernen.", Place: "Pages 12 to 13"},
		{Title: "虚构的书", Text: "一句话", Place: "Locations 1024 to 1031"},
	} {
		got := rows[i]
		if got.Title != want.Title || got.Text != want.Text || got.Note != want.Note || got.Place != want.Place || len(got.ID) != 32 {
			t.Errorf("%+v", got)
		}
	}
	whole := clips[:strings.Index(clips, "Unfinished")]
	if again := readClippings(whole + whole); len(again) != 3 {
		t.Fatal("the same marks twice", len(again))
	}
	for _, broken := range []string{"", "==========", "\n==========\n==========\n", "one line\n==========\n", strings.Repeat("- \n", 50)} {
		if len(readClippings(broken)) != 0 {
			t.Fatal(broken)
		}
	}
}

func TestReadClippingsOddities(t *testing.T) {
	text := clip("Code", "Your Highlight on page 1 | Location 1098-02 | Added on Monday", "<div>Hello world, a tag</div>") +
		clip("Code", "Your Highlight on page 2 | Location 1200-1201 | Added on Monday", "First line\r\n========== example\r\nLast line") +
		clip("Livro", "Ihre Markierung auf Seite 12 | Hinzugefügt am Montag", "Ein Satz aus dem Buch.") +
		clip("Livro", "Sua anotação na posição 12 | Adicionado na segunda-feira", "Another place") +
		clip("Code", "Your Highlight on page 1 | Location 1098-1110 | Added on Tuesday", "<div>Hello world, a tag</div> and more")
	var got []string
	for _, h := range readClippings(text) {
		got = append(got, fmt.Sprint(h.Place, "|", h.Text, "|", h.Note, "|", h.noted))
	}
	want := []string{
		"Locations 1200 to 1201|First line\n========== example\nLast line||false",
		"Page 12|Ein Satz aus dem Buch.||false",
		"Location 12|Another place||true",
		"Locations 1098 to 1110|<div>Hello world, a tag</div> and more||false", // moved, so the newest
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatal(strings.Join(got, "\n"))
	}
	if h := readClippings(text[:strings.Index(text, "Livro")])[0]; h.Place != "Locations 1098 to 1102" {
		t.Fatal(h.Place)
	}
}

func TestLimitTextIsNotAMarkedTag(t *testing.T) {
	for text, limit := range map[string]bool{"<stdio.h>": false, `<input type="text">`: false, "<div>Hello</div>": false,
		"<You have reached the clipping limit for this item>": true, "<您已达到本内容的剪贴上限>": true} {
		if limitText(text) != limit {
			t.Error(text)
		}
	}
	rows := readClippings(clip("Book", "Your Highlight on page 12 | Added on Monday", "The same words here") +
		clip("Book", "Your Highlight at location 12 | Added on Monday", "The same words here"))
	if len(rows) != 2 {
		t.Error("a page is not a location", rows)
	}
}

func TestDisconnectTakesOnlyTheCopy(t *testing.T) {
	a := liveApp(t)
	other := filepath.Join(a.dir, ".new-other")
	os.WriteFile(other, []byte("x"), 0600)
	os.Chtimes(other, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	a.highlightsOn(true)
	if err := a.takeHighlights("11-11", []byte(clips)); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(filepath.Dir(a.highlightsFile()), ".new-part"), []byte("Light bends"), 0600)
	a.notesMu.Lock() // A folder that does not answer.
	defer a.notesMu.Unlock()
	if err := a.highlightsOn(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(a.highlightsFile())); !os.IsNotExist(err) {
		t.Error("a part of the copy is still there")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("another file is gone")
	}
}

func TestDisconnectStopsAWriteThatHasBegun(t *testing.T) {
	a := liveApp(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	a.highlightsOn(true)
	if err := a.takeHighlights("11-11", []byte(clips)); err != nil {
		t.Fatal(err)
	}
	saves := 0
	w := ownNotes{markdownFolder(root), &noteLink{Folder: root}, "", "", map[string]*noteWait{}, func(string, heldNote) error { return nil }, func() error {
		saves++
		a.highlightsOn(false) // While the first book is on its way.
		a.highlightsOn(true)
		return nil
	}, nil}
	if err := a.deliverHighlights(w); err != nil {
		t.Fatal(err)
	}
	if books, _ := filepath.Glob(filepath.Join(root, "Pixel/Highlights/*.md")); len(books) != 0 || saves != 1 || len(w.link.Writes) != 0 {
		t.Fatal(books, saves, w.link.Writes)
	}
}

func TestHighlightsStayOffWhenNotSaved(t *testing.T) {
	a, _ := fixtureConnect(t)
	file := filepath.Join(a.dir, "connector-highlights.json")
	os.Remove(file)
	if err := os.MkdirAll(filepath.Join(file, "in the way"), 0700); err != nil {
		t.Fatal(err)
	}
	w := call(a, "POST", "/v2/connect", a.write, encoded(connectRequest{ID: "highlights", Action: "add"}))
	if w.Code == 200 || a.highlightsAccepted() || a.takeHighlights("9-9", []byte(clips)) == nil {
		t.Fatal("taken after a failed switch", w.Code)
	}
}

func TestBookFile(t *testing.T) {
	for title, want := range map[string]string{
		"Erfundenes Buch: Teil 1/2": "Erfundenes Buch Teil 1 2",
		"../../.hidden":             "hidden",
		"虚构的书":                      "虚构的书",
	} {
		if got := bookFile(title); got != "Pixel/Highlights/"+want+".md" || !markdownName(got) {
			t.Error(title, got)
		}
	}
	for _, title := range []string{"???", strings.Repeat("Long 书 ", 80), "Mine (other copy)"} {
		if got := bookFile(title); !markdownName(got) || len(filepath.Base(got)) > 200 {
			t.Error(title, got)
		}
	}
	if bookFile(strings.Repeat("a", 300)) == bookFile(strings.Repeat("a", 301)) {
		t.Error("two long titles share a note")
	}
	owners := map[string]string{}
	files := bookFiles([]highlight{{Title: "A: B"}, {Title: "A B"}, {Title: "a b"}, {Title: "A: B"}}, owners)
	if len(files) != 3 || files["A: B"] != "Pixel/Highlights/A B.md" || files["A B"] == files["a b"] || files["A B"] == files["A: B"] {
		t.Error("titles that look alike share a note", files)
	}
	if later := bookFiles([]highlight{{Title: "A B"}}, owners); later["A B"] != files["A B"] {
		t.Error("a book changed its note", later)
	}
	if raw := strings.ToLower(string(encoded(owners))); strings.Contains(raw, "a b") || strings.Contains(raw, "a: b") {
		t.Error("the ledger names a book", raw)
	}
	// Every likely name can be taken.
	id := fingerprint([]byte("A B"))[:32]
	files = bookFiles([]highlight{{Title: "A: B"}, {Title: "A B " + id[:8]}, {Title: "A B " + id[:8] + " 2"}, {Title: "A B " + id}, {Title: "A B"}}, map[string]string{})
	names := map[string]bool{}
	for _, name := range files {
		names[name] = true
	}
	if len(names) != 5 {
		t.Error("books share a note", files)
	}
	// A book can be called what the second name of another one would be.
	odd := strings.TrimSuffix(strings.TrimPrefix(files["A B"], "Pixel/Highlights/"), ".md")
	files = bookFiles([]highlight{{Title: "A: B"}, {Title: odd}, {Title: "A B"}}, map[string]string{})
	if files[odd] == files["A B"] {
		t.Error("two books share a note", files)
	}
}

func TestHighlightsToNotesAndCards(t *testing.T) {
	a, _ := fixtureConnect(t)
	root := t.TempDir()
	if a.takeHighlights("9-9", []byte(clips)) == nil {
		t.Fatal("taken while off")
	}
	if v := connectCall(t, a, connectRequest{ID: "highlights", Action: "check"}); v.Status != "off" || v.Enabled {
		t.Fatal(v)
	}
	connectCall(t, a, connectRequest{ID: "notes", Action: "add", Folder: root})
	if v := connectCall(t, a, connectRequest{ID: "highlights", Action: "add"}); v.Status != "connected" || !strings.Contains(v.Notice, "Open the desk") {
		t.Fatal(v)
	}
	if err := a.takeHighlights("9-9", []byte(clips)); err != nil {
		t.Fatal(err)
	}
	v := connectCall(t, a, connectRequest{ID: "highlights", Action: "check"})
	if len(v.Items) != 2 || v.Notice != "3 highlights from your Kindle." || v.Last == 0 {
		t.Fatalf("%+v", v)
	}
	notesCall(t, a, "status", "", true)
	path := filepath.Join(root, "Pixel/Highlights/Made Up Optics (Writer, Ann).md")
	text := readMD(t, path)
	if !strings.HasPrefix(text, "# Made Up Optics (Writer, Ann)\n\n> Light bends when it enters glass at an angle.\n\nNote: Why does light bend?\n\nLocations 100 to 103\n<!-- pixel:highlight:") {
		t.Fatal(text)
	}
	// A deleted highlight stays deleted, a person's words stay, and a new one is added once.
	writeMD(t, path, "My summary")
	more := clips[:strings.Index(clips, "Unfinished")] + clip("Made Up Optics (Writer, Ann)", "Your Highlight on page 6 | Location 120-121 | Added on Tuesday", "A new line about lenses and light.")
	for range 2 {
		if err := a.takeHighlights("10-10", []byte(more)); err != nil {
			t.Fatal(err)
		}
		a.marks.done = ""
		notesCall(t, a, "status", "", true)
	}
	if text = readMD(t, path); !strings.HasPrefix(text, "My summary\n\n> A new line") || strings.Count(text, "> ") != 1 {
		t.Fatal(text)
	}
	// A note added on the Kindle later arrives too, once, without the highlight.
	more += clip("Made Up Optics (Writer, Ann)", "Your Note on page 6 | Location 121 | Added on Wednesday", "Added later")
	for range 2 {
		if err := a.takeHighlights("11-11", []byte(more)); err != nil {
			t.Fatal(err)
		}
		a.marks.done = ""
		notesCall(t, a, "status", "", true)
	}
	if text = readMD(t, path); strings.Count(text, "\nNote: Added later\n\nLocations 120 to 121\n") != 1 || strings.Count(text, "> ") != 1 {
		t.Fatal(text)
	}
	// Another folder starts empty, and coming back does not undo a deletion.
	writeMD(t, path, "All mine")
	other := t.TempDir()
	for _, folder := range []string{other, root} {
		notesCall(t, a, "link", folder, true)
		notesCall(t, a, "status", "", true)
	}
	if _, err := os.Stat(filepath.Join(other, "Pixel/Highlights/Made Up Optics (Writer, Ann).md")); err != nil || readMD(t, path) != "All mine" {
		t.Fatal(err, readMD(t, path))
	}
	// A link in the folder does not lead to another note.
	os.Remove(path)
	writeMD(t, filepath.Join(root, "Journal.md"), "Private")
	os.Symlink("../../Journal.md", path)
	os.Remove(filepath.Join(a.dir, "highlights.json"))
	a.marks.done = ""
	notesCall(t, a, "status", "", true)
	if readMD(t, filepath.Join(root, "Journal.md")) != "Private" {
		t.Fatal("wrote through a link")
	}
	// The person's own note is the question.
	id := readClippings(clips)[0].ID
	v = connectCall(t, a, connectRequest{ID: "highlights", Action: "pick", Target: id[:8]})
	want := `[["Made Up Optics (Writer, Ann)","Why does light bend?","Light bends when it enters glass at an angle."]]`
	if s := noteState(t, a); string(s["extra"]) != want || len(v.Items) != 2 {
		t.Fatal(string(s["extra"]), v.Items)
	}
	for _, target := range []string{id, "missing"} {
		if w := call(a, "POST", "/v2/connect", a.write, encoded(connectRequest{ID: "highlights", Action: "pick", Target: target})); w.Code != 422 {
			t.Fatal(w.Code)
		}
	}
	// The copy survives a restart and goes with Disconnect.
	b := newApp(a.db)
	b.dir = a.dir
	b.connectors = newConnectors(b)
	if rows, tag, _, on := b.highlights(); !on || tag != "11-11" || len(rows) == 0 {
		t.Fatal(on, tag, len(rows))
	}
	connectCall(t, a, connectRequest{ID: "highlights", Action: "remove"})
	if _, err := os.Stat(a.highlightsFile()); !os.IsNotExist(err) {
		t.Fatal("kept after disconnecting")
	}
	if v := connectCall(t, a, connectRequest{ID: "highlights", Action: "check"}); v.Status != "off" || len(v.Items) != 0 {
		t.Fatal(v)
	}
}

func TestHighlightCards(t *testing.T) {
	long := highlight{Title: strings.Repeat("Title ", 30), Text: strings.Repeat("word 🐈 ", 200)}
	card, ok := long.card()
	if !ok || !validDesk([]byte(strings.Replace(string(newDesk(time.Now())), `"extra":[]`, `"extra":[`+string(encoded(card))+`]`, 1))) {
		t.Fatal(card)
	}
	if card, _ := (highlight{Title: "Book", Text: "One two three four five six"}).card(); card[1] != "How does this go on? “One two three …”" {
		t.Fatal(card)
	}
	for _, h := range []highlight{{Text: "Too short"}, {Text: "My own words, not the book's", noted: true}} {
		if _, ok := h.card(); ok {
			t.Fatal(h)
		}
	}
}

func TestHighlightsCross(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	file := filepath.Join(t.TempDir(), "My Clippings.txt")
	offer := func() {
		t.Helper()
		if err := p.twin.offerHighlights(context.Background(), file, new(string)); err != nil && (err != errMoved || p.mac.highlightsAccepted()) {
			t.Fatal(err)
		}
	}
	os.WriteFile(file, []byte(clips), 0600)
	offer()
	if _, err := os.Stat(p.mac.highlightsFile()); !os.IsNotExist(err) {
		t.Fatal("sent while off")
	}
	p.mac.highlightsOn(true)
	offer()
	rows, tag, _, _ := p.mac.highlights()
	if len(rows) != 3 {
		t.Fatal(len(rows), tag)
	}
	before, _ := os.Stat(p.mac.highlightsFile())
	offer()
	if after, _ := os.Stat(p.mac.highlightsFile()); !os.SameFile(before, after) {
		t.Fatal("sent again without news")
	}
	// A long file loses its oldest part, never half an entry.
	var big strings.Builder
	for i := 0; big.Len() < maxClippings+maxClippings/4; i++ {
		big.WriteString(clip("Long Book", fmt.Sprintf("Your Highlight on page %d | Location %d-%d | Added on Monday", i, i*10, i*10+1), fmt.Sprintf("Entry %d ", i)+strings.Repeat("filler ", 300)))
	}
	os.WriteFile(file, []byte(big.String()), 0600)
	offer()
	rows, _, _, _ = p.mac.highlights()
	if len(rows) < 1500 || !strings.HasPrefix(rows[0].Text, "Entry ") || rows[0].Title != "Long Book" || rows[0].from == 0 {
		t.Fatal(len(rows))
	}
	// Words still being written stay on the Kindle.
	os.WriteFile(file, []byte(clips), 0600)
	offer()
	if raw, _ := os.ReadFile(p.mac.highlightsFile()); strings.Contains(string(raw), "Unfinished") {
		t.Fatal("sent an unfinished entry")
	}
	os.Remove(file)
	offer()
	if rows, tag, _, _ = p.mac.highlights(); tag != noClippings || len(rows) != 0 {
		t.Fatal(tag, len(rows))
	}
	p.meet()
}

// The disconnect comes after the note was read and before its words are written.
func TestDisconnectLeavesNoWordsInAHiddenFile(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	old, err := markdownFolder(root).read("Book.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	w := noteWriter{markdownFolder: markdownFolder(root), still: func() bool {
		files, _ := filepath.Glob(filepath.Join(root, ".pixel-*"))
		for _, file := range files {
			raw, _ := os.ReadFile(file)
			seen = seen || len(raw) > 0
		}
		return false
	}}
	if err := w.writeNote(old, "Private words"); err != errDisconnected || seen {
		t.Fatal(err, seen)
	}
	if files, _ := os.ReadDir(root); len(files) != 0 {
		t.Fatal(files)
	}
}
