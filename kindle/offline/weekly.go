package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// The desk clears its ticks at midnight. While the weekly note is on, keep the
// words of this week's and last week's priorities beside the notes settings.
type weekDay struct{ Tasks, Done []string }

func mondayOf(now time.Time) time.Time {
	// Noon stays on the same date when the clocks change.
	return time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7, 12, 0, 0, 0, now.Location())
}

func weekName(monday time.Time) string {
	year, week := monday.ISOWeek()
	return fmt.Sprintf("%04d-W%02d", year, week)
}

func weekPath(monday time.Time) string { return "Pixel/Weekly/" + weekName(monday) + ".md" }

// noteDone records what the desk shows for its day. A finished priority that
// made room for another one stays finished. One that is still there but no
// longer ticked does not.
func (l *noteLink) noteDone(s fields) {
	day, _ := deskString(s["day"])
	tasks, done := tasksOf(s)
	d := l.Days[day]
	finished := slices.DeleteFunc(slices.Clone(d.Done), func(text string) bool { return slices.Contains(tasks, text) })
	for i, text := range tasks {
		if done[i] && strings.TrimSpace(text) != "" && !slices.Contains(finished, text) {
			finished = append(finished, text)
		}
	}
	if l.Days == nil {
		l.Days = map[string]weekDay{}
	}
	l.Days[day] = weekDay{slices.Clone(tasks), finished}
}

// noteLate adds ticks that reached this Mac after their day had ended.
func (l *noteLink) noteLate(today string, ids []string) {
	for day, d := range l.Days {
		if day >= today {
			continue
		}
		for i, text := range d.Tasks {
			if text != "" && !slices.Contains(d.Done, text) && slices.Contains(ids, tickID(day, i, text)) {
				d.Done = append(d.Done, text)
			}
		}
		l.Days[day] = d
	}
}

// startWeeks fills in what the folder already says when the weekly note is
// switched on. Last week is only touched if the desk wrote a note for it.
func (l *noteLink) startWeeks(v noteFiles, now time.Time) {
	this := mondayOf(now)
	last := this.AddDate(0, 0, -7)
	l.WeeksFrom = this.Format(time.DateOnly)
	if l.readWeek(v, last) {
		l.WeeksFrom = last.Format(time.DateOnly)
	}
	l.readWeek(v, this)
	l.startWeek(v, now)
}

// readWeek takes finished priorities back from a weekly note nobody changed.
func (l *noteLink) readWeek(v noteFiles, monday time.Time) bool {
	file, err := v.read(weekPath(monday), noteSize)
	if err != nil || !file.exists {
		return false
	}
	_, block, _, err := splitDaily(file.text)
	text, _, sealed := strings.Cut(block, weekMark)
	if err != nil || !sealed || block != sealWeek(text) {
		return false
	}
	day := ""
	for _, line := range strings.Split(text, "\n") {
		for i := 0; i < 7; i++ {
			at := monday.AddDate(0, 0, i)
			if name := at.Format("Monday 2 January"); line == name || strings.HasPrefix(line, name+", ") {
				day = at.Format(time.DateOnly)
			}
		}
		if done, ok := strings.CutPrefix(line, "- "); ok && day != "" {
			l.finished(day, done)
		}
	}
	return true
}

func (l *noteLink) finished(day, text string) {
	d := l.Days[day]
	if strings.TrimSpace(text) == "" || slices.Contains(d.Done, text) {
		return
	}
	d.Done = append(d.Done, text)
	if l.Days == nil {
		l.Days = map[string]weekDay{}
	}
	l.Days[day] = d
}

// startWeek takes the earlier days of this week from the daily notes, so the
// first weekly note is not missing them. A note that cannot be read is left out.
func (l *noteLink) startWeek(v noteFiles, now time.Time) {
	today := now.Format(time.DateOnly)
	for at := mondayOf(now); at.Format(time.DateOnly) < today; at = at.AddDate(0, 0, 1) {
		day := at.Format(time.DateOnly)
		file, err := v.read(l.dailyPath(at), noteSize)
		if err != nil || !file.exists {
			continue
		}
		_, block, _, err := splitDaily(file.text)
		lines := strings.SplitN(strings.ReplaceAll(block, "\r\n", "\n"), "\n", 7)
		if err != nil || len(lines) != 7 || lines[1] != day {
			continue
		}
		for _, line := range lines[2:6] {
			text, ticked := strings.CutPrefix(line, "- [x] ")
			if !ticked {
				text, ticked = strings.CutPrefix(line, "- [X] ")
			}
			if ticked {
				l.finished(day, text)
			}
		}
	}
}

