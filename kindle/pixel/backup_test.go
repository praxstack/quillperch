package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackup(t *testing.T) {
	f := open(t, map[string]any{"tasks": []string{"Read", "", "", ""}, "journal": map[string]string{date(0): "Words"}})
	file := filepath.Join(f.dir, "a.json")
	r := f.ok("backup", file)
	if info, err := os.Stat(file); err != nil || !private(info) || r["path"] != file || len(r["code"].(string)) != 12 {
		t.Fatal(info, err, r)
	}
	f.fails(exitRefused, "backup", file) // never replaces a file
	f.fails(exitRefused, "backup", filepath.Join(f.dir, "desk", "b.json"))
	f.fails(exitRefused, "backup", filepath.Join(f.dir, "missing", "b.json"))
}

func TestParkedThoughts(t *testing.T) {
	f := open(t, map[string]any{"tasks": []string{"Read", "", "", ""}, "done": []any{false, true}})
	for _, words := range []string{"Call home", "Book a room", strings.Repeat("long ", 20)} {
		f.ok("park", words)
	}
	id := func(i int) string {
		return f.ok("parked", "list")["parked"].([]any)[i].(map[string]any)["id"].(string)
	}
	long := id(2)
	f.ok("parked", "move", id(0), "today")
	f.check(map[string]any{"tasks": []string{"Read", "Call home", "", ""}, "done": []any{false, false}})
	f.ok("parked", "move", id(0), "tomorrow")
	f.check(map[string]any{"tomorrow": map[string]any{"date": date(1), "tasks": []string{"Read", "Call home", "Book a room", ""}}})
	f.fails(exitUsage, "parked", "move", long, "today") // too long for a priority
	f.ok("parked", "move", long, "today", "Short", "title")
	f.fails(exitRefused, "parked", "done", long)
	f.ok("task", "set", "4", "Full")
	f.ok("park", "One more")
	f.fails(exitRefused, "parked", "move", id(0), "today")
	f.ok("parked", "done", id(0))
	if left := f.ok("parked", "list")["parked"].([]any); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestCardReview(t *testing.T) {
	f := open(t, map[string]any{"extra": [][]string{{"S", "Q", "A"}, {"S", "Gone", "A"}}, "reviews": map[string]any{"8": map[string]any{"days": 90, "due": int64(cardOver)}}})
	due := func() int { return len(f.ok("card", "due")["cards"].([]any)) }
	both := (&desk{Extra: [][]string{{"S", "Q", "A"}, {"S", "Gone", "A"}}}).activeCards()
	card, gone := both[0].id, both[1].id
	if due() != 1 || f.ok("card", "review", card)["answer"] != "A" || due() != 1 {
		t.Fatal("looking at an answer changed the card")
	}
	for _, step := range []struct {
		grade string
		days  float64
	}{{"good", 2}, {"good", 4}, {"hard", 1}, {"again", 0}, {"good", 2}} {
		if r := f.ok("card", "review", card[:8], step.grade); r["days"] != step.days {
			t.Fatal(step, r)
		}
	}
	if due() != 0 {
		t.Fatal("a reviewed card is still due")
	}
	f.fails(exitRefused, "card", "review", gone, "good") // removed
	f.fails(exitRefused, "card", "review", "nothing")
	f.fails(exitUsage, "card", "review", card, "easy")
}

func TestPageCommandLimits(t *testing.T) {
	f := open(t, map[string]any{"quote": "off"})
	f.fails(exitRefused, "quote", "next")
	f.fails(exitRefused, "now", "1")
	f.fails(exitUsage, "daylight", "91", "0")
	f.fails(exitUsage, "daylight", "NaN", "0")
	f.ok("daylight", "51.52", "-0.13")
	f.check(map[string]any{"solar": []int{515, -1}})
	f.ok("daylight", "off")
	f.check(map[string]any{"solar": nil})
	f.fails(exitRefused, "sync") // not paired
	if kept := f.ok("kept", "list")["kept"].([]any); len(kept) != 0 {
		t.Fatal(kept)
	}
	f.fails(exitRefused, "kept", "done", "kept-x")
}
