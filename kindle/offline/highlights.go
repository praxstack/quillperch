package main

import (
	"bytes"
	"context"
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
	"sync"
	"time"
	"unicode"
)

// The Kindle keeps every highlight in one text file that only grows. The Mac
// asks for it while the connector is on, and an older Kindle or Mac never hears
// of it: the paths below answer 404 there.
const clippingsFile = "/mnt/us/documents/My Clippings.txt"
const highlightsPath = "/v2/sync/highlights"
const highlightsHeader = "X-Pixel-Highlights"

// The newest part of a longer file is sent. It holds some ten thousand marks.
const maxClippings = 4 << 20
const noClippings = "none"
const clippingsEnd = "=========="
const highlightsEvery = time.Minute
const highlightsOff = 5 * time.Minute // after hearing that they are off

var errDisconnected = errors.New("Highlights were disconnected.")

// A tag is the size and the time of the file, or none without one.
var clippingsTag = regexp.MustCompile(`^(none|[0-9]{1,12}-[0-9]{1,20})$`)

type highlight struct {
	ID, Title, Text, Place string
	Note, NoteID           string // added to a highlight, often later
	from, to, order        int    // order is its place in the file
	page                   bool   // from and to are pages, not locations
	noted                  bool   // the reader's own words, not the book's
}

// highlightBox holds the Mac's copy of that file.
type highlightBox struct {
	mu     sync.Mutex
	on     bool
	ended  int // disconnects so far
	loaded bool
	tag    string
	at     int64
	rows   []highlight
	done   string // the folder and tag last written out in full
}

// The copy has a folder of its own, so that removing it also takes whatever a
// crash left of it, and nothing else.
func (a *app) highlightsFile() string { return filepath.Join(a.dir, "highlights", "clippings.txt") }

// highlightsEnded lets work that began before a disconnect notice it, also when
// the person has connected again since.
func (a *app) highlightsEnded() int {
	a.marks.mu.Lock()
	defer a.marks.mu.Unlock()
	return a.marks.ended
}

func (a *app) highlightsAccepted() bool {
	a.marks.mu.Lock()
	defer a.marks.mu.Unlock()
	return a.marks.on
}

func (a *app) highlightsOn(on bool) error {
	b := &a.marks
	if !on {
		// Stop a pass over the folder before its next book, and wait for it.
		b.mu.Lock()
		b.on = false
		b.ended++
		b.mu.Unlock()
		// A folder that does not answer must not keep the copy here.
		for range 100 {
			if a.notesMu.TryLock() {
				defer a.notesMu.Unlock()
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !on {
		if os.RemoveAll(filepath.Dir(a.highlightsFile())) != nil {
			b.on = true // The connector still says that it is on.
			return errSave
		}
		b.loaded, b.tag, b.at, b.rows, b.done = false, "", 0, nil, ""
	}
	b.on = on
	return nil
}

// load reads the saved copy once. The caller holds b.mu.
func (b *highlightBox) load(file string) {
	if b.loaded {
		return
	}
	b.loaded = true
	raw, err := readBounded(file, maxClippings+64)
	tag, text, ok := strings.Cut(string(raw), "\n")
	if err != nil || !ok || !clippingsTag.MatchString(tag) {
		return
	}
	b.tag, b.rows = tag, readClippings(text)
	if info, err := os.Stat(file); err == nil {
		b.at = info.ModTime().Unix()
	}
}

// highlights returns what the Kindle last sent. The tag is empty before that.
func (a *app) highlights() (rows []highlight, tag string, at int64, on bool) {
	b := &a.marks
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.on || !currentPolicy().Allows("highlights") {
		return nil, "", 0, false
	}
	b.load(a.highlightsFile())
	return b.rows, b.tag, b.at, true
}

func (a *app) takeHighlights(tag string, data []byte) error {
	if !clippingsTag.MatchString(tag) || len(data) > maxClippings || tag == noClippings && len(data) > 0 {
		return errEdit
	}
	b := &a.marks
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.on || !currentPolicy().Allows("highlights") {
		return errMoved
	}
	text := strings.ToValidUTF8(string(data), "?") // never longer than it was
	if os.MkdirAll(filepath.Dir(a.highlightsFile()), 0700) != nil {
		return errSave
	}
	if err := replaceFile(a.highlightsFile(), []byte(tag+"\n"+text)); err != nil {
		return err
	}
	b.loaded, b.tag, b.at, b.rows = true, tag, time.Now().Unix(), readClippings(text)
	return nil
}

func (h *hub) serveHighlights(w http.ResponseWriter, r *http.Request) {
	_, tag, _, on := h.a.highlights()
	if !on {
		w.WriteHeader(404)
		return
	}
	if r.Method == "GET" {
		io.WriteString(w, tag)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxClippings))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	switch h.a.takeHighlights(r.Header.Get(highlightsHeader), data) {
	case nil:
		w.WriteHeader(204)
	case errMoved:
		w.WriteHeader(404)
	case errEdit:
		w.WriteHeader(422)
	default:
		w.WriteHeader(503)
	}
}

// sendHighlights runs on the reader. Nobody can mark a book while the desk is
// on the screen, so a look once a minute is plenty, and none is made off it.
func (c *twin) sendHighlights(ctx context.Context, file string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var next time.Time
	refused := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Now().Before(next) || !c.shown() || c.status.apart() || !c.peer.usable() {
			continue
		}
		next = time.Now().Add(highlightsEvery)
		if c.offerHighlights(ctx, file, &refused) == errMoved {
			next = time.Now().Add(highlightsOff)
		}
	}
}

// offerHighlights uses the pinned client beside the sync round, as a picture of
// the screen does. It reads the file only if the Mac wants a newer copy, and
// never sends a file twice that the Mac refused. An answer that the Mac does
// not take highlights is errMoved.
func (c *twin) offerHighlights(ctx context.Context, file string, refused *string) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ask := func(method, tag string, body []byte) (string, int, error) {
		req, err := http.NewRequestWithContext(ctx, method, "https://"+macName+highlightsPath, bytes.NewReader(body))
		if err != nil {
			return "", 0, errPeer
		}
		if tag != "" {
			req.Header.Set(highlightsHeader, tag)
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return "", 0, errPeer
		}
		defer resp.Body.Close()
		text, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		return string(text), resp.StatusCode, err
	}
	have, code, err := ask("GET", "", nil)
	if err == nil && code == 404 {
		return errMoved
	}
	if err != nil || code != 200 {
		return err
	}
	tag, data, err := clippings(file, have, *refused)
	if err != nil || data == nil && tag != noClippings || tag == have {
		return err
	}
	_, code, err = ask("POST", tag, data)
	if err != nil || code == 204 {
		return err
	}
	if code == 413 || code == 422 {
		*refused = tag
	}
	return errRefused
}