// weekText says only what was done. A day with nothing to say is not mentioned,
// and a week with nothing to say has no text at all.
func weekText(monday time.Time, today string, days map[string]weekDay, history map[string]int) string {
	var body strings.Builder
	total := 0
	for i := 0; i < 7; i++ {
		at := monday.AddDate(0, 0, i)
		day := at.Format(time.DateOnly)
		done, minutes := days[day].Done, history[day]
		if day > today || len(done) == 0 && minutes == 0 {
			continue
		}
		total += minutes
		body.WriteString("\n" + at.Format("Monday 2 January"))
		if minutes > 0 {
			body.WriteString(", " + spent(minutes) + " of focus")
		}
		body.WriteByte('\n')
		for _, text := range done {
			body.WriteString("- " + lineBreaks.ReplaceAllString(text, " ") + "\n")
		}
	}
	if body.Len() == 0 {
		return ""
	}
	sunday, first := monday.AddDate(0, 0, 6), "2 January"
	if sunday.Year() != monday.Year() {
		first = "2 January 2006"
	}
	_, week := monday.ISOWeek()
	text := fmt.Sprintf("\nWeek %d, %s to %s\n", week, monday.Format(first), sunday.Format("2 January 2006"))
	if total > 0 {
		text += "Focus: " + spent(total) + "\n"
	}
	return text + body.String()
}

func spent(minutes int) string {
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d h", minutes/60)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}

// weekly writes this week's note and finishes last week's.
func (a *app) weekly(w ownNotes, now time.Time) error {
	link := w.link
	if !link.Weekly {
		return nil
	}
	r, err := a.current()
	if err != nil {
		return err
	}
	var s fields
	deskDecode(r.State, &s)
	if early(s) || string(s["clockHold"]) == "true" {
		return nil // The daily note already asks for the date check.
	}
	link.noteDone(s)
	today, this := now.Format(time.DateOnly), mondayOf(now)
	link.noteLate(today, append(a.savedTicks("ticks.json"), a.savedTicks("reader-ticks.json")...))
	last := this.AddDate(0, 0, -7)
	// Days before last week are forgotten below. If the clock's zone then moves
	// back, their note must not be written again without them.
	link.WeeksFrom = max(link.WeeksFrom, last.Format(time.DateOnly))
	for day := range link.Days {
		if day < last.Format(time.DateOnly) {
			delete(link.Days, day)
		}
	}
	for name := range link.Weeks {
		if name != weekName(this) && name != weekName(last) {
			delete(link.Weeks, name)
		}
	}
	history := map[string]int{}
	deskDecode(s["history"], &history)
	for _, monday := range []time.Time{last, this} {
		if monday.Format(time.DateOnly) < link.WeeksFrom {
			continue
		}
		// A note that cannot be written must not hold up the other week.
		if e := w.week(monday, weekText(monday, today, link.Days, history)); e != nil {
			err = e
		}
	}
	return err
}

// A weekly block ends with a digest of its own words. If they no longer match,
// a person changed them, whatever this Mac still remembers.
const weekMark = "<!-- pixel:week:"

func sealWeek(text string) string {
	return text + weekMark + fingerprint([]byte(text)) + " -->\n"
}

func (w ownNotes) week(monday time.Time, text string) error {
	if dailyMarker.MatchString(text) || strings.Contains(text, "pixel:start") || strings.Contains(text, "pixel:end") {
		return errBlock
	}
	// The only finished priority can be unticked after it was written down.
	nothing := text == ""
	if nothing {
		text = "\n"
	}
	name, next := weekName(monday), sealWeek(text)
	digest := fingerprint([]byte(next))
	if w.link.Weeks[name] == digest {
		return nil
	}
	theirs := false
	err := w.write(weekPath(monday), func(old string) (string, error) {
		prefix, block, suffix, err := splitDaily(old)
		own, _, _ := strings.Cut(block, weekMark)
		// A person who changed or removed this part keeps it that way.
		theirs = err != nil || block == "" && w.link.Weeks[name] != "" || block != "" && block != sealWeek(own)
		if nothing && block == "" {
			theirs = true // An empty week starts no note.
		}
		if theirs {
			return old, nil
		}
		return prefix + blockStart + next + blockEnd + suffix, nil
	})
	if err == nil && !theirs {
		if w.link.Weeks == nil {
			w.link.Weeks = map[string]string{}
		}
		w.link.Weeks[name] = digest
	}
	return err
}
