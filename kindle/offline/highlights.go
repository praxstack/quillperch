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
	"syscall"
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

// A tag is the size and the time of the file, or none without one.
var clippingsTag = regexp.MustCompile(`^(none|[0-9]{1,12}-[0-9]{1,20})$`)

type highlight struct {
	ID, Title, Text, Place string
	Note, NoteID           string // added to a highlight, often later
	from, to               int
	noted                  bool // the reader's own words, not the book's
}

// highlightBox holds the Mac's copy of that file.
type highlightBox struct {
	mu     sync.Mutex
	on     bool
	loaded bool
	tag    string
	at     int64
	rows   []highlight
	done   string // the folder and tag last written out in full
}

func (a *app) highlightsFile() string { return filepath.Join(a.dir, "highlights.txt") }

func (a *app) highlightsOn(on bool) error {
	b := &a.marks
	b.mu.Lock()
	defer b.mu.Unlock()
	if !on {
		if err := os.Remove(a.highlightsFile()); err != nil && !os.IsNotExist(err) {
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
	if !b.on {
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
	if !b.on {
		return errMoved
	}
	text := strings.ToValidUTF8(string(data), "�")
	if len(text) > maxClippings {
		return errEdit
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
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if c.shown() && !c.status.apart() && c.peer.usable() && time.Since(last) >= highlightsEvery {
			last = time.Now()
			_ = c.offerHighlights(ctx, file)
		}
	}
}

// offerHighlights uses the pinned client beside the sync round, as a picture of
// the screen does. It reads the file only if the Mac wants a newer copy.
func (c *twin) offerHighlights(ctx context.Context, file string) error {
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
	if err != nil || code != 200 {
		return err
	}
	tag, data, err := clippings(file, have)
	if err != nil || tag == have {
		return err
	}
	if _, code, err = ask("POST", tag, data); err == nil && code != 204 {
		return errRefused
	}
	return err
}

// clippings reads the newest part of the file, unless the Mac has it already.
func clippings(file, have string) (string, []byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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
	if tag == have {
		return tag, nil, nil
	}
	start := max(0, info.Size()-maxClippings)
	data, err := io.ReadAll(io.NewSectionReader(f, start, maxClippings))
	if err != nil {
		return "", nil, errRead
	}
	if start > 0 {
		// Begin after a whole entry, never inside one.
		_, rest, found := bytes.Cut(data, []byte("\n"+clippingsEnd))
		if _, rest, found = bytes.Cut(rest, []byte("\n")); !found {
			return "", nil, errRead
		}
		data = rest
	}
	return tag, data, nil
}

// The second line of an entry is in the Kindle's language. Only the kind of
// mark and its place are taken from it.
var noteWords = regexp.MustCompile(`(?i)\b(note|notiz|nota|notitie|anteckning)\b|メモ|笔记|筆記|заметка`)
var markWords = regexp.MustCompile(`(?i)highlight|markierung|surlignement|subrayado|resaltado|destaque|evidenziazione|markering|ハイライト|标注|標註|выделенный`)
var pageWords = regexp.MustCompile(`(?i)page|seite|página|pagina|ページ|页|頁`)
var placeWords = regexp.MustCompile(`(?i)loc|position|posi|位置|место`)
var placeRange = regexp.MustCompile(`([0-9]{1,9})(?:\s*[-–]\s*([0-9]{1,9}))?`)

func readClippings(text string) []highlight {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff", "")
	var rows, notes []highlight
	seen := map[string]bool{}
	books := map[string][]int{}
	entries := strings.Split(text, "\n"+clippingsEnd)
	for _, entry := range entries[:len(entries)-1] { // The last one has no end yet.
		lines := strings.SplitN(strings.TrimLeft(entry, "\n"), "\n", 3)
		if len(lines) != 3 || !strings.HasPrefix(lines[1], "- ") {
			continue
		}
		h := highlight{Title: strings.TrimSpace(lines[0]), Text: strings.TrimSpace(visibleText(lines[2]))}
		// A bookmark has no words. In place of the words past a book's
		// copying limit the Kindle writes one sentence in angle brackets.
		if h.Title == "" || h.Text == "" || strings.HasPrefix(h.Text, "<") && strings.HasSuffix(h.Text, ">") {
			continue
		}
		h.place(lines[1])
		h.ID = fingerprint(encoded([]any{h.Title, h.from, h.to, h.Text}))[:32]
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
			if old := rows[i]; h.to > 0 && old.from <= h.to && h.from <= old.to &&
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
			return n.to > 0 && rows[i].from <= n.to && n.to <= rows[i].to && rows[i].Note == ""
		})
		if at < 0 {
			rows = append(rows, n)
			continue
		}
		row := &rows[books[n.Title][at]]
		row.Note, row.NoteID = n.Text, n.ID
	}
	return rows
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
	// Old Kindles shorten the end of a range: 1024-31.
	if h.to < h.from && len(last[2]) < len(last[1]) {
		h.to, _ = strconv.Atoi(last[1][:len(last[1])-len(last[2])] + last[2])
	}
	h.to = max(h.from, h.to)
	name := "Location"
	if pageWords.MatchString(part) && !placeWords.MatchString(part) {
		name = "Page"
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
	for len(cut) > 160 {
		cut = strings.TrimRight(shorten(cut, deskUTF16Len(cut)-1), "… .")
	}
	if cut == "" || cut != name || otherCopy.MatchString(cut+".md") {
		cut = strings.TrimSpace(cut + " " + fingerprint([]byte(title))[:8])
	}
	return "Pixel/Highlights/" + cut + ".md"
}

// bookFiles names one note for each book. Two titles that end up with the same
// name, or differ only in case, stay apart.
func bookFiles(rows []highlight) map[string]string {
	files, taken := map[string]string{}, map[string]bool{}
	for _, h := range rows {
		if files[h.Title] != "" {
			continue
		}
		name := bookFile(h.Title)
		if taken[strings.ToLower(name)] {
			name = strings.TrimSuffix(name, ".md") + " " + fingerprint([]byte(h.Title))[:8] + ".md"
		}
		files[h.Title], taken[strings.ToLower(name)] = name, true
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

// sentHighlights remembers what was written to a folder, even after a person
// deletes it from the note there.
type sentHighlights struct {
	Folder string
	Sent   map[string]bool
}

// deliverHighlights adds new highlights to one note for each book. It only ever
// adds, so everything a person writes there stays.
func (a *app) deliverHighlights(w ownNotes) error {
	rows, tag, _, on := a.highlights()
	folder := string(w.folder)
	a.marks.mu.Lock()
	settled := a.marks.done == folder+"\n"+tag
	a.marks.mu.Unlock()
	if !on || tag == "" || settled {
		return nil
	}
	ledger := filepath.Join(a.dir, "highlights.json")
	var sent sentHighlights
	raw, err := readBounded(ledger, noteSize)
	if !os.IsNotExist(err) && (err != nil || !deskDecode(raw, &sent)) {
		return errSave
	}
	if sent.Folder != folder || sent.Sent == nil {
		sent = sentHighlights{folder, map[string]bool{}}
	}
	var names []string
	books, files := map[string][]highlight{}, bookFiles(rows)
	for _, h := range rows {
		h, some := h.unsent(func(id string) bool { return sent.Sent[id] })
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
		if err != nil {
			problem = err // One open or missing note must not hold up the rest.
			continue
		}
		for _, h := range books[name] {
			sent.Sent[h.ID] = true
			if h.NoteID != "" {
				sent.Sent[h.NoteID] = true
			}
		}
		if err := replaceFile(ledger, encoded(sent)); err != nil {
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
		c.view.Notice = "Open the desk on your Kindle and leave it open for a minute."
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
	at := slices.IndexFunc(rows, func(h highlight) bool { return h.ID == id })
	if at < 0 {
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
