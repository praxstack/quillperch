package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	cardFileLimit = 8 << 20
	cardRowLimit  = 100000
)

func cardInputError(line int, reason string) error {
	return usage(fmt.Sprintf("Line %d. %s", line, reason))
}

func readCardFile(path string, in io.Reader) ([]byte, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".apkg", ".colpkg":
		return nil, usage("In Anki, choose File > Export > Notes in Plain Text and import the exported text file.")
	}
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, usage("Could not open the card file.")
		}
		defer f.Close()
		in = f
	}
	data, err := io.ReadAll(io.LimitReader(in, cardFileLimit+1))
	if err != nil {
		return nil, cardInputError(1+bytes.Count(data, []byte("\n")), "Could not read the cards.")
	}
	if len(data) > cardFileLimit {
		return nil, cardInputError(1+bytes.Count(data[:cardFileLimit], []byte("\n")), "The card file or input from stdin must be at most 8 MiB.")
	}
	if !utf8.Valid(data) {
		for line := 1; len(data) > 0; line++ {
			part, rest, _ := bytes.Cut(data, []byte("\n"))
			if !utf8.Valid(part) {
				return nil, cardInputError(line, "Save the cards as UTF-8 text.")
			}
			data = rest
		}
	}
	return data, nil
}

type importRow struct {
	Line    int    `json:"line"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Warning string `json:"warning,omitempty"`
	words   [3]string
	repeat  int // first line with these words, if repeated in this file
}

type cardFormat struct {
	anki, html bool
	sep        rune
	namesLine  string
	width      int
	columns    map[string]int // Anki numbers columns from one.
	headers    map[string]int // physical lines of the header declarations
}

var cardSeparators = map[string]rune{"comma": ',', "semicolon": ';', "tab": '\t', "space": ' ', "pipe": '|', "colon": ':'}

var headerName = regexp.MustCompile(`^[a-z]+( [a-z]+)*$`)

func (f *cardFormat) header(line int, raw string) (bool, error) {
	key, value, colon := strings.Cut(raw, ":")
	key = strings.ToLower(strings.TrimSpace(key))
	if f.headers[key] != 0 {
		return false, cardInputError(line, "Repeated Anki header.")
	}
	v := strings.ToLower(strings.TrimSpace(value))
	switch key {
	case "columns":
		if v == "" {
			return false, cardInputError(line, "Missing Anki column names.")
		}
		f.namesLine = value
	case "separator":
		f.sep = cardSeparators[v]
		for _, sep := range cardSeparators {
			if value == string(sep) || v == string(sep) {
				f.sep = sep
			}
		}
		if f.sep == 0 {
			return false, cardInputError(line, "Unknown Anki separator.")
		}
	case "html":
		if v != "true" && v != "false" {
			return false, cardInputError(line, "Use true or false for the Anki html header.")
		}
		f.html = v == "true"
	case "deck column", "notetype column", "tags column", "guid column":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return false, cardInputError(line, "Anki column numbers start at 1.")
		}
		for _, col := range f.columns {
			if col == n {
				return false, cardInputError(line, "Two Anki fields use the same column.")
			}
		}
		f.columns[strings.TrimSuffix(key, " column")] = n
	default:
		if colon && headerName.MatchString(key) {
			return false, cardInputError(line, "Unknown Anki header.")
		}
		// A GUID or question may itself start with a number sign.
		if strings.ContainsAny(raw, ",\t") || f.sep != 0 && strings.ContainsRune(raw, f.sep) {
			return false, nil
		}
		return true, nil // comment
	}
	f.headers[key] = line
	f.anki = true
	return true, nil
}

var cardColumns = map[string]string{
	"front": "question", "question": "question", "back": "answer", "answer": "answer",
	"subject": "deck", "deck": "deck", "notetype": "notetype", "note type": "notetype", "tags": "tags", "guid": "guid",
}

func (f *cardFormat) names(fields []string, line int) (bool, error) {
	cols := map[string]int{}
	known := 0
	for i, name := range fields {
		key := cardColumns[strings.ToLower(strings.TrimSpace(name))]
		if key != "" {
			cols[key] = i + 1
			known++
		}
	}
	if !f.anki && known < 2 {
		return false, nil
	}
	if known != len(cols) {
		return false, cardInputError(line, "Repeated column name.")
	}
	if !f.anki && (cols["question"] == 0 || cols["answer"] == 0 || known != len(fields)) {
		return false, cardInputError(line, "Use question and answer columns with an optional subject.")
	}
	for key, n := range cols {
		for other, pos := range f.columns {
			if (key == other) != (n == pos) {
				return false, cardInputError(line, "Column names and positions disagree.")
			}
		}
		f.columns[key] = n
	}
	return true, nil
}

// Fix the layout once. A short row must never move an answer into the
// question column or change a two column file into a three column file.
func (f *cardFormat) layout(width, line int) error {
	f.width = width
	cols := f.columns
	if !f.anki && len(cols) == 0 {
		if width != 2 && width != 3 {
			return cardInputError(line, "Expected two or three columns.")
		}
		if width == 3 {
			cols["deck"] = 1
		}
	}
	used := map[int]bool{}
	lastHeader := f.headers["columns"]
	for key, n := range cols {
		declared := f.headers[key+" column"]
		if n > width {
			return cardInputError(declared, "The Anki column number is outside the row.")
		}
		lastHeader = max(lastHeader, declared)
		used[n] = true
	}
	// Anki's first two ordinary fields are the front and back.
	n := 1
	for _, key := range []string{"question", "answer"} {
		if cols[key] != 0 {
			continue
		}
		for used[n] {
			n++
		}
		if n > width {
			if lastHeader != 0 {
				line = lastHeader
			}
			return cardInputError(line, "The row needs two columns for the question and answer besides any Anki metadata.")
		}
		cols[key] = n
		n++
	}
	return nil
}

var (
	clozeText = regexp.MustCompile(`(?i)\{\{c[0-9]+::`)
	cardSound = regexp.MustCompile(`(?i)\[sound:[^\]]*\]`)
	cardMedia = regexp.MustCompile(`(?i)</?(?:img|audio|video|source)\b[^>]*>`)
	cardBreak = regexp.MustCompile(`(?i)</?(?:br|div|p|li|hr)\b[^>]*>`)
	cardTag   = regexp.MustCompile(`(?s)<!--.*?-->|</?[a-zA-Z][^>]*>`)
)

func (f *cardFormat) card(fields []string, subject string, row *importRow) error {
	cols := f.columns
	if n := cols["notetype"]; n != 0 && strings.Contains(strings.ToLower(fields[n-1]), "cloze") {
		return usage("Cloze note.")
	}
	if subject == "" {
		subject = "My revision"
		if n := cols["deck"]; n != 0 {
			subject = fields[n-1]
		}
	}
	words := [3]string{subject, fields[cols["question"]-1], fields[cols["answer"]-1]}
	for i := 1; i <= 2; i++ {
		plain := words[i]
		if f.anki {
			plain = cardSound.ReplaceAllString(plain, "")
		}
		if f.html {
			plain = cardMedia.ReplaceAllString(plain, "")
		}
		media := plain != words[i]
		if f.html {
			plain = cardBreak.ReplaceAllString(plain, "\n")
			plain = html.UnescapeString(cardTag.ReplaceAllString(plain, ""))
			plain = strings.ReplaceAll(plain, "\n\n", "\n")
		}
		if clozeText.MatchString(plain) {
			return usage("Cloze note.")
		}
		if media && strings.TrimSpace(plain) == "" {
			return usage("A side contains only media.")
		}
		if media {
			row.Warning = "Media omitted. Only the words are used."
		}
		words[i] = plain
	}
	var err error
	row.words, err = checkCard(words)
	return err
}

// A quoted CSV field can contain a tab.
func hasTabColumn(data []byte) bool {
	quoted := false
	for _, b := range bytes.TrimLeft(data, "\r\n") {
		switch b {
		case '"':
			quoted = !quoted
		case '\t', '\n':
			if !quoted {
				return b == '\t'
			}
		}
	}
	return false
}

func parseCards(data []byte, path, subject string) ([]importRow, error) {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	f := cardFormat{columns: map[string]int{}, headers: map[string]int{}}
	base := 0
	for len(data) > 0 && data[0] == '#' {
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		header, err := f.header(base+1, strings.TrimSuffix(string(line[1:]), "\r"))
		if err != nil {
			return nil, err
		}
		if !header {
			break
		}
		base++
		data = rest
	}
	if f.sep == 0 {
		f.sep = ','
		if strings.EqualFold(filepath.Ext(path), ".tsv") || hasTabColumn(data) {
			f.sep = '\t'
		}
	}
	if f.namesLine != "" {
		line := f.headers["columns"]
		header := csv.NewReader(strings.NewReader(f.namesLine))
		header.Comma = f.sep
		fields, err := header.Read()
		if err != nil {
			return nil, cardInputError(line, "Could not read the Anki column names.")
		}
		if _, err = f.names(fields, line); err != nil {
			return nil, err
		}
		if err = f.layout(len(fields), line); err != nil {
			return nil, err
		}
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.Comma, reader.FieldsPerRecord = f.sep, -1
	rows := []importRow{}
	firstLine := map[[3]string]int{}
	next := 1
	for {
		before := reader.InputOffset()
		fields, err := reader.Read()
		if bad, ok := err.(*csv.ParseError); ok {
			return nil, cardInputError(base+bad.StartLine, "Check the quotes in this row.")
		}
		// csv.Reader skips blank lines. Count them, but keep quoted
		// newlines inside the same record.
		lines := bytes.Count(data[before:reader.InputOffset()], []byte("\n"))
		start := next + lines
		if err == nil {
			start, _ = reader.FieldPos(0)
		}
		if start-next > cardRowLimit-len(rows) || err == nil && start-next == cardRowLimit-len(rows) {
			return nil, cardInputError(base+next+cardRowLimit-len(rows), "Import at most 100,000 rows at a time.")
		}
		for i := next; i < start; i++ {
			rows = append(rows, importRow{Line: base + i, Status: "skipped", Reason: "Empty row."})
		}
		next += lines
		if err == io.EOF {
			break
		}
		line := base + start
		if err != nil {
			return nil, cardInputError(line, "Could not read this row.")
		}
		if len(fields) == 1 && strings.TrimSpace(fields[0]) == "" {
			rows = append(rows, importRow{Line: line, Status: "skipped", Reason: "Empty row."})
			continue
		}
		if f.width == 0 {
			header := false
			if !f.anki {
				header, err = f.names(fields, line)
				if err != nil {
					return nil, err
				}
			}
			if err = f.layout(len(fields), line); err != nil {
				return nil, err
			}
			if header {
				continue
			}
		}
		if len(fields) != f.width {
			return nil, cardInputError(line, fmt.Sprintf("Expected %d columns and found %d.", f.width, len(fields)))
		}
		row := importRow{Line: line}
		if err = f.card(fields, subject, &row); err != nil {
			row.Status, row.Reason, row.Warning = "skipped", err.Error(), ""
		} else if first := firstLine[row.words]; first != 0 {
			row.repeat = first
		} else {
			firstLine[row.words] = row.Line
		}
		rows = append(rows, row)
	}
	return rows, nil
}
