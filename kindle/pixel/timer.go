package main

import (
	"fmt"
	"strconv"
	"time"
)

func timerView(d *desk, now time.Time) (map[string]any, string) {
	state, left := timerState(d, now), secondsLeft(d, now)
	kind := "focus"
	if d.Rest {
		kind = "break"
	}
	v := map[string]any{"state": state, "minutes": d.Duration, "secondsLeft": left, "kind": kind, "sessionsToday": d.Count}
	line := fmt.Sprintf("Timer: %s, %d min %s", state, d.Duration, kind)
	if state == "running" || state == "paused" {
		line += fmt.Sprintf(", %d:%02d left", left/60, left%60)
	}
	if state == "running" {
		v["endsAt"] = time.UnixMilli(d.End).In(now.Location()).Format(time.RFC3339)
	}
	return v, line + "\n"
}

func (x *tool) timerNow(rev revision) (*answer, error) {
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	v, text := timerView(d, d.at(x.now()))
	return saved(max(rev, d.Revision), text, map[string]any{"timer": v}), nil
}

func timerCommand(run func(*tool) (revision, error)) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, _ map[string]string) (*answer, error) {
		if len(pos) != 0 {
			return nil, usage("That timer command takes no value.")
		}
		rev, err := run(x)
		if err != nil {
			return nil, err
		}
		return x.timerNow(rev)
	}
}

func cmdTimerStart(x *tool, pos []string, opt map[string]string) (*answer, error) {
	minutes := int64(0)
	if len(pos) > 0 {
		n, err := strconv.ParseInt(pos[0], 10, 64)
		if err != nil || len(pos) > 1 || n < 1 || n > 600 || strconv.FormatInt(n, 10) != pos[0] {
			return nil, usage("The timer runs for 1 to 600 minutes. 5 is a break, and so is any length with --rest.")
		}
		minutes = n
	}
	_, rest := opt["rest"]
	if rest && minutes == 0 {
		return nil, usage("Give a length with --rest.")
	}
	_, force := opt["force"]
	rev, err := x.startTimer(minutes, rest || minutes == 5, force, false)
	if err != nil {
		return nil, err
	}
	return x.timerNow(rev)
}
