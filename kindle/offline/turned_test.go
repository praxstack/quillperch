package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two devices reach the new day apart: one of them turned the day itself, the
// other is still on the old one and its merge replays the turn.
func turnedApart(t *testing.T, base json.RawMessage, sleeping, awake []fields) merged {
	t.Helper()
	next := deskWith(t, base, append([]fields{{"kind": encoded("NextDay"), "value": encoded("2024-01-02")}}, awake...)...)
	return mergeDesks(base, next, deskWith(t, base, sleeping...), at(200), at(100))
}
func planned(tasks ...string) fields {
	return fields{"kind": encoded("PlanTomorrow"), "value": encoded(map[string]any{"date": "2024-01-02", "tasks": tasks})}
}
func fourTasks(t *testing.T, more ...fields) json.RawMessage {
	t.Helper()
	ops := []fields{}
	for i, text := range []string{"A", "B", "C", "D"} {
		ops = append(ops, setTask(i, text, "2024-01-01"))
	}
	return deskWith(t, newDesk(mergeDay), append(ops, more...)...)
}

func TestTurnedApartKeepsOneCopyAndEveryTick(t *testing.T) {
	base := fourTasks(t, planned("P", "", "", ""))
	got := turnedApart(t, base, []fields{tickPick(0, "2024-01-01")}, []fields{tickPick(2, "2024-01-02")})
	expect(t, got.State, map[string]string{"tasks": `["P","B","C","D"]`, "done": `[false,true,false,false]`})
	if rows := string(parts(t, got.State)["captures"]); strings.Contains(rows, `"D"`) {
		t.Error("D is a priority and a parked thought", rows)
	}
	if len(got.Left) != 0 {
		t.Error(got.Left)
	}
}

func TestTurnedApartKeepsTheNextStep(t *testing.T) {
	base := fourTasks(t, planned("P", "", "", ""))
	step := fields{"kind": encoded("SetNext"), "index": encoded(2), "day": encoded("2024-01-02"), "task": encoded("B"), "value": encoded("Open the book")}
	got := turnedApart(t, base, []fields{tickPick(0, "2024-01-01")}, []fields{step})
	expect(t, got.State, map[string]string{"step1": `{"task":"B","text":"Open the book"}`})
}

func TestAnUntouchedBlankIsNoClearedPlan(t *testing.T) {
	for name, base := range map[string]json.RawMessage{"ticked before": fourTasks(t, tickPick(0, "2024-01-01")), "ticked apart": fourTasks(t)} {
		ops := []fields{}
		if name == "ticked apart" {
			ops = append(ops, tickPick(0, "2024-01-01"))
		}
		mac := deskWith(t, base, append(ops, planned("X", "B", "C", "D"))...)
		kindle := deskWith(t, base, append(ops, planned("", "B", "Y", "D"))...)
		for _, late := range []int64{100, 300} {
			got := mergeDesks(base, mac, kindle, at(200), at(late))
			expect(t, got.State, map[string]string{"tomorrow": `{"date":"2024-01-02","tasks":["X","B","Y","D"]}`})
			if len(got.Left) != 0 {
				t.Error(name, late, got.Left)
			}
		}
	}
}

func TestAFullParkedListKeepsTheTaskInTheNote(t *testing.T) {
	ops := []fields{planned("P", "Q", "R", "S")}
	for i := 0; i < maxCaptures; i++ {
		ops = append(ops, fields{"kind": encoded("AddCapture"), "value": encoded(capture{ID: fmt.Sprintf("%032x", i+1), Text: "Thought", At: 1})})
	}
	desk := deskWith(t, fourTasks(t, ops...), fields{"kind": encoded("NextDay"), "value": encoded("2024-01-02")})
	expect(t, desk, map[string]string{"tasks": `["P","Q","R","S"]`, "journal": `{"2024-01-01":"Unfinished: A\nUnfinished: B\nUnfinished: C\nUnfinished: D"}`})
}