// clippings reads the newest part of the file, unless it has a known tag.
func clippings(file string, known ...string) (string, []byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|noFollow|noWait, 0)
	if os.IsNotExist(err) {
		return noClippings, nil, nil
	}
	if err != nil {
		return "", nil, errRead
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, errRead
	}
	tag := fmt.Sprintf("%d-%d", info.Size(), max(0, info.ModTime().Unix()))
	if slices.Contains(known, tag) {
		return tag, nil, nil
	}
	start := max(0, info.Size()-maxClippings)
	data, err := io.ReadAll(io.NewSectionReader(f, start, maxClippings))
	if err != nil {
		return "", nil, errRead
	}
	if start > 0 {
		// Begin after a whole entry, never inside one.
		data = data[entryEnd(data, false):]
	}
	// The last one may still be on its way into the file.
	return tag, data[:entryEnd(data, true)], nil
}

// entryEnd is where the first or the last whole entry stops, or 0 without one.
func entryEnd(data []byte, last bool) int {
	end := 0
	for _, line := range []string{"\n" + clippingsEnd + "\r\n", "\n" + clippingsEnd + "\n"} {
		if last {
			if at := bytes.LastIndex(data, []byte(line)); at >= 0 {
				end = max(end, at+len(line))
			}
		} else if at := bytes.Index(data, []byte(line)); at >= 0 && (end == 0 || at < end) {
			end = at + len(line)
		}
	}
	return end
}

// The second line of an entry is in the Kindle's language. Only the kind of
// mark and its place are taken from it.
var noteWords = regexp.MustCompile(`(?i)\b(note|notiz|nota|notitie|anteckning|anotação|anotación|annotation|annotazione)\b|メモ|笔记|筆記|заметка`)
var markWords = regexp.MustCompile(`(?i)highlight|markierung|surlignement|subrayado|resaltado|destaque|evidenziazione|markering|ハイライト|标注|標註|выделенный`)
var pageWords = regexp.MustCompile(`(?i)page|seite|página|pagina|ページ|页|頁`)
var placeWords = regexp.MustCompile(`(?i)loc|position|posi|位置|место`)
var placeRange = regexp.MustCompile(`([0-9]{1,9})(?:\s*[-–]\s*([0-9]{1,9}))?`)

