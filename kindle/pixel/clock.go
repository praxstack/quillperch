package main

import (
	"time"
)

const dateLayout = "2006-01-02"

// settle returns the edits the page would make on its next tick: start the new
// day, then finish a timer whose deadline has passed. The app checks both
// against its own clock. The order matters. A session that ended yesterday
// earns yesterday's minutes and must not count towards today.
func settle(d *desk, now time.Time) ([]op, bool, error) {
	if err := trustClock(d, now); err != nil {
		return nil, false, err
	}
	var ops []op
	today := d.today(now)
	if d.Day != today {
		ops = append(ops, op{"kind": "NextDay", "value": today})
	}
	if d.End == 0 || d.End > now.UnixMilli() {
		return ops, false, nil
	}
	credit := ""
	if !d.Rest && d.Follow == nil {
		credit = time.UnixMilli(d.End).In(now.Location()).Format(dateLayout)
	}
	return append(ops, sample(now), op{"kind": "Finish", "day": credit, "end": 0, "left": 0,
		"duration": d.Duration, "rest": d.Rest, "localSelected": false}), true, nil
}

// These are the page's own reasons to stop and ask (guard.js). Only a person
// can confirm a date, so the tool never sends HoldClock.
func trustClock(d *desk, now time.Time) error {
	today := now.Format(dateLayout)
	saved, err := time.Parse(dateLayout, d.Day)
	if err != nil {
		return internal("The saved day cannot be read.")
	}
	current, _ := time.Parse(dateLayout, today)
	stamp := now.UnixMilli()
	switch {
	case d.ClockHold:
		return clockProblem("The desk is waiting for a clock check.")
	case d.today(now) < d.Day:
		return clockProblem("The desk is on " + d.Day + " but this Mac says " + today + ".")
	case current.Sub(saved) > 24*time.Hour:
		return clockProblem("The desk was last used on " + d.Day + " and today is " + today + ".")
	case stamp < d.Trusted-60000, d.End != 0 && d.End-stamp > d.Duration*60000+60000:
		return clockProblem("This Mac's clock is behind the last saved time.")
	}
	return nil
}

// today is the day the desk counts in. A flight west can leave it one day ahead
// of the clock, and it stays there until the clock arrives.
func (d *desk) today(now time.Time) string {
	if next := now.AddDate(0, 0, 1).Format(dateLayout); d.Day == next && now.UnixMilli() >= d.Trusted-60000 {
		return next
	}
	return now.Format(dateLayout)
}

func sample(now time.Time) op { return op{"kind": "SampleClock", "value": now.UnixMilli()} }

func secondsLeft(d *desk, now time.Time) int64 {
	if d.End == 0 {
		return d.Left
	}
	return max(0, min(d.Left, (d.End-now.UnixMilli()+999)/1000))
}

func timerOp(kind string, end, left, duration int64, rest bool) op {
	return op{"kind": kind, "day": "", "end": end, "left": left, "duration": duration, "rest": rest, "localSelected": true}
}

func timerState(d *desk, now time.Time) string {
	switch {
	case d.End != 0 && secondsLeft(d, now) == 0, d.End == 0 && d.Left == 0:
		return "finished"
	case d.End != 0:
		return "running"
	case d.Left < d.Duration*60:
		return "paused"
	}
	return "ready"
}

// startTimer takes up to three saves. The app allows one timer step per batch
// and starts only what is already selected: finish, reset, then start.
// minutes 0 continues the selected timer, as the button on the desk does.
func (x *tool) startTimer(minutes int64, rest, force, resume bool) (revision, error) {
	return x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		ops, finished, err := settle(d, now)
		if err != nil || finished {
			return ops, true, err
		}
		if d.End != 0 {
			if minutes == 0 {
				return ops, false, nil
			}
			if !force {
				return nil, false, refused("A "+itoa(d.Duration)+" minute timer is already running.", "Add --force to replace it. Its minutes so far are not counted.")
			}
		}
		if resume && d.Left == 0 {
			return nil, false, refused("There is no paused timer.", "Start one with: pixel timer start 25")
		}
		want := minutes
		if want == 0 && d.Left == 0 {
			want = d.Duration
			if d.Rest {
				want = 25
			}
			rest = false
		}
		ops = append(ops, sample(now))
		if want != 0 && (d.End != 0 || d.Duration != want || d.Rest != rest || d.Left != want*60 || d.Follow != nil) {
			return append(ops, timerOp("Reset", 0, want*60, want, rest)), true, nil
		}
		return append(ops, timerOp("Start", now.UnixMilli()+d.Left*1000, d.Left, d.Duration, d.Rest)), false, nil
	})
}

func (x *tool) pauseTimer() (revision, error) {
	return x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		ops, finished, err := settle(d, now)
		if err != nil || finished || d.End == 0 {
			return ops, false, err
		}
		return append(ops, sample(now), timerOp("Pause", 0, max(1, secondsLeft(d, now)), d.Duration, d.Rest)), false, nil
	})
}

func (x *tool) resetTimer() (revision, error) {
	return x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		ops, finished, err := settle(d, now)
		if err != nil || finished {
			return ops, true, err
		}
		if d.End == 0 && d.Left == d.Duration*60 {
			return ops, false, nil
		}
		return append(ops, sample(now), timerOp("Reset", 0, d.Duration*60, d.Duration, d.Rest)), false, nil
	})
}
