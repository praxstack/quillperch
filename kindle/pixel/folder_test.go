package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFolderCommands(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	f.ok("park", "first")
	if code, r := f.try("second 🐈\n", "park", "-"); code != 0 {
		t.Fatal(r)
	}
	f.ok("notes", "link", root, "--daily", "Day/YYYY/MM/DD", "--inbox", "To do.md")
	f.ok("notes", "status")
	data, err := os.ReadFile(filepath.Join(root, "To do.md"))
	if err != nil || strings.Count(string(data), "(captured ") != 2 || !strings.Contains(string(data), "- [ ] second 🐈") {
		t.Fatal(err, string(data))
	}
	if _, err = os.Stat(filepath.Join(root, "Pixel", "Day", strings.ReplaceAll(date(0), "-", "/")+".md")); err != nil {
		t.Fatal(err)
	}
	f.ok("notes", "pin", "To do.md")
	f.ok("notes", "unpin", "To do.md")
	f.fails(exitRefused, "notes", "pin", "../Other.md")
	f.ok("notes", "unlink")
	if f.ok("notes", "status")["linked"] != false {
		t.Fatal("still linked")
	}
}

func TestWeeklyNoteCommand(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	f.fails(exitRefused, "notes", "weekly", "on")
	f.fails(exitUsage, "notes", "weekly", "maybe")
	f.fails(exitUsage, "notes", "weekly")
	f.ok("task", "set", "1", "Read")
	f.ok("task", "done", "1")
	f.ok("notes", "link", root)
	path := fmt.Sprint(f.ok("notes", "weekly", "on")["weekly"])
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil || !strings.Contains(string(data), "- Read\n") {
		t.Fatal(err, string(data))
	}
	if f.ok("notes", "weekly", "off")["weekly"] != nil {
		t.Fatal("still on")
	}
}

func TestFolderMCP(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Book.md"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	// The person chooses the folder. An agent works inside it.
	f.ok("notes", "link", root)
	for _, args := range []string{`{"action":"pin","path":"Book.md"}`, `{"action":"status"}`, `{"action":"unpin","path":"Book.md"}`, `{"text":"save this"}`} {
		name := "desk_notes"
		if strings.HasPrefix(args, `{"text"`) {
			name = "desk_park"
		}
		replies := f.mcp(hello, fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args))
		if result, ok := replies[1]["result"].(map[string]any); !ok || result["isError"] == true {
			t.Fatal(replies[1])
		}
	}
}

func TestNotesOwnedAndOptIn(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	file := filepath.Join(root, date(0)+".md")
	if err := os.WriteFile(file, []byte("Keep this\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := f.ok("notes", "link", root)
	if link["daily"] != "Pixel/"+date(0)+".md" || link["template"] != "![[Pixel/{{date:YYYY-MM-DD}}]]" {
		t.Error(link)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "Keep this\n" {
		t.Error(err, string(b))
	}
	f.ok("notes", "link", root, "--into-daily")
	status := f.ok("notes", "status")
	if status["daily"] != date(0)+".md" || !strings.Contains(fmt.Sprint(status["warning"]), "another app") {
		t.Error(status)
	}
	if b, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(b), "Keep this\n<!-- pixel:start -->") {
		t.Error(err, string(b))
	}
}

func TestCaptureFullMessage(t *testing.T) {
	var rows []any
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("%032x", i)
		rows = append(rows, map[string]any{"id": id, "at": i + 1, "text": "keep", "done": false})
	}
	f := open(t, map[string]any{"captures": rows})
	r := f.fails(exitRefused, "park", "one more")
	if !strings.Contains(fmt.Sprint(r), "Your list is full. Tick some off first.") {
		t.Fatal(r)
	}
}

func TestNotesPlainOutput(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	for _, opt := range [][]string{nil, {"--into-daily"}} {
		f.ok(append([]string{"notes", "link", root}, opt...)...)
		var out strings.Builder
		x := &tool{out: &out}
		if code := x.main([]string{"--socket", f.socket, "notes", "status"}, &out); code != 0 {
			t.Fatal(out.String())
		}
		want := "\n![[Pixel/{{date:YYYY-MM-DD}}]]\n"
		if len(opt) > 0 {
			want = "You could lose changes if another app saves your daily note at the same moment."
		}
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestStatusReportsNotesProblem(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	inbox := filepath.Join(root, "Inbox.md")
	if err := os.WriteFile(inbox, []byte("Private"), 0400); err != nil {
		t.Fatal(err)
	}
	f.ok("park", "Save this")
	problem := f.ok("notes", "link", root)["problem"]
	if problem == nil || f.ok("status")["notesProblem"] != problem {
		t.Fatal("missing folder problem", problem)
	}
	var out strings.Builder
	x := &tool{out: &out}
	if code := x.main([]string{"--socket", f.socket, "status"}, &out); code != 0 || !strings.Contains(out.String(), problem.(string)) {
		t.Fatal(out.String())
	}
	f.ok("notes", "unlink")
	if f.ok("status")["notesProblem"] != nil {
		t.Fatal("stale folder problem")
	}
}

func TestDismissCopyNotice(t *testing.T) {
	f := open(t, nil)
	root := t.TempDir()
	f.ok("notes", "link", root)
	if err := os.WriteFile(filepath.Join(root, ".pixel-12345"), []byte("Keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if p := f.ok("notes", "status")["problem"]; !strings.Contains(fmt.Sprint(p), "Inbox (other copy).md") {
			t.Fatal(p)
		}
	}
	var out strings.Builder
	x := &tool{out: &out}
	if code := x.main([]string{"--socket", f.socket, "notes", "status"}, &out); code != 0 || !strings.Contains(out.String(), "pixel notes dismiss") {
		t.Fatal(out.String())
	}
	if got := f.ok("status")["notesProblem"]; got != "Check Inbox (other copy).md." {
		t.Fatal(got)
	}
	f.ok("notes", "dismiss")
	if p := f.ok("notes", "status")["problem"]; p != nil {
		t.Fatal(p)
	}
	if b, err := os.ReadFile(filepath.Join(root, "Inbox (other copy).md")); err != nil || string(b) != "Keep" {
		t.Fatal(string(b), err)
	}
}

func TestParkOnly(t *testing.T) {
	if _, ok := commands["capture"]; ok {
		t.Error("duplicate command")
	}
	if _, ok := mcpTools["desk_capture"]; ok {
		t.Error("duplicate tool")
	}
	f := open(t, nil)
	for _, bad := range []string{"one\ntwo", "one\rtwo", "one\x00two"} {
		if code, _ := f.try(bad, "park", "-"); code != exitUsage {
			t.Error("accepted", bad)
		}
	}
	if code, r := f.try("Private words\r\n", "park", "-"); code != 0 {
		t.Fatal(r)
	}
	rows := f.state()["captures"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["text"] != "Private words" {
		t.Fatal(rows)
	}
}
