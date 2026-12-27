package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

func taskRows(d *desk) ([]map[string]any, string) {
	rows, b := []map[string]any{}, strings.Builder{}
	for i, t := range d.Tasks {
		rows = append(rows, map[string]any{"number": i + 1, "text": t, "done": t != "" && d.done(i)})
		mark, name := " ", oneLine(t)
		if t == "" {
			name = "(empty)"
		} else if d.done(i) {
			mark = "x"
		}
		fmt.Fprintf(&b, "  %d [%s] %s\n", i+1, mark, name)
		if step := d.steps()[i]; step.Task == t && step.Text != "" {
			rows[i]["next"] = step.Text
			fmt.Fprintf(&b, "    Next step: %s\n", oneLine(step.Text))
		}
	}
	return rows, b.String()
}

func taskNumber(pos []string, form string) (int, error) {
	if len(pos) == 0 {
		return 0, usage("Use: pixel " + form)
	}
	n, err := strconv.Atoi(pos[0])
	if err != nil || n < 1 || n > 4 {
		return 0, usage("The priority number must be 1, 2, 3 or 4.")
	}
	return n - 1, nil
}

func (x *tool) tasksNow(rev revision) (*answer, error) {
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	rows, text := taskRows(d)
	return saved(max(rev, d.Revision), text, map[string]any{"day": d.Day, "tasks": rows}), nil
}

func cmdTaskList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "task list"); err != nil {
		return nil, err
	}
	return x.tasksNow(0)
}

// turn shows the slots of a later day the way the desk will fill them: the plan
// first, then what was left unfinished in the empty places.
func (d *desk) turn(today string) {
	due := d.Tomorrow != nil && d.Tomorrow.Date <= today
	var next [4]string
	if due {
		copy(next[:], d.Tomorrow.Tasks[:])
	}
	for i, task := range d.Tasks {
		if strings.TrimSpace(task) == "" || d.done(i) {
			continue
		}
		if !due {
			next[i] = task
		} else if free := slices.Index(next[:], ""); free >= 0 && !slices.Contains(next[:], task) {
			next[free] = task
		}
	}
	copy(d.Tasks[:], next[:])
	d.Done = nil
	if due {
		d.Tomorrow = nil
	}
}

// editToday settles the day first. After midnight the slots belong to the new
// day, so edit sees them as they will be, not as they were yesterday.
func (x *tool) editToday(edit func(d *desk, today string) ([]op, error)) (revision, error) {
	return x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		ops, _, err := settle(d, now)
		if err != nil {
			return nil, false, err
		}
		today := d.today(now)
		if d.Day != today {
			d.turn(today)
		}
		more, err := edit(d, today)
		return append(ops, more...), false, err
	})
}

func setDone(index int, today string, value bool) op {
	return op{"kind": "SetDone", "index": index, "day": today, "value": value}
}

func cmdTaskSet(x *tool, pos []string, _ map[string]string) (*answer, error) {
	index, err := taskNumber(pos, "task set <1-4> <text>")
	if err != nil {
		return nil, err
	}
	value, err := text("priority", strings.Join(pos[1:], " "), 56, false)
	if err != nil {
		return nil, err
	}
	rev, err := x.editToday(func(d *desk, today string) ([]op, error) {
		ops := []op{{"kind": "SetPriority", "index": index, "day": today, "value": value}}
		if d.done(index) && d.Tasks[index] != value {
			ops = append(ops, setDone(index, today, false))
		}
		return ops, nil
	})
	if err != nil {
		return nil, err
	}
	return x.tasksNow(rev)
}

func taskDone(value bool) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, _ map[string]string) (*answer, error) {
		form := "task undone <1-4>"
		if value {
			form = "task done <1-4>"
		}
		index, err := taskNumber(pos, form)
		if err == nil {
			err = count(pos, 1, 1, form)
		}
		if err != nil {
			return nil, err
		}
		rev, err := x.editToday(func(d *desk, today string) ([]op, error) {
			if d.Tasks[index] == "" {
				return nil, refused(fmt.Sprintf("Priority %d is empty today.", index+1), "Write it with: pixel task set")
			}
			return []op{setDone(index, today, value)}, nil
		})
		if err != nil {
			return nil, err
		}
		return x.tasksNow(rev)
	}
}

func cmdTaskClear(x *tool, pos []string, _ map[string]string) (*answer, error) {
	index, err := taskNumber(pos, "task clear <1-4>")
	if err == nil {
		err = count(pos, 1, 1, "task clear <1-4>")
	}
	if err != nil {
		return nil, err
	}
	rev, err := x.editToday(func(d *desk, today string) ([]op, error) {
		return []op{{"kind": "SetPriority", "index": index, "day": today, "value": ""}, setDone(index, today, false)}, nil
	})
	if err != nil {
		return nil, err
	}
	return x.tasksNow(rev)
}

func cmdPlanShow(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "plan show"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	if d.Tomorrow == nil {
		return saved(d.Revision, "Nothing is planned.", map[string]any{"plan": nil}), nil
	}
	return saved(d.Revision, planText(d.Tomorrow), map[string]any{"plan": d.Tomorrow}), nil
}

func planText(p *plan) string {
	var b strings.Builder
	b.WriteString("Plan for " + p.Date + "\n")
	for i, t := range p.Tasks {
		if t != "" {
			fmt.Fprintf(&b, "  %d %s\n", i+1, oneLine(t))
		}
	}
	return b.String()
}

func cmdPlanSet(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 4, "plan set <text> [<text> ...], with each priority in quotes, up to four"); err != nil {
		return nil, err
	}
	p := plan{Tasks: []string{"", "", "", ""}}
	for i, t := range pos {
		var err error
		if p.Tasks[i], err = text("priority", t, 56, false); err != nil {
			return nil, err
		}
	}
	// Start the new day first. Otherwise a plan made for today would be lost.
	rev, err := x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		ops, _, err := settle(d, now)
		if day, err := time.Parse(dateLayout, d.today(now)); err == nil {
			p.Date = day.AddDate(0, 0, 1).Format(dateLayout)
		}
		return append(ops, op{"kind": "PlanTomorrow", "value": p}), false, err
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, planText(&p), map[string]any{"plan": p}), nil
}