func readClippings(text string) []highlight {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff", "")
	var rows, notes []highlight
	seen := map[string]bool{}
	books := map[string][]int{}
	entries := strings.Split(text, "\n"+clippingsEnd+"\n")
	for order, entry := range entries[:len(entries)-1] { // The last one has no end yet.
		lines := strings.SplitN(strings.TrimLeft(entry, "\n"), "\n", 3)
		if len(lines) != 3 || !strings.HasPrefix(lines[1], "- ") {
			continue
		}
		h := highlight{Title: strings.TrimSpace(lines[0]), Text: strings.TrimSpace(visibleText(lines[2])), order: order}
		// A bookmark has no words. In place of the words past a book's
		// copying limit the Kindle writes one sentence in angle brackets.
		if h.Title == "" || h.Text == "" || limitText(h.Text) {
			continue
		}
		h.place(lines[1])
		h.ID = fingerprint(encoded([]any{h.Title, h.page, h.from, h.to, h.Text}))[:32]
		if seen[h.ID] {
			continue
		}
		seen[h.ID] = true
		if h.noted {
			notes = append(notes, h)
			continue
		}
		// Moving the end of a highlight leaves the earlier one in the file.
		replaced := false
		for _, i := range books[h.Title] {
			if old := rows[i]; h.to > 0 && old.page == h.page && old.from <= h.to && h.from <= old.to &&
				(strings.Contains(h.Text, old.Text) || strings.Contains(old.Text, h.Text)) {
				rows[i], replaced = h, true
				break
			}
		}
		if !replaced {
			books[h.Title] = append(books[h.Title], len(rows))
			rows = append(rows, h)
		}
	}
	// A note is saved at the end of the words it belongs to.
	for _, n := range notes {
		at := slices.IndexFunc(books[n.Title], func(i int) bool {
			return n.to > 0 && rows[i].page == n.page && rows[i].from <= n.to && n.to <= rows[i].to && rows[i].Note == ""
		})
		if at < 0 {
			rows = append(rows, n)
			continue
		}
		row := &rows[books[n.Title][at]]
		row.Note, row.NoteID = n.Text, n.ID
	}
	slices.SortStableFunc(rows, func(a, b highlight) int { return a.order - b.order })
	return rows
}

// limitText tells that sentence from a marked <stdio.h>.
func limitText(text string) bool {
	return strings.HasPrefix(text, "<") && strings.Index(text, ">") == len(text)-1 &&
		!strings.Contains(text, "=") && strings.ContainsFunc(text, func(r rune) bool { return r == ' ' || r > unicode.MaxASCII })
}

func visibleText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || !unicode.IsControl(r) {
			return r
		}
		return ' '
	}, text)
}

func (h *highlight) place(line string) {
	h.noted = noteWords.MatchString(line) && !markWords.MatchString(line)
	parts := strings.Split(strings.TrimPrefix(line, "- "), "|")
	if len(parts) > 1 {
		parts = parts[:len(parts)-1] // The date.
	}
	part := parts[len(parts)-1]
	found := placeRange.FindAllStringSubmatch(part, -1)
	if found == nil {
		return
	}
	last := found[len(found)-1]
	h.from, _ = strconv.Atoi(last[1])
	h.to = h.from
	if last[2] != "" {
		h.to, _ = strconv.Atoi(last[2])
	}
	// Old Kindles shorten the end of a range: 1024-31, or 1098-02.
	if h.to < h.from && len(last[2]) < len(last[1]) {
		step := 1
		for range last[2] {
			step *= 10
		}
		if h.to += h.from / step * step; h.to < h.from {
			h.to += step
		}
	}
	h.to = max(h.from, h.to)
	name := "Location"
	if pageWords.MatchString(part) && !placeWords.MatchString(part) {
		name, h.page = "Page", true
	}
	h.Place = fmt.Sprintf("%s %d", name, h.from)
	if h.to != h.from {
		h.Place = fmt.Sprintf("%ss %d to %d", name, h.from, h.to)
	}
}

// bookFile turns a title into a name that every file system and Obsidian take.
func bookFile(title string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`\/:*?"<>|#^[]`, r) {
			return ' '
		}
		return r
	}, title)
	name = strings.Trim(strings.Join(strings.Fields(name), " "), ". ")
	cut := name
	if len(cut) > 1000 {
		cut = strings.ToValidUTF8(cut[:1000], "")
	}
	for len(cut) > 160 {
		cut = strings.TrimRight(shorten(cut, deskUTF16Len(cut)-1), "… .")
	}
	if cut == "" || cut != name || otherCopy.MatchString(cut+".md") {
		cut = strings.TrimSpace(cut + " " + fingerprint([]byte(title))[:8])
	}
	return "Pixel/Highlights/" + cut + ".md"
}

