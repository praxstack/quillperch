package main

import (
	"io"
	"slices"
	"strings"
	"time"
)

func cmdFocus(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if len(pos) != 1 || pos[0] != "5" {
		return nil, usage("Use pixel focus 5 to start five minutes of focus.")
	}
	rev, err := x.startTimer(5, false, false, false)
	if err != nil {
		return nil, err
	}
	return x.timerNow(rev)
}

func cmdPark(x *tool, pos []string, _ map[string]string) (*answer, error) {
	words := strings.Join(pos, " ")
	if words == "-" && !x.agent {
		data, err := io.ReadAll(io.LimitReader(x.in, 4097))
		if err != nil || len(data) > 4096 {
			return nil, usage("Give one short line to save.")
		}
		words = string(data)
	}
	value, err := text("thought", words, 280, false)
	if err != nil {
		return nil, err
	}
	row := map[string]any{"id": newID(), "text": value, "at": x.now().UnixMilli(), "done": false}
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		if len(d.Captures) >= 100 && !slices.ContainsFunc(d.Captures, func(row struct{ Done bool }) bool { return row.Done }) {
			return nil, false, refused("Your list is full. Tick some off first.", "")
		}
		return []op{{"kind": "AddCapture", "value": row}}, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Thought saved.", map[string]any{"capture": row}), nil
}

func cmdNext(x *tool, pos []string, _ map[string]string) (*answer, error) {
	index, err := taskNumber(pos, "next <1-4> <text>")
	if err != nil {
		return nil, err
	}
	value, err := text("next step", strings.Join(pos[1:], " "), 80, false)
	if err != nil {
		return nil, err
	}
	var task string
	var before nextStep
	rev, err := x.editToday(func(d *desk, today string) ([]op, error) {
		if d.Tasks[index] == "" {
			return nil, refused("That priority is empty.", "Write a priority first.")
		}
		step := d.steps()[index]
		if task != "" && (task != d.Tasks[index] || step != before) {
			return nil, refused("That priority changed.", "Check it with pixel task list.")
		}
		task, before = d.Tasks[index], step
		return []op{{"kind": "SetNext", "day": today, "index": index, "task": task, "value": value}}, nil
	})
	if err != nil {
		return nil, err
	}
	return x.tasksNow(rev)
}

type nextStep struct{ Task, Text string }

func (d *desk) steps() [4]nextStep {
	return [4]nextStep{d.Step0, d.Step1, d.Step2, d.Step3}
}
