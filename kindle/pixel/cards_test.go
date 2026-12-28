package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCardHelpAndInput(t *testing.T) {
	f := &fixture{t: t, dir: t.TempDir()}
	f.socket = filepath.Join(f.dir, "absent")
	_, help := f.quiet("help", "card")
	for _, name := range []string{"list", "add", "remove", "import"} {
		if !strings.Contains(help, "pixel card "+name) {
			t.Error(help)
		}
	}
	for _, args := range [][]string{
		{"remove"}, {"remove", "id", "--subject", "S"}, {"remove", "--subject", ""},
		{"import"}, {"import", "-", "extra"}, {"import", "-", "--subject", " "},
	} {
		f.fails(exitUsage, append([]string{"card"}, args...)...)
	}
	for _, ext := range []string{".APKG", ".colpkg"} {
		code, message := f.quiet("card", "import", filepath.Join(f.dir, "deck"+ext))
		if code != exitUsage || strings.Count(message, "\n") != 1 || !strings.Contains(message, "Notes in Plain Text") {
			t.Fatal(code, message)
		}
	}
	large := strings.Repeat("x", 8<<20+1)
	path := filepath.Join(f.dir, "big.csv")
	if err := os.WriteFile(path, []byte(large), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, "-"} {
		if code, r := f.try(large, "card", "import", name); code != exitUsage || !strings.Contains(fmt.Sprint(r), "MiB") || !strings.Contains(fmt.Sprint(r), "Line 1") {
			t.Error(code, r)
		}
	}
}

func TestCardRemoveCopies(t *testing.T) {
	cards := [][]string{{"Maths", "Q", "A"}, {"Other", "Q", "A"}, {"Maths", "Q", "A"}}
	f := open(t, map[string]any{"extra": cards})
	list := func() []any { return f.ok("card", "list")["cards"].([]any) }
	rows := list()
	id := rows[0].(map[string]any)["id"].(string)
	copyID := rows[2].(map[string]any)["id"].(string)
	if _, msg := f.quiet("card", "list"); id == copyID || !strings.Contains(msg, id) || !strings.Contains(msg, copyID) {
		t.Fatal(msg)
	}
	f.fails(exitRefused, "card", "remove", id[:3])
	f.fails(exitRefused, "card", "remove", "--subject", "Math")
	f.ok("card", "remove", id[:12])
	f.check(map[string]any{"extra": cards, "reviews": map[string]any{"7": map[string]any{"days": 90, "due": 253402300799999}}})
	if left := list(); len(left) != 2 || left[1].(map[string]any)["id"] != copyID {
		t.Fatal(left)
	}
	f.fails(exitRefused, "card", "remove", id)
	// A live copy takes precedence over an earlier removed copy.
	if code, r := f.try("Maths,Q,A", "card", "import", "-"); code != 0 || r["already"] != 1.0 || len(list()) != 2 {
		t.Fatal(code, r)
	}
	f.ok("card", "remove", "--subject", "Maths")
	if left := list(); len(left) != 1 || left[0].(map[string]any)["subject"] != "Other" {
		t.Fatal(left)
	}
}

func TestCardImportAndRemoveBatches(t *testing.T) {
	f := open(t, nil)
	var csv strings.Builder
	for i := range 130 {
		fmt.Fprintf(&csv, "S,Q%d,A\n", i)
	}
	csv.WriteString("S,Q0,A\n")
	run := func(added, already, restored int, args ...string) reply {
		t.Helper()
		code, r := f.try(csv.String(), append([]string{"card", "import", "-"}, args...)...)
		if code != 0 || r["added"] != float64(added) || r["already"] != float64(already) || r["restored"] != float64(restored) || r["skipped"] != 0.0 {
			t.Fatal(code, r)
		}
		return r
	}
	if r := run(130, 1, 0, "--dry-run"); r["dryRun"] != true || f.ok("status")["revision"] != 1.0 {
		t.Fatal(r)
	}
	// Start again with the first save already on the desk.
	first := strings.Join(strings.Split(csv.String(), "\n")[:64], "\n")
	if code, r := f.try(first, "card", "import", "-"); code != 0 || r["added"] != 64.0 {
		t.Fatal(code, r)
	}
	rev := run(66, 65, 0)["revision"]
	if rev != 4.0 || run(0, 131, 0)["revision"] != rev {
		t.Fatal("expected three saves and no repeat save")
	}
	if r := f.ok("card", "remove", "--subject", "S"); r["removed"] != 130.0 || len(f.ok("card", "list")["cards"].([]any)) != 0 {
		t.Fatal(r)
	}
	run(130, 1, 130)
	if state := f.state(); len(state["extra"].([]any)) != 130 || state["reviews"].(map[string]any)["7"].(map[string]any)["days"] != 0.0 {
		t.Fatal("did not restore in place")
	}
	run(0, 131, 0)
}

