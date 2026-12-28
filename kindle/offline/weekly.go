package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// The desk clears its ticks at midnight. While the weekly note is on, keep the
// words of this week's and last week's priorities beside the notes settings.
type weekDay struct{ Tasks, Done []string }

// replacedPriorities holds finished priorities that left the desk since the
// last pass over the notes, which only sees the desk every ten seconds.
type replacedPriorities struct {
	mu     sync.Mutex
	folder string // the one with a weekly note, or empty
	list   []replacedPriority
}

// A priority with a tick is only finished if that tick was saved with its day.
// One that is open again takes back what an earlier pass wrote down.
type replacedPriority struct {
	day, text, tick string
	reopened        bool
}

// note compares the desk before and after a save. The edits of that save, where
// known, show a tick that was taken back just before midnight.
func (p *replacedPriorities) note(before, after json.RawMessage, ops ...fields) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.folder == "" {
		return
	}
	var old, now fields
	if !deskDecode(before, &old) || !deskDecode(after, &now) {
		return
	}
	day, _ := deskString(old["day"])
	today, _ := deskString(now["day"])
	oldTasks, oldDone := tasksOf(old)
	tasks, done := tasksOf(now)
	// Back on the desk without a tick means that it was not finished after all.
	open := func(text string) bool {
		i := slices.Index(tasks, text)
		return i >= 0 && !done[i]
	}
	p.list = slices.DeleteFunc(p.list, func(e replacedPriority) bool { return e.day == today && !e.reopened && open(e.text) })
	for i, text := range tasks {
		at := slices.Index(oldTasks, text)
		e := replacedPriority{day: day, text: text, reopened: true}
		if day == today && at >= 0 && oldDone[at] && !done[i] && text != "" && len(p.list) < 256 && !slices.Contains(p.list, e) {
			p.list = append(p.list, e)
		}
	}
	undone := map[int]bool{}
	for _, op := range ops {
		var i int
		if deskEnum(op["kind"], "SetDone") && deskDecode(op["index"], &i) {
			undone[i] = string(op["value"]) == "false"
		}
	}
	for i, text := range oldTasks {
		// Still ticked in its place means that only its words were corrected.
		if oldDone[i] && len(p.list) < 256 && (day != today && !undone[i] || day == today && !done[i] && !open(text)) {
			e := replacedPriority{day: day, text: text}
			if day != today && open(text) {
				// Either planned again, or unticked on the other device.
				e.tick = tickID(day, i, text)
			}
			p.list = append(p.list, e)
		}
	}
}

// follow keeps the words for one folder. They never reach another one.
func (p *replacedPriorities) follow(folder string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.folder != folder {
		p.folder, p.list = folder, nil
	}
}

func (p *replacedPriorities) waiting() []replacedPriority {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.list)
}

func (p *replacedPriorities) saved(list []replacedPriority) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = slices.DeleteFunc(p.list, func(e replacedPriority) bool { return slices.Contains(list, e) })
}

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
	finished := slices.DeleteFunc(slices.Clone(d.Done), func(text string) bool {
		at := slices.Index(d.Tasks, text)
		return slices.Contains(tasks, text) || at >= 0 && at < len(done) && done[at] // corrected words
	})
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
// switched on. Last week is only touched if the desk wrote a note for it. If
// this week's is there but cannot be read now, the next write would lose its words.
func (l *noteLink) startWeeks(v noteFiles, now time.Time) error {
	this := mondayOf(now)
	last := this.AddDate(0, 0, -7)
	l.WeeksFrom = this.Format(time.DateOnly)
	if own, _ := l.readWeek(v, last); own {
		l.WeeksFrom = last.Format(time.DateOnly)
	}
	if _, err := l.readWeek(v, this); err != nil {
		return err
	}
	l.startWeek(v, now)
	return nil
}

// readWeek takes finished priorities back from a weekly note nobody changed.
func (l *noteLink) readWeek(v noteFiles, monday time.Time) (bool, error) {
	file, err := v.read(weekPath(monday), noteSize)
	if err != nil || !file.exists {
		return false, err
	}
	_, block, _, err := splitDaily(file.text)
	text := unsealed(block)
	if err != nil || block != sealWeek(text) {
		return false, nil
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
	return true, nil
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
		d := l.Days[day]
		if len(d.Tasks) == 0 { // A late tick is matched by place and words.
			for _, line := range lines[2:6] {
				_, text, _ := strings.Cut(line, "] ")
				d.Tasks = append(d.Tasks, text)
			}
			if l.Days == nil {
				l.Days = map[string]weekDay{}
			}
			l.Days[day] = d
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
		var lines []string
		for _, text := range done { // Words read back from a note have no line breaks.
			if line := lineBreaks.ReplaceAllString(text, " "); !slices.Contains(lines, line) {
				lines = append(lines, line)
				body.WriteString("- " + line + "\n")
			}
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
	// Read before the desk. What leaves it from here on waits for the next pass.
	gone := a.replaced.waiting()
	r, err := a.current()
	if err != nil {
		return err
	}
	var s fields
	deskDecode(r.State, &s)
	if early(s) || string(s["clockHold"]) == "true" {
		return nil // The daily note already asks for the date check.
	}
	for _, p := range gone {
		if d, ok := link.Days[p.day]; ok && p.reopened {
			d.Done = slices.DeleteFunc(d.Done, func(text string) bool { return text == p.text })
			link.Days[p.day] = d
		}
	}
	link.noteDone(s)
	ticks := append(a.savedTicks("ticks.json"), a.savedTicks("reader-ticks.json")...)
	if len(gone) > 0 {
		for _, p := range gone {
			if !p.reopened && (p.tick == "" || slices.Contains(ticks, p.tick)) {
				link.finished(p.day, p.text)
			}
		}
		if err := w.save(); err != nil {
			return err
		}
		a.replaced.saved(gone)
	}
	today, this := now.Format(time.DateOnly), mondayOf(now)
	link.noteLate(today, ticks)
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

// unsealed is a block without its digest. A priority can hold the same mark.
func unsealed(block string) string { return block[:max(0, strings.LastIndex(block, weekMark))] }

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
		own := unsealed(block)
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
		return w.save() // A crash must not forget that this week has a note.
	}
	return err
}