func TestADeskOneDayAheadSyncs(t *testing.T) {
	now := deskNow()
	on := func(days int, trusted int64) json.RawMessage {
		return encoded(map[string]any{"day": now.AddDate(0, 0, days).Format(time.DateOnly), "lastTrustedMs": trusted})
	}
	for name, c := range map[string]struct {
		state json.RawMessage
		open  bool
	}{
		"today":              {on(0, now.UnixMilli()), true},
		"after a flight":     {on(1, now.UnixMilli()-1000), true},
		"the clock set back": {on(1, now.UnixMilli()+86400000), false},
		"two days ahead":     {on(2, 0), false},
	} {
		if err := ready(c.state); (err == nil) != c.open {
			t.Error(name, err)
		}
	}
}

// One device ticked, cleared or rewrote a priority in the evening, the other
// planned the next day, and one or both turned the day before they met.
func TestAPlanMadeApartCarriesWhatIsStillOpen(t *testing.T) {
	const today, next = "2024-01-01", "2024-01-02"
	base := deskWith(t, newDesk(mergeDay), setTask(0, "A", today), setTask(1, "B", today))
	for name, c := range map[string]struct {
		op   fields
		want string
	}{
		"ticked":   {tickPick(0, today), `["P","B","",""]`},
		"cleared":  {setTask(0, "", today), `["P","B","",""]`},
		"replaced": {setTask(0, "A2", today), `["P","A2","B",""]`},
	} {
		for rolls := 1; rolls < 4; rolls++ {
			x, y := deskWith(t, base, c.op), deskWith(t, base, planFor(next, "P"))
			if rolls&1 != 0 {
				x = deskWith(t, x, rollTo(next))
			}
			if rolls&2 != 0 {
				y = deskWith(t, y, rollTo(next))
			}
			a, b := edits{Ms: map[string]int64{"task0": 1}}, edits{Ms: map[string]int64{"tomorrow": 2, "task0": 2}}
			for _, got := range []merged{mergeDesks(base, x, y, a, b), mergeDesks(base, y, x, b, a)} {
				expect(t, got.State, map[string]string{"tasks": c.want})
				if len(got.Left) != 0 {
					t.Error(name, rolls, got.Left)
				}
			}
		}
	}
}

func TestAPickFollowsItsTaskIntoTheNewDay(t *testing.T) {
	raw := deskFrom(t, map[string]any{"day": daysAgo(1), "tasks": []string{"Read", "", "", ""}})
	a := openDesk(t, filepath.Join(t.TempDir(), "desk"), raw)
	a.connectors = newConnectors(a)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(1), Text: "Read", Index: 0}}
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
	calls := 0
	c.native = func(_, action, _ string) (nativeResult, error) {
		calls++
		return nativeResult{Access: "allowed"}, nil
	}
	edit(t, a, planFor(deskToday(), "Write"), rollTo(deskToday()))
	if err := c.deliver(); err != nil || calls != 0 || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Index != 1 {
		t.Fatal(err, calls, c.cfg.Picks)
	}
	if err := c.pick("a"); err == nil {
		t.Fatal("picked twice")
	}
	edit(t, a, tickPick(1, deskToday()))
	if err := c.deliver(); err != nil || calls != 1 || len(c.cfg.Picks) != 0 {
		t.Fatal(err, calls, c.cfg.Picks)
	}
}

func openThoughts(t *testing.T, state json.RawMessage) string {
	t.Helper()
	var rows []capture
	deskDecode(parts(t, state)["captures"], &rows)
	var open []string
	for _, row := range rows {
		if !row.Done {
			open = append(open, row.Text)
		}
	}
	return strings.Join(open, ",")
}

func TestOnlyOneDeviceChangedSoNothingElseMoves(t *testing.T) {
	const next = "2024-01-02"
	base := deskWith(t, newDesk(mergeDay), setTask(0, "A", "2024-01-01"), setTask(1, "B", "2024-01-01"), setTask(2, "C", "2024-01-01"), planned("P", "", "", ""))
	mac := deskWith(t, base, rollTo(next), setTask(1, "", next))
	for name, kindle := range map[string]json.RawMessage{"asleep": base, "awake": deskWith(t, base, rollTo(next))} {
		for _, got := range []merged{mergeDesks(base, mac, kindle, at(200), at(100)), mergeDesks(base, kindle, mac, at(100), at(200))} {
			expect(t, got.State, map[string]string{"tasks": `["P","","B","C"]`})
			if len(got.Left) != 0 {
				t.Error(name, got.Left)
			}
		}
	}
}