func TestCardImportReport(t *testing.T) {
	f := open(t, nil)
	path := filepath.Join(f.dir, "cards.csv")
	if err := os.WriteFile(path, []byte("Question,Answer\n\"a,b\",\"one\ntwo\"\n,empty\n\"a,b\",\"one\ntwo\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"card", "import", path, "--subject", "Test"}
	if code, msg := f.quiet(args...); code != 0 || !strings.Contains(msg, "Line 4") || !strings.Contains(msg, "empty") || !strings.Contains(msg, "Line 5") {
		t.Fatal(code, msg)
	}
	f.check(map[string]any{"extra": [][]string{{"Test", "a,b", "one\ntwo"}}})
	r := f.ok(args...)
	rows := r["rows"].([]any)
	if r["added"] != 0.0 || r["already"] != 2.0 || r["skipped"] != 1.0 || len(rows) != 3 ||
		rows[1].(map[string]any)["line"] != 4.0 || !strings.Contains(fmt.Sprint(rows[1]), "empty") {
		t.Fatal(r)
	}
	if code, r := f.try("Q,A\n\"unfinished", "card", "import", "-"); code != exitUsage || !strings.Contains(fmt.Sprint(r), "2") {
		t.Fatal(code, r)
	}
	f.check(map[string]any{"extra": [][]string{{"Test", "a,b", "one\ntwo"}}})
}

func TestCardImportStopsAfterConfirmedBatch(t *testing.T) {
	for _, failure := range []string{"refused", "lost", "missing revision"} {
		f, edits := pretend(t, func(n int, w http.ResponseWriter) {
			if n == 1 {
				fmt.Fprint(w, `{"revision":"6"}`)
				return
			}
			switch failure {
			case "lost":
				panic(http.ErrAbortHandler)
			case "missing revision":
				fmt.Fprint(w, `{}`)
			default:
				w.WriteHeader(503)
			}
		})
		var input strings.Builder
		for i := range 129 {
			fmt.Fprintf(&input, "Q%d,A\n", i)
		}
		code, r := f.try(input.String(), "card", "import", "-")
		if code != exitUnsaved || edits.Load() != 2 || r["added"] != 64.0 || r["revision"] != 6.0 || r["pending"] != 65.0 ||
			failure != "refused" && (!strings.Contains(fmt.Sprint(r), "may already be saved") || r["unconfirmed"] != 64.0) {
			t.Fatal(code, edits.Load(), r)
		}
	}
}

func TestCardMCP(t *testing.T) {
	f := open(t, map[string]any{"extra": [][]string{{"S", "Q", "A"}}})
	id := f.ok("card", "list")["cards"].([]any)[0].(map[string]any)["id"].(string)
	x := &tool{client: newClient(f.socket), now: time.Now}
	call := func(args string) bool {
		return x.callTool(mcpTools["desk_card"], json.RawMessage(args))["isError"] != true
	}
	if call(`{"action":"import","path":"cards.csv"}`) || call(`{"action":"import"}`) || call(`{"action":"remove","subject":"S"}`) ||
		call(`{"action":"remove","id":"--help"}`) || !call(`{"action":"remove","id":"`+id+`"}`) || len(f.ok("card", "list")["cards"].([]any)) != 0 {
		t.Fatal("desk_card should only remove by ID")
	}
}

func TestCardFields(t *testing.T) {
	for _, c := range []struct {
		name, input, subject string
		want                 [3]string
	}{
		{"two columns", "Q,A", "", [3]string{"My revision", "Q", "A"}},
		{"subject", "S,Q,A", "", [3]string{"S", "Q", "A"}},
		{"quoted tab", "\"a\tb\",A", "", [3]string{"My revision", "a\tb", "A"}},
		{"tab", "S\tWhy, now?\tA", "Other", [3]string{"Other", "Why, now?", "A"}},
		{"header", "answer,subject,question\nA,S,Q", "", [3]string{"S", "Q", "A"}},
		{"anki", "\ufeff#separator:tab\r\n#html:true\r\n#guid column:1\r\n#notetype column:2\r\n#deck column:3\r\n#tags column:6\r\n#columns:GUID\tNote Type\tDeck\tFront\tBack\tTags\r\nx\tBasic\tS\t<b>Q</b> &amp; Q\tA<br />B[sound:bell.mp3]\ttag\r\n", "", [3]string{"S", "Q & Q", "A\nB"}},
		{"column names", "#separator:pipe\n#columns:Back|Deck|Front|Tags\nA|S|Q|tag", "", [3]string{"S", "Q", "A"}},
		{"metadata", "#separator:semicolon\n#tags column:1\n#deck column:4\n#guid column:3\n#notetype column:5\ntag;Q;abc;Deck;Basic;A", "S", [3]string{"S", "Q", "A"}},
		{"guid starting with a hash", "#separator:tab\n#guid column:1\n#abc\tQ\tA", "", [3]string{"My revision", "Q", "A"}},
		{"hash in a question", "#1: What?,Q", "", [3]string{"My revision", "#1: What?", "Q"}},
		{"plain tags", "\"What does <img src=\"\"x\"\"> do?\",<source>", "", [3]string{"My revision", "What does <img src=\"x\"> do?", "<source>"}},
		{"old export", "<b>Question</b>\t[sound:test.mp3]", "", [3]string{"My revision", "<b>Question</b>", "[sound:test.mp3]"}},
		{"literal media", "#html:false\nQ,<img src='test.png'>", "", [3]string{"My revision", "Q", "<img src='test.png'>"}},
		{"literal", "#separator:comma\n#html:false\nQ,<b>2 &lt; 3</b>", "", [3]string{"My revision", "Q", "<b>2 &lt; 3</b>"}},
		{"paragraphs", "#html:true\n<div>One</div><div>Two</div>,2 &lt; 3", "", [3]string{"My revision", "One\nTwo", "2 < 3"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rows, err := parseCards([]byte(c.input), "-", c.subject)
			if err != nil || len(rows) != 1 || rows[0].words != c.want || rows[0].Reason != "" {
				t.Fatal(rows, err)
			}
		})
	}
}

func TestCardSkippedLines(t *testing.T) {
	s, q, a := strings.Repeat("😀", 30), strings.Repeat("😀", 90), strings.Repeat("😀", 250)
	input := strings.Join([]string{
		"#html:true", "#columns:Subject,Question,Answer",
		s + "," + q + "," + a, s + "x,Q,A", "S," + q + "x,A", "S,Q," + a + "x",
		"S,{{c2::word}},A", "S,Q,[sound:test.wav]", "S,<img src='test.png'>,A", "S,Q,", "", "S,,A",
	}, "\n")
	rows, err := parseCards([]byte(input), "-", "")
	if err != nil || len(rows) != 10 || rows[0].words != [3]string{s, q, a} {
		t.Fatal(len(rows), err)
	}
	for i, why := range []string{"subject", "question", "answer", "cloze", "media", "media", "empty", "empty", "empty"} {
		row := rows[i+1]
		if row.Line != i+4 || !strings.Contains(strings.ToLower(row.Reason), why) {
			t.Error(row.Line, row.Reason, why)
		}
	}
	rows, err = parseCards([]byte("#separator:tab\n#notetype column:1\nCloze\tWords\tHint"), "-", "")
	if err != nil || len(rows) != 1 || !strings.Contains(strings.ToLower(rows[0].Reason), "cloze") || rows[0].Line != 3 {
		t.Fatal(rows, err)
	}
	for _, input := range []string{"#separator:bad\nQ,A", "#guid column:0\nQ,A", "Q,A\n\"bad", "#html:maybe\nQ,A"} {
		if _, err := parseCards([]byte(input), "-", ""); err == nil {
			t.Error("accepted", input)
		}
	}
}

func TestCardMovesAndShortIDs(t *testing.T) {
	a, b := []string{"S", "Q", "A"}, []string{"T", "Q", "A"}
	d := &desk{Extra: [][]string{a, b, a}, CardSources: map[string]int{"source": 2}}
	cards := d.activeCards()
	id := cards[0].id
	r := cardRemoval{id: id[:12]}
	ops, err := r.batch(d)
	if err != nil || len(ops) != 1 || ops[0]["name"] != "7" {
		t.Fatal(ops, err)
	}
	if ops[0]["value"] != (cardReview{90, 253402300799999}) {
		t.Fatal(ops)
	}
	// A sync moves the personal card and puts the sourced copy first.
	d.Extra = [][]string{a, a, b}
	d.CardSources["source"] = 0
	ops, err = r.batch(d)
	if err != nil || len(ops) != 1 || ops[0]["name"] != "8" || d.activeCards()[1].id != id {
		t.Fatal(ops, err)
	}
	d = &desk{}
	for i := range 2000 {
		d.Extra = append(d.Extra, []string{"S", fmt.Sprint(i), "A"})
	}
	seen := map[string]bool{}
	for _, card := range d.activeCards() {
		start := card.id[:4]
		if seen[start] {
			r = cardRemoval{id: start}
			if ops, err = r.batch(d); err == nil || len(ops) != 0 || !strings.Contains(err.Error(), "More than one") {
				t.Fatal(ops, err)
			}
			return
		}
		seen[start] = true
	}
	t.Fatal("test data needs two IDs with the same start")
}

func TestCardImportSizeAndMoves(t *testing.T) {
	rows, err := parseCards([]byte("S,Q,<>&"), "-", "")
	if err != nil {
		t.Fatal(err)
	}
	card := []string{"S", "Q", "<>&"}
	data, _ := json.Marshal(card)
	d := &desk{Raw: make([]byte, (4<<20)-(256<<10)-len(data))}
	now := time.Unix(1800000000, 0)
	ops, n, err := planCards(d, rows, now, 0)
	if err != nil || n != 1 || len(ops) != 1 || ops[0]["kind"] != "AddCard" {
		t.Fatal(ops, n, err)
	}
	d.Raw = append(d.Raw, ' ')
	if ops, _, err = planCards(d, rows, now, 0); err == nil || len(ops) != 0 || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal(ops, err)
	}
	d.Extra = [][]string{{"T", "Q", "A"}, card}
	d.Reviews = map[string]cardReview{"8": {90, 253402300799999}}
	ops, _, err = planCards(d, rows, now, 0)
	if err != nil || len(ops) != 1 || ops[0]["kind"] != "GradeCard" || ops[0]["name"] != "8" {
		t.Fatal(ops, err)
	}
	d.Extra = append(d.Extra, card)
	if ops, _, err = planCards(d, rows, now, 0); err != nil || len(ops) != 0 || rows[0].Status != "already" {
		t.Fatal(ops, err)
	}
	importReport(rows, true, 0)
	d.Extra = d.Extra[:2]
	if ops, _, err = planCards(d, rows, now, 0); err != nil || len(ops) != 1 || ops[0]["value"] != (cardReview{0, now.UnixMilli()}) || rows[0].Reason != "" {
		t.Fatal(ops, rows, err)
	}
}

func TestCardImportPlan(t *testing.T) {
	var input strings.Builder
	for i := range 65 {
		fmt.Fprintf(&input, "Question %d,Answer\n", i)
	}
	input.WriteString("Question 64,Answer\n")
	rows, err := parseCards([]byte(input.String()), "-", "S")
	if err != nil {
		t.Fatal(err)
	}
	d := &desk{}
	now := time.Unix(1800000000, 0)
	ops, n, err := planCards(d, rows, now, 0)
	if err != nil || len(ops) != 64 || n != 64 || ops[63]["index"] != 63 || rows[65].Status != "already" || !strings.Contains(rows[65].Reason, "line 65") {
		t.Fatal(len(ops), n, err, rows[65])
	}
	if r := importReport(rows, true, 0); !strings.Contains(r.text, "Line 66") || !strings.Contains(r.text, "line 65") || r.data["added"] != 65 {
		t.Fatal(r.text)
	}
	pending := append([]importRow(nil), rows...)
	pending[64].Status, pending[65].Status = "pending", "pending"
	if r := importReport(pending, false, 6); r.data["added"] != 64 || r.data["pending"] != 2 || !strings.Contains(r.text, "Added 64") || !strings.Contains(r.text, "line 65") {
		t.Fatal(r.text)
	}
	pending[64].Status = "unconfirmed"
	r := importReport(pending, false, 6)
	if r.data["added"] != 64 || r.data["unconfirmed"] != 1 || r.data["pending"] != 2 ||
		!strings.Contains(r.text, "confirmed 64") || !strings.Contains(r.text, "may already be saved") || !strings.Contains(r.text, "1 unconfirmed") {
		t.Fatal(r.text)
	}
	// Only the last card would exceed the limit. Refuse before the first save.
	var first [][]string
	for i := range 64 {
		first = append(first, rows[i].words[:])
	}
	data, _ := json.Marshal(first)
	d.Raw = make([]byte, (4<<20)-(256<<10)-(len(data)-2))
	if ops, _, err := planCards(d, rows, now, 0); err == nil || len(ops) != 0 {
		t.Fatal(len(ops), err)
	}
	// A fresh read after a conflict can find work that someone else saved.
	d = &desk{Extra: first}
	ops, n, err = planCards(d, rows, now, 0)
	if err != nil || len(ops) != 1 || n != len(rows) || ops[0]["index"] != 64 || rows[0].Status != "already" {
		t.Fatal(len(ops), n, err, rows[0])
	}
}

func TestCardImportBadData(t *testing.T) {
	f := &fixture{t: t, dir: t.TempDir()}
	f.socket = filepath.Join(f.dir, "absent")
	for _, bad := range []string{strings.Repeat("\n", 100001), "Q,\xff", "#deck column:1\n#guid column:1\nS,Q,A", "Q,A\n\"no end"} {
		if code, r := f.try(bad, "card", "import", "-"); code != exitUsage {
			t.Error(code, r)
		}
	}
}

func TestCardConflict(t *testing.T) {
	f := open(t, map[string]any{"extra": [][]string{{"S", "First", "A"}}})
	code, msg := f.between([]string{"card", "add", "S", "Later", "B"}, "card", "remove", "--subject", "S")
	if left := f.ok("card", "list")["cards"].([]any); code != 0 || len(left) != 1 || left[0].(map[string]any)["question"] != "Later" {
		t.Fatal(code, msg, left)
	}
	path := filepath.Join(f.dir, "cards.tsv")
	if err := os.WriteFile(path, []byte("S\tNew\tC\nS\tLast\tD"), 0600); err != nil {
		t.Fatal(err)
	}
	code, msg = f.between([]string{"card", "add", "S", "New", "C"}, "card", "import", path)
	if code != 0 || !strings.Contains(msg, "Added 1") {
		t.Fatal(code, msg)
	}
	f.check(map[string]any{"extra": [][]string{{"S", "First", "A"}, {"S", "Later", "B"}, {"S", "New", "C"}, {"S", "Last", "D"}}})
}

func cardInput(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "Q%d,A\n", i)
	}
	return b.String()
}

