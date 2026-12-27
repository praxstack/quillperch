package main

import (
	"strings"
	"testing"
	"time"
)

func TestNowCommands(t *testing.T) {
	f := open(t, nil)
	f.ok("view", "now")
	f.fails(exitRefused, "next", "1", "empty")
	f.ok("task", "set", "1", "Study")
	f.ok("next", "1", "Read", "one page")
	f.fails(exitUsage, "next", "1", strings.Repeat("x", 81))
	f.ok("focus", "5")
	end := f.state()["end"].(float64)
	if end < float64(time.Now().UnixMilli()+295000) {
		t.Fatal("not running")
	}
	f.ok("park", "look this up")
	f.check(map[string]any{"view": "now", "step0": map[string]string{"task": "Study", "text": "Read one page"}, "duration": 5, "end": end, "rest": false})
	f.fails(exitUsage, "park", strings.Repeat("a", 281))
	f.fails(exitUsage, "focus", "20")
	f.fails(exitRefused, "focus", "5")
	if f.state()["captures"].([]any)[0].(map[string]any)["text"] != "look this up" {
		t.Fatal("thought")
	}
}
func TestNowMCP(t *testing.T) {
	f := open(t, map[string]any{"tasks": []string{"Read", "", "", ""}})
	for _, c := range [][2]string{{"desk_look", `{"setting":"view","value":"now"}`}, {"desk_next", `{"number":1,"text":"--help"}`}, {"desk_focus", `{"minutes":5}`}, {"desk_park", `{"text":"--json"}`}} {
		r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+c[0]+`","arguments":`+c[1]+`}}`)
		v, ok := r[1]["result"].(map[string]any)
		if !ok || v["isError"] == true {
			t.Error(c, r[1])
		}
	}
	f.check(map[string]any{"view": "now", "step0": map[string]string{"task": "Read", "text": "--help"}, "duration": 5, "rest": false})
}

func TestNowConcurrentSteps(t *testing.T) {
	f := open(t, map[string]any{"tasks": []string{"Read", "", "", ""}})
	if code, _ := f.between([]string{"next", "1", "Other words"}, "next", "1", "My words"); code != exitRefused {
		t.Error("wrote over a concurrent step")
	}
	task := f.ok("task", "list")["tasks"].([]any)[0].(map[string]any)
	if task["next"] != "Other words" {
		t.Error(task)
	}
	f.ok("task", "set", "1", "Write")
	if _, ok := f.ok("task", "list")["tasks"].([]any)[0].(map[string]any)["next"]; ok {
		t.Error("step on different priority")
	}
}

func TestParkFull(t *testing.T) {
	rows := make([]map[string]any, 100)
	for i := range rows {
		rows[i] = map[string]any{"id": newID(), "text": "saved", "done": false, "at": i + 1}
	}
	f := open(t, map[string]any{"captures": rows})
	result := f.fails(exitRefused, "park", "new")
	if !strings.Contains(string(encode(result)), "Your list is full. Tick some off first.") {
		t.Fatal(result)
	}
	f.check(map[string]any{"captures": rows})
}