// The plan was made after they last met, so each device carried the open tasks
// into other places. The places on the device that was used count.
func TestAPlanMadeApartKeepsItsClearedPlace(t *testing.T) {
	const next = "2024-01-02"
	base := deskWith(t, newDesk(mergeDay), setTask(0, "A", "2024-01-01"), setTask(1, "B", "2024-01-01"), setTask(2, "C", "2024-01-01"))
	mac := deskWith(t, base, planned("P", "", "", ""), rollTo(next), setTask(1, "", next))
	for _, got := range []merged{mergeDesks(base, mac, base, at(200), at(100)), mergeDesks(base, base, mac, at(100), at(200))} {
		expect(t, got.State, map[string]string{"tasks": `["P","","B","C"]`})
	}
}

// Moved by hand on one device while the other only turned the day.
func TestAPlaceSomebodyChoseBeatsTheTurn(t *testing.T) {
	const next = "2024-01-02"
	base := deskWith(t, newDesk(mergeDay), setTask(0, "A", "2024-01-01"), setTask(1, "B", "2024-01-01"), planned("P", "", "", ""))
	mac := deskWith(t, base, rollTo(next), setTask(1, "", next), setTask(2, "", next), setTask(3, "B", next))
	kindle := deskWith(t, base, rollTo(next))
	for _, got := range []merged{mergeDesks(base, mac, kindle, at(200), at(100)), mergeDesks(base, kindle, mac, at(100), at(200))} {
		expect(t, got.State, map[string]string{"tasks": `["P","","","B"]`})
	}
}

func TestFinishedWorkStaysFinished(t *testing.T) {
	const today, next = "2024-01-01", "2024-01-02"
	both := func(base, x, y json.RawMessage, look func(merged)) {
		look(mergeDesks(base, x, y, at(200), at(100)))
		look(mergeDesks(base, y, x, at(100), at(200)))
	}
	t.Run("written over and ticked", func(t *testing.T) {
		base := deskWith(t, newDesk(mergeDay), setTask(0, "A", today))
		kindle := deskWith(t, base, rollTo(next), setTask(0, "A2", next), tickPick(0, next))
		mac := deskWith(t, base, planFor(next, "P"), rollTo(next))
		both(base, mac, kindle, func(got merged) {
			expect(t, got.State, map[string]string{"tasks": `["P","A2","",""]`, "done": `[false,true,false,false]`})
		})
	})
	t.Run("ticked here and parked there", func(t *testing.T) {
		base := fourTasks(t, tickPick(0, today), tickPick(1, today), setTask(2, "", today), planned("P0", "P1", "", "P3"))
		mac := deskWith(t, base, planned("P0", "P1", "P2", "P3"), rollTo(next))
		if got := openThoughts(t, mac); got != "D" {
			t.Fatal("the Mac did not park it:", got)
		}
		for _, kindle := range []json.RawMessage{
			deskWith(t, base, tickPick(3, today)),
			deskWith(t, base, tickPick(3, today), rollTo(next)),
			deskWith(t, base, rollTo(next), tickPick(2, next)),
		} {
			both(base, mac, kindle, func(got merged) {
				if rows := openThoughts(t, got.State); rows != "" || len(got.Left) != 0 {
					t.Error("came back:", rows, got.Left)
				}
			})
		}
	})
	t.Run("ticked with no place left", func(t *testing.T) {
		base := fourTasks(t)
		kindle := deskWith(t, base, rollTo(next), tickPick(0, next))
		mac := deskWith(t, base, planned("P0", "P1", "P2", "P3"), rollTo(next))
		both(base, mac, kindle, func(got merged) {
			for _, row := range got.Left {
				if row.Text == "A" {
					t.Error("finished work is offered again", got.Left)
				}
			}
		})
	})
}

