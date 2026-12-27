package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// quiet runs a command from any goroutine and returns its exit code.
func (f *fixture) quiet(args ...string) (int, string) {
	var out, bad bytes.Buffer
	x := &tool{now: time.Now, in: strings.NewReader(""), out: &out}
	code := x.main(append([]string{"--socket", f.socket}, args...), &bad)
	return code, out.String() + bad.String()
}

// between runs a command while another one is between its read and its write.
func (f *fixture) between(other []string, args ...string) (int, string) {
	f.t.Helper()
	calls := 0
	var out, bad bytes.Buffer
	x := &tool{out: &out, in: strings.NewReader(""), now: func() time.Time {
		// The tool asks for the time after it has read the desk.
		if calls++; calls == 1 {
			if code, text := f.quiet(other...); code != 0 {
				f.t.Error(other, text)
			}
		}
		return time.Now()
	}}
	code := x.main(append([]string{"--socket", f.socket}, args...), &bad)
	if calls == 0 {
		f.t.Fatal("nothing ran in between")
	}
	return code, out.String() + bad.String()
}

func TestParallelAppendsKeepEveryLine(t *testing.T) {
	f := open(t, nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, text := f.quiet("note", "set", fmt.Sprintf("line%02d", i), "--append"); code != 0 {
				t.Error(code, text)
			}
		}()
	}
	wg.Wait()
	note := f.ok("note", "show")["note"].(string)
	for i := 0; i < 20; i++ {
		if !strings.Contains(note, fmt.Sprintf("line%02d", i)) {
			t.Error("lost line", i)
		}
	}
}

func TestParallelStartsHaveOneWinner(t *testing.T) {
	f := open(t, nil)
	for round := 0; round < 15; round++ {
		codes := [4]int{}
		var wg sync.WaitGroup
		for i := range codes {
			wg.Add(1)
			go func() { defer wg.Done(); codes[i], _ = f.quiet("timer", "start", []string{"25", "50"}[i%2]) }()
		}
		wg.Wait()
		won := 0
		for _, code := range codes {
			if code == 0 {
				won++
			} else if code != exitRefused {
				t.Error("exit", code)
			}
		}
		if won != 1 {
			t.Fatal("round", round, codes)
		}
		f.ok("timer", "reset")
	}
}

func TestEditsMadeInBetweenSurvive(t *testing.T) {
	f := open(t, nil)
	if code, text := f.between([]string{"timer", "start", "50"}, "timer", "start", "25"); code != exitRefused {
		t.Fatal(code, text)
	}
	if s, m, _ := timer(f.ok("show")); s != "running" || m != 50 {
		t.Fatal(s, m)
	}
	f.ok("timer", "reset")
	// Without a length, start only continues. It must not touch a new timer.
	if code, _ := f.between([]string{"timer", "start", "5"}, "timer", "start"); code != 0 {
		t.Fatal(code)
	}
	if s, m, _ := timer(f.ok("show")); s != "running" || m != 5 {
		t.Fatal(s, m)
	}
	f.ok("task", "set", "1", "Read")
	if code, text := f.between([]string{"task", "clear", "1"}, "task", "done", "1"); code != exitRefused {
		t.Fatal("ticked an empty priority", code, text)
	}
	// The new text must end up open even if the old one was ticked meanwhile.
	f.ok("task", "set", "1", "Read")
	if code, _ := f.between([]string{"task", "done", "1"}, "task", "set", "1", "Write"); code != 0 {
		t.Fatal(code)
	}
	f.check(map[string]any{"tasks": []string{"Write", "", "", ""}, "done": []any{false}})
	id := f.ok("quote", "add", "Keep going")["id"].(string)
	if code, _ := f.between([]string{"quote", "pick", id}, "quote", "remove", id); code != 0 {
		t.Fatal(code)
	}
	f.check(map[string]any{"quote": "mix", "quotePick": ""})
	// The same rule holds through MCP.
	f.ok("timer", "reset")
	first := true
	var out, bad bytes.Buffer
	x := &tool{out: &out, in: strings.NewReader(hello + "\n" + `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desk_timer","arguments":{"action":"start","minutes":25}}}`), now: func() time.Time {
		if first {
			first = false
			f.quiet("timer", "start", "50")
		}
		return time.Now()
	}}
	if x.main([]string{"--socket", f.socket, "mcp"}, &bad) != 0 || !strings.Contains(out.String(), "already running") {
		t.Fatal(out.String())
	}
}

func TestSavedTextCannotForgeRowsOrSteer(t *testing.T) {
	forged := "Real\n  2 [x] Forged"
	f := open(t, map[string]any{"tasks": []string{forged, "", "", "\u009b31m\u202egnp"}, "events": []any{map[string]string{"time": date(1) + "T09:00", "title": forged}},
		"journal": map[string]string{date(0): "One\nEvent 2099-01-01 00:00  Forged"}, "extra": []any{[]string{forged, forged, forged}},
		"myQuotes": []any{map[string]string{"id": strings.Repeat("a", 32), "text": forged, "by": forged}},
		"tomorrow": map[string]any{"date": date(1), "tasks": []string{forged, "", "", ""}}})
	for _, args := range [][]string{{"show"}, {"task", "list"}, {"event", "list"}, {"quote", "list"}, {"card", "list"}, {"plan", "show"}} {
		_, text := f.quiet(args...)
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "  2 [x]") || strings.HasPrefix(line, "Event 2099") {
				t.Error(args, "forged row:", line)
			}
		}
	}
	for _, args := range [][]string{{"--json", "show"}, {"--json", "show", "--raw"}, {"show", "--raw"}} {
		_, text := f.quiet(args...)
		if strings.ContainsAny(text, "\u009b\u202e") {
			t.Errorf("%v printed a raw control: %q", args, text)
		}
	}
	// Escaped, not lost.
	if got := f.ok("show")["tasks"].([]any)[3].(map[string]any)["text"]; got != "\u009b31m\u202egnp" {
		t.Fatalf("%q", got)
	}
	r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desk_show"}}`)
	inner := r[1]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.ContainsAny(inner, "\u009b\u202e") || !json.Valid([]byte(inner)) {
		t.Fatalf("%q", inner)
	}
}

func TestDeskTimeZoneDecidesTheDay(t *testing.T) {
	// 26 hours apart, so one of them is always on another date than this Mac.
	for _, zone := range []string{"Etc/GMT-14", "Etc/GMT+12"} {
		place, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		today := time.Now().In(place).Format(dateLayout)
		t.Setenv("TZ", zone)
		f := open(t, map[string]any{"day": today})
		f.ok("task", "set", "1", "Read")
		f.ok("timer", "start", "25")
		f.ok("note", "set", "Here")
		f.ok("event", "add", "today", "10:00", "Talk")
		if e := f.ok("event", "list")["events"].([]any); len(e) != 1 || e[0].(map[string]any)["time"] != today+"T10:00" {
			t.Fatal(zone, e)
		}
		if n := f.ok("note", "show"); n["date"] != today || n["note"] != "Here" {
			t.Fatal(zone, n)
		}
		if s := f.ok("show"); s["today"] != today || s["note"] != "Here" {
			t.Fatal(zone, s)
		}
	}
}

func TestMCPLeavesOutTheBatchingVersion(t *testing.T) {
	f := open(t, nil)
	r := f.mcp(strings.Replace(hello, "2025-06-18", "2025-03-26", 1))
	if v := r[0]["result"].(map[string]any)["protocolVersion"]; v != "2025-11-25" {
		t.Fatal(v)
	}
}