// bookFiles names one note for each book. Two titles that end up with the same
// name, or differ only in case, stay apart, also when the first of them has
// left the part of the file that is sent. The owners are digests of names and
// titles, so that what a person reads is not kept after a disconnect.
func bookFiles(rows []highlight, owners map[string]string) map[string]string {
	digest := func(s string) string { return fingerprint([]byte(s))[:32] }
	files := map[string]string{}
	for _, h := range rows {
		if files[h.Title] != "" {
			continue
		}
		owner, name := digest(h.Title), bookFile(h.Title)
		for n := 1; ; n++ {
			key := digest(strings.ToLower(name))
			if owners[key] == "" || owners[key] == owner {
				owners[key], files[h.Title] = owner, name
				break
			}
			end := " " + owner[:8]
			if n > 1 {
				end += " " + strconv.Itoa(n)
			}
			name = strings.TrimSuffix(bookFile(h.Title), ".md") + end + ".md"
		}
	}
	return files
}

func (h highlight) markdown() string {
	var b strings.Builder
	if h.noted {
		b.WriteString("\nNote: " + strings.ReplaceAll(h.Text, "\n", " ") + "\n")
	} else {
		b.WriteString("\n> " + strings.ReplaceAll(h.Text, "\n", "\n> ") + "\n")
		if h.Note != "" {
			b.WriteString("\nNote: " + strings.ReplaceAll(h.Note, "\n", " ") + "\n")
		}
	}
	if h.Place != "" {
		b.WriteString("\n" + h.Place + "\n")
	}
	b.WriteString(highlightMarker(h.ID) + "\n")
	if h.NoteID != "" {
		b.WriteString(highlightMarker(h.NoteID) + "\n")
	}
	return b.String()
}

func highlightMarker(id string) string { return "<!-- pixel:highlight:" + id + " -->" }

// unsent is the part of a highlight that is not among the given ones yet. A
// person can add a note to a highlight long after the highlight was sent.
func (h highlight) unsent(sent func(id string) bool) (highlight, bool) {
	noteSent := h.NoteID == "" || sent(h.NoteID)
	if sent(h.ID) {
		return highlight{ID: h.NoteID, Title: h.Title, Text: h.Note, Place: h.Place, noted: true}, !noteSent
	}
	if noteSent {
		h.Note, h.NoteID = "", ""
	}
	return h, true
}

// sentHighlights remembers by folder what was written there, even after a
// person deletes it from the note, and which note belongs to which book.
type sentHighlights map[string]*sentFolder

type sentFolder struct {
	Sent   map[string]bool
	Owners map[string]string // which title has which name, both as digests
}

// deliverHighlights adds new highlights to one note for each book. It only ever
// adds, so everything a person writes there stays.
func (a *app) deliverHighlights(w ownNotes) error {
	since := a.highlightsEnded()
	rows, tag, _, on := a.highlights()
	folder := string(w.folder)
	a.marks.mu.Lock()
	settled := a.marks.done == folder+"\n"+tag
	a.marks.mu.Unlock()
	if !on || tag == "" || settled {
		return nil
	}
	ledger := filepath.Join(a.dir, "highlights.json")
	var folders sentHighlights
	raw, err := readBounded(ledger, noteSize)
	if !os.IsNotExist(err) && (err != nil || !deskDecode(raw, &folders)) {
		return errSave
	}
	if folders == nil {
		folders = sentHighlights{}
	}
	if folders[folder] == nil {
		folders[folder] = &sentFolder{}
	}
	sent := folders[folder].Sent
	if sent == nil {
		sent = map[string]bool{}
		folders[folder].Sent = sent
	}
	var names []string
	if folders[folder].Owners == nil {
		folders[folder].Owners = map[string]string{}
	}
	books, files := map[string][]highlight{}, bookFiles(rows, folders[folder].Owners)
	for _, h := range rows {
		h, some := h.unsent(func(id string) bool { return sent[id] })
		if !some {
			continue
		}
		name := files[h.Title]
		if books[name] == nil {
			names = append(names, name)
		}
		books[name] = append(books[name], h)
	}
	var problem error
	// Reading and checking a note can take long on a slow drive.
	w.still = func() bool { return a.highlightsEnded() == since }
	for _, name := range names {
		err := w.write(name, func(text string) (string, error) {
			var add strings.Builder
			if text == "" {
				add.WriteString("# " + strings.Join(strings.Fields(books[name][0].Title), " ") + "\n")
			} else if !strings.HasSuffix(text, "\n") {
				add.WriteByte('\n')
			}
			fresh := false
			for _, h := range books[name] {
				h, some := h.unsent(func(id string) bool { return strings.Contains(text, highlightMarker(id)) })
				if some {
					add.WriteString(h.markdown())
					fresh = true
				}
			}
			if !fresh {
				return text, nil
			}
			return text + add.String(), nil
		})
		if err == errDisconnected {
			return nil
		}
		if err != nil {
			problem = err // One open or missing note must not hold up the rest.
			continue
		}
		for _, h := range books[name] {
			sent[h.ID] = true
			if h.NoteID != "" {
				sent[h.NoteID] = true
			}
		}
		if err := replaceFile(ledger, encoded(folders)); err != nil {
			return err
		}
	}
	if problem == nil {
		a.marks.mu.Lock()
		if a.marks.tag == tag {
			a.marks.done = folder + "\n" + tag
		}
		a.marks.mu.Unlock()
	}
	return problem
}