func TestTwoStepsForAMovedTaskAreBothKept(t *testing.T) {
	const next = "2024-01-02"
	step := func(i int, text string) fields {
		return fields{"kind": encoded("SetNext"), "index": encoded(i), "day": encoded(next), "task": encoded("B"), "value": encoded(text)}
	}
	base := fourTasks(t, planned("P", "", "", ""))
	mac := deskWith(t, base, rollTo(next), step(2, "Open the book"))
	kindle := deskWith(t, base, tickPick(0, "2024-01-01"), rollTo(next), step(1, "Find a pen"))
	for _, got := range []merged{mergeDesks(base, mac, kindle, at(200), at(100)), mergeDesks(base, kindle, mac, at(100), at(200))} {
		all := string(encoded(got.Left)) + string(got.State)
		if !strings.Contains(all, "Open the book") || !strings.Contains(string(encoded(got.Left)), `"step"`) || !strings.Contains(all, "Find a pen") {
			t.Error("a step disappeared", got.Left)
		}
	}
}

func TestAFullNoteMovesOnToTheNewDay(t *testing.T) {
	ops := []fields{planned("P", "Q", "R", "S"), {"kind": encoded("SaveNote"), "name": encoded("2024-01-01"), "value": encoded(strings.Repeat("a", 1495))}}
	for i := 0; i < maxCaptures; i++ {
		ops = append(ops, fields{"kind": encoded("AddCapture"), "value": encoded(capture{ID: fmt.Sprintf("%032x", i+1), Text: "Thought", At: 1})})
	}
	desk := deskWith(t, fourTasks(t, ops...), rollTo("2024-01-02"))
	var journal map[string]string
	deskDecode(parts(t, desk)["journal"], &journal)
	if journal["2024-01-02"] != "Unfinished: A\nUnfinished: B\nUnfinished: C\nUnfinished: D" {
		t.Error("the tasks are gone", journal["2024-01-02"])
	}
}

// pickDesk is a desk with one connected list and what it was asked to finish.
func pickDesk(t *testing.T, id string, state map[string]any, picks ...taskPick) (*app, *connector, *[]string) {
	t.Helper()
	a := openDesk(t, filepath.Join(t.TempDir(), "desk"), deskFrom(t, state))
	a.connectors = newConnectors(a)
	c := a.connectors.byID(id)
	c.cfg.Enabled, c.cfg.Picks = true, picks
	for _, p := range picks {
		c.view.Items = append(c.view.Items, connectChoice{ID: p.ID, Name: p.Text})
	}
	finished := &[]string{}
	c.native = func(_, action, value string) (nativeResult, error) {
		*finished = append(*finished, value)
		return nativeResult{Access: "allowed"}, nil
	}
	return a, c, finished
}

func TestAPickFollowsALaterMoveOnTheSameDay(t *testing.T) {
	a, c, finished := pickDesk(t, "reminders", map[string]any{"day": deskToday(), "tasks": []string{"P", "A", "Read", ""}},
		taskPick{ID: "a", Day: deskToday(), Text: "Read", Index: 2})
	// Yesterday the same words were ticked there, before this pick was made.
	if err := a.rememberTicks("ticks.json", []string{tickID(daysAgo(1), 2, "Read")}); err != nil {
		t.Fatal(err)
	}
	edit(t, a, setTask(1, "Read", deskToday()), setTask(2, "", deskToday()))
	if err := c.deliver(); err != nil || len(*finished) != 0 || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Index != 1 {
		t.Fatal("the pick stayed behind", err, *finished, c.cfg.Picks)
	}
	edit(t, a, tickPick(1, deskToday()))
	if err := c.deliver(); err != nil || len(*finished) != 1 {
		t.Fatal("the tick was not sent", err, *finished)
	}
}

