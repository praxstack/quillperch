package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// test_newday.js holds the same cases for the page.
func TestNewDay(t *testing.T) {
	parked := capture{ID: "73b2ccdb4f8efbc845b9f0496238c1f6", Text: "Call the bank", At: 1735603200000}
	for name, c := range map[string]struct {
		tasks []string
		done  []bool
		date  string
		plan  []string
		want  string
		rows  []capture
	}{
		"ticked work is over": {[]string{"A", "B", "", "D"}, []bool{true, false, false, true}, "", nil, ",B,,", nil},
		"all four ticked":     {[]string{"A", "B", "C", "D"}, []bool{true, true, true, true}, "", nil, ",,,", nil},
		"the plan leads":      {[]string{"A", "B", "", ""}, []bool{true}, "2025-01-01", []string{"P", "", "Q", ""}, "P,B,Q,", nil},
		"planned again":       {[]string{"P", "B", "", ""}, []bool{}, "2025-01-01", []string{"P", "", "", ""}, "P,B,,", nil},
		"no room left":        {[]string{"Call the bank", "", "", ""}, []bool{}, "2025-01-01", []string{"P", "Q", "R", "S"}, "P,Q,R,S", []capture{parked}},
		"a later plan waits":  {[]string{"A", "B", "", ""}, []bool{true}, "2025-01-02", []string{"P", "", "", ""}, ",B,,", nil},
	} {
		var desk fields
		deskDecode(newDesk(time.Date(2024, 12, 31, 12, 0, 0, 0, time.UTC)), &desk)
		desk["tasks"], desk["done"] = encoded(c.tasks), encoded(c.done)
		if c.plan != nil {
			desk["tomorrow"] = encoded(map[string]any{"date": c.date, "tasks": c.plan})
		}
		raw, ok := applyEdits(encoded(desk), []fields{{"kind": encoded("NextDay"), "value": encoded("2025-01-01")}})
		if !ok {
			t.Fatal(name, "refused")
		}
		var got struct {
			Day      string
			Tasks    []string
			Done     []bool
			Captures []capture
			Tomorrow json.RawMessage
		}
		json.Unmarshal(raw, &got)
		if strings.Join(got.Tasks, ",") != c.want || len(got.Done) != 0 || got.Day != "2025-01-01" ||
			string(encoded(got.Captures)) != string(encoded(c.rows)) || (got.Tomorrow != nil) != (name == "a later plan waits") {
			t.Error(name, string(raw))
		}
	}
}

// The same two cases as "a step moves with its task" in test_newday.js.
func TestAStepMovesWithItsTask(t *testing.T) {
	step := func(i int, task, text string) fields {
		return fields{"kind": encoded("SetNext"), "index": encoded(i), "day": encoded("2024-01-01"), "task": encoded(task), "value": encoded(text)}
	}
	turn := fields{"kind": encoded("NextDay"), "value": encoded("2024-01-02")}
	desk := parts(t, deskWith(t, newDesk(mergeDay), setTask(0, "A", "2024-01-01"), setTask(1, "B", "2024-01-01"), setTask(2, "C", "2024-01-01"),
		step(1, "B", "Open the book"), step(2, "C", "Call Sam"), planned("P", "Q", "", "R"), turn))
	var rows []capture
	deskDecode(desk["captures"], &rows)
	if string(desk["tasks"]) != `["P","Q","A","R"]` || len(rows) != 2 || rows[0].Text != "B · Next: Open the book" || rows[1].Text != "C · Next: Call Sam" {
		t.Error(string(desk["tasks"]), rows)
	}
	desk = parts(t, deskWith(t, newDesk(mergeDay), setTask(0, "A", "2024-01-01"), tickPick(0, "2024-01-01"), setTask(1, "B", "2024-01-01"),
		step(1, "B", "Open the book"), planned("P", "Q", "", ""), turn))
	if string(desk["tasks"]) != `["P","Q","B",""]` || string(desk["step2"]) != `{"task":"B","text":"Open the book"}` {
		t.Error(string(desk["tasks"]), string(desk["step2"]))
	}
}