func TestCardLimits(t *testing.T) {
	now := time.Unix(1800000000, 0)
	rows, err := parseCards([]byte(cardInput(1001)), "-", "S")
	if err != nil {
		t.Fatal(err)
	}
	check := func(d *desk, input []importRow, line, why string) {
		t.Helper()
		ops, _, err := planCards(d, input, now, 0)
		if why == "" {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		if err == nil || len(ops) != 0 || !strings.Contains(err.Error(), "Line "+line) || !strings.Contains(err.Error(), why) {
			t.Fatalf("got %d edits and %v, want line %s about %s", len(ops), err, line, why)
		}
	}
	check(&desk{}, rows[:1000], "", "")
	check(&desk{}, rows, "1001", "1,000")
	if ops, _, err := planCards(&desk{}, rows[64:], now, 64); err == nil || len(ops) != 0 || !strings.Contains(err.Error(), "Line 1001") {
		t.Fatal("lost the count from an earlier batch", err)
	}
	d := &desk{Extra: [][]string{{"S", "Q0", "A"}}}
	check(d, rows, "", "")
	d.Reviews = map[string]cardReview{"7": {90, cardOver}}
	check(d, rows, "1001", "1,000")
	for range 1998 {
		d.Extra = append(d.Extra, []string{"S", "Old", "A"})
	}
	check(d, rows[:2], "", "")
	check(d, rows[:3], "3", "2,000")
	d.Extra = append(d.Extra, []string{"S", "Old", "A"})
	check(d, rows[:1], "", "")
	d = &desk{}
	data, _ := json.Marshal(rows[0].words)
	for _, reserved := range []int{256 << 10, 0} {
		d.Raw = make([]byte, (4<<20)-reserved-len(data)+1)
		check(d, rows[:1], "1", "4 MiB")
	}
}

func TestCardMalformedLine(t *testing.T) {
	f := &fixture{t: t, dir: t.TempDir()}
	f.socket = filepath.Join(f.dir, "absent")
	for _, tc := range []struct {
		input string
		line  int
		why   string
	}{
		{cardInput(80) + "Q,A,extra", 81, "column"},
		{cardInput(80) + "alone", 81, "column"},
		{cardInput(80) + "\"unfinished", 81, "quot"},
		{cardInput(80) + "bad,\xff", 81, "UTF-8"},
		{"Q,A,B,C", 1, "column"},
		{"Question,Answer\nQ,A\nQ,A,B", 3, "column"},
		{"Front,Front,Back\nQ,A,B", 1, "column"},
		{"Subject,Question\nS,Q", 1, "column"},
		{"#separator:tab\n#columns:Front\tBack\nQ\tA\tB", 3, "column"},
		{"#separator:tab\n#deck column:4\nS\tQ\tA", 2, "column"},
		{"#separator:tab\n#guid column:1\nID\tQ", 2, "column"},
		{"#html:true\n#html:false\nQ,A", 2, "header"},
		{"#html:wrong\nQ,A", 1, "html"},
		{"#separator:tab\n#columns:\"bad\nQ\tA", 2, "column"},
		{"#columns:\nQ,A", 1, "column"},
		{"#separater:tab\nQ\tA", 1, "header"},
		{"#colums:Front,Back\nQ,A", 1, "header"},
		{strings.Repeat("\n", 100001), 100001, "100,000"},
	} {
		code, r := f.try(tc.input, "card", "import", "-", "--dry-run")
		msg := fmt.Sprint(r["error"])
		if code != exitUsage || !strings.Contains(strings.ToLower(msg), fmt.Sprintf("line %d", tc.line)) || !strings.Contains(msg, tc.why) {
			t.Errorf("want line %d about %s, got %d %s", tc.line, tc.why, code, msg)
		}
	}
}

func TestCardMediaNotice(t *testing.T) {
	rows, err := parseCards([]byte("#html:true\nQ,<b>words</b><img src='a.png'>\nQ,words[sound:x]\nQ,[sound:y]\nQ,<img src='z'>\n"), "-", "")
	if err != nil || len(rows) != 4 {
		t.Fatal(rows, err)
	}
	if _, _, err = planCards(&desk{}, rows, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		report := importReport(rows, dry, 1)
		if report.data["added"] != 1 || report.data["already"] != 1 || report.data["skipped"] != 2 {
			t.Fatal(report.text)
		}
		for _, line := range []string{"Line 2", "Line 3", "Line 4", "Line 5"} {
			if !strings.Contains(report.text, line) {
				t.Fatal(report.text)
			}
		}
		if strings.Count(report.text, "omitted") != 2 || bytes.Count(encode(report.data), []byte("omitted")) != 2 {
			t.Fatal(report.text)
		}
	}
}

func TestCardPreflightLeavesDeskAlone(t *testing.T) {
	f := open(t, nil)
	for _, input := range []string{cardInput(1001), cardInput(96) + "Q,A,extra", cardInput(96) + "\"bad", cardInput(96) + "Q,\xff"} {
		if code, r := f.try(input, "card", "import", "-"); code == 0 || f.ok("status")["revision"] != 1.0 {
			t.Fatal(code, r["error"])
		}
	}
	f.check(map[string]any{"extra": [][]string{}})
	if code, r := f.try("Q,A\n,empty\n", "card", "import", "-", "--dry-run"); code != 0 || r["skipped"] != 1.0 || f.ok("status")["revision"] != 1.0 {
		t.Fatal(code, r)
	}
}

func TestCardInterruptedImportResumes(t *testing.T) {
	f := open(t, nil)
	input := cardInput(129)
	var out, bad bytes.Buffer
	x := &tool{in: strings.NewReader(input), out: &out}
	reads := 0
	x.now = func() time.Time {
		reads++
		if reads == 2 {
			x.client = newClient(filepath.Join(f.dir, "gone"))
		}
		return time.Now()
	}
	code := x.main([]string{"--socket", f.socket, "card", "import", "-"}, &bad)
	if code != exitDown || !strings.Contains(bad.String(), "Added 64") || len(f.state()["extra"].([]any)) != 64 {
		t.Fatal(code, bad.String())
	}
	code, r := f.try(input, "card", "import", "-")
	if code != 0 || r["added"] != 65.0 || r["already"] != 64.0 || len(f.state()["extra"].([]any)) != 129 {
		t.Fatal(code, r)
	}
}