// card is what one highlight becomes on the revision page. The person's own
// note is the best question. Without one, the first words ask for the rest.
func (h highlight) card() ([]string, bool) {
	if h.noted {
		return nil, false
	}
	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	text, question := line(h.Text), line(h.Note)
	if question == "" {
		words := strings.Fields(text)
		if len(words) < 4 {
			return nil, false
		}
		question = "How does this go on? “" + shorten(strings.Join(words[:min(8, len(words)/2)], " "), 140) + " …”"
	}
	return []string{shorten(line(h.Title), 60), shorten(question, 180), shorten(text, 500)}, true
}

const offeredCards = 30

// highlightCards lists the newest highlights that are no card yet. A removed
// card keeps its place in the desk, so it is not offered again.
func (c *connector) highlightCards(rows []highlight) ([]connectChoice, error) {
	r, err := c.app.current()
	if err != nil {
		return nil, errConnect
	}
	var s fields
	deskDecode(r.State, &s)
	have := map[string]bool{}
	for _, row := range rowsOf(s["extra"]) {
		have[string(canonicalState(row))] = true
	}
	var items []connectChoice
	for i := len(rows) - 1; i >= 0 && len(items) < offeredCards; i-- {
		if card, ok := rows[i].card(); ok && !have[string(canonicalState(encoded(card)))] {
			items = append(items, connectChoice{ID: rows[i].ID, Name: shorten(strings.Join(strings.Fields(rows[i].Text), " "), 120), Account: card[0]})
		}
	}
	return items, nil
}

func (c *connector) readHighlights() error {
	rows, tag, at, _ := c.app.highlights()
	c.cfg.Last, c.view.Items = at, nil
	switch {
	case tag == "":
		c.view.Notice = "Open the desk on your Kindle and leave it open for up to five minutes."
	case len(rows) == 0:
		c.view.Notice = "Your Kindle has no highlights yet."
	default:
		c.view.Notice = strconv.Itoa(len(rows)) + " highlights from your Kindle."
		if len(rows) == 1 {
			c.view.Notice = "1 highlight from your Kindle."
		}
		if notes := c.byID("notes"); notes != nil && !notes.snapshot.Load().Enabled {
			c.view.Notice += " Connect Obsidian or Markdown to save them there."
		}
		items, err := c.highlightCards(rows)
		if err != nil {
			return err
		}
		c.view.Items = items
	}
	return nil
}

func (c *connector) pickHighlight(id string) error {
	if !c.cfg.Enabled {
		return errChoice
	}
	rows, _, _, _ := c.app.highlights()
	named := func(h highlight) bool { return len(id) >= 4 && strings.HasPrefix(h.ID, id) }
	at := slices.IndexFunc(rows, named)
	if at < 0 || slices.IndexFunc(rows[at+1:], named) >= 0 {
		return errChoice
	}
	card, ok := rows[at].card()
	if !ok {
		return errChoice
	}
	for attempt := 0; attempt < 4; attempt++ {
		r, err := c.app.current()
		if err != nil {
			return errConnect
		}
		var s fields
		deskDecode(r.State, &s)
		cards := rowsOf(s["extra"])
		if slices.ContainsFunc(cards, func(row json.RawMessage) bool { return same(row, encoded(card)) }) {
			return errors.New("This card is already on your desk.")
		}
		_, err = c.app.applyTo(r.Revision, []fields{{"kind": encoded("AddCard"), "index": encoded(len(cards)), "value": encoded(card)}})
		if err == errMoved {
			continue
		}
		if err != nil {
			return errConnect
		}
		return nil
	}
	return errConnect
}