func TestAnOldPickIgnoresTheSameWordsTypedLater(t *testing.T) {
	a, c, finished := pickDesk(t, "reminders", map[string]any{"day": deskToday(), "tasks": []string{"P", "", "", ""}},
		taskPick{ID: "a", Day: daysAgo(8), Text: "Bins", Index: 1})
	c.deliver()
	edit(t, a, setTask(3, "Bins", deskToday()), tickPick(3, deskToday()))
	if err := c.deliver(); err != nil || len(*finished) != 0 {
		t.Fatal("an old reminder was completed", err, *finished)
	}
}

func TestAPickWaitsWhileItsTaskIsParked(t *testing.T) {
	a, c, finished := pickDesk(t, "reminders", map[string]any{"day": deskToday(), "tasks": []string{"P", "", "", ""},
		"captures": []capture{{ID: strings.Repeat("a", 32), Text: "Read · Next: Open the book", At: 1}}},
		taskPick{ID: "a", Day: daysAgo(1), Text: "Read", Index: 1})
	c.deliver()
	edit(t, a, setTask(2, "Read", deskToday()), tickPick(2, deskToday()))
	if err := c.deliver(); err != nil || len(*finished) != 1 {
		t.Fatal("the tick was not sent", err, *finished)
	}
}

func TestAPickLeavesAnotherSourcesTaskAlone(t *testing.T) {
	a, c, finished := pickDesk(t, "reminders", map[string]any{"day": deskToday(), "tasks": []string{"", "", "", "Bins"}},
		taskPick{ID: "a", Day: daysAgo(1), Text: "Bins", Index: 1})
	other := a.connectors.byID("todoist")
	other.cfg.Picks = []taskPick{{ID: "b", Day: deskToday(), Text: "Bins", Index: 3}}
	other.publish()
	edit(t, a, tickPick(3, deskToday()))
	if err := c.deliver(); err != nil || len(*finished) != 0 {
		t.Fatal("two reminders for one tick", err, *finished)
	}
}

func TestALateTickCountsFromAnotherPlace(t *testing.T) {
	for name, want := range map[string]int{"one pick": 1, "two picks with the same words": 0} {
		picks := []taskPick{{ID: "a", Day: daysAgo(1), Text: "Read", Index: 2}}
		if want == 0 {
			picks = append(picks, taskPick{ID: "b", Day: daysAgo(1), Text: "Read", Index: 3})
		}
		a, c, finished := pickDesk(t, "reminders", map[string]any{"day": deskToday(), "tasks": []string{"P", "", "", ""}}, picks...)
		if err := a.rememberTicks("reader-ticks.json", []string{tickID(daysAgo(1), 1, "Read")}); err != nil {
			t.Fatal(err)
		}
		if err := c.deliver(); err != nil || len(*finished) != want {
			t.Error(name, err, *finished)
		}
	}
}

// Each device planned another task over D before the day turned. Ticking the
// plan finishes the plan. D is still open.
func TestTickingAPlanDoesNotFinishTheTaskItReplaced(t *testing.T) {
	turn := fields{"kind": encoded("NextDay"), "value": encoded("2024-01-02")}
	for place := range 4 {
		plan := func(text string) fields {
			tasks := make([]string, 4)
			tasks[place] = text
			return planned(tasks...)
		}
		base := fourTasks(t)
		mac := deskWith(t, base, plan("M"), turn)
		kindle := deskWith(t, base, plan("K"), turn, tickPick(place, "2024-01-02"))
		for _, got := range []merged{mergeDesks(base, mac, kindle, at(200), at(100)), mergeDesks(base, kindle, mac, at(100), at(200))} {
			names, _ := tasksOf(parts(t, got.State))
			var rows []capture
			deskDecode(parts(t, got.State)["captures"], &rows)
			for _, text := range []string{"A", "B", "C", "D"} {
				open := false
				for _, name := range names {
					open = open || name == text
				}
				for _, row := range rows {
					open = open || row.Text == text && !row.Done
				}
				for _, row := range got.Left {
					open = open || row.Text == text
				}
				if !open {
					t.Error("place", place, text, "is gone", names, rows, got.Left)
				}
			}
			for _, row := range got.Left {
				if row.Text == "K" {
					t.Error("place", place, "finished work is offered again", got.Left)
				}
			}
		}
	}
}
