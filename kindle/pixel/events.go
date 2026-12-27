package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func upcoming(d *desk, from string) []event {
	list := []event{}
	for i, e := range d.Events {
		if e.ID == "" {
			e.ID = "legacy-" + strconv.Itoa(i)
		}
		if e.Time >= from {
			list = append(list, e)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Time < list[j].Time })
	return list
}

func cmdEventList(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "event list [--all]"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	from := d.at(x.now()).Format(dateLayout)
	if _, all := opt["all"]; all {
		from = ""
	}
	list := upcoming(d, from)
	var b strings.Builder
	for _, e := range list {
		b.WriteString(e.ID + "  " + strings.Replace(e.Time, "T", " ", 1) + "  " + oneLine(e.Title) + "\n")
	}
	if len(list) == 0 {
		b.WriteString("No events.")
	}
	return saved(d.Revision, b.String(), map[string]any{"events": list}), nil
}

var clockTime = regexp.MustCompile("^([01][0-9]|2[0-3]):[0-5][0-9]$")

func cmdEventAdd(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 3, -1, "event add <date|today|tomorrow> <HH:MM> <title>"); err != nil {
		return nil, err
	}
	if _, err := dayOf(pos[0], x.now()); err != nil {
		return nil, err
	}
	if !clockTime.MatchString(pos[1]) {
		return nil, usage("Write the time as HH:MM on a 24 hour clock, such as 09:30.")
	}
	title, err := text("title", strings.Join(pos[2:], " "), 60, false)
	if err != nil {
		return nil, err
	}
	e := event{ID: newID(), Title: title}
	rev, err := x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		day, _ := dayOf(pos[0], now)
		e.Time = day + "T" + pos[1]
		return append(identify(d), op{"kind": "AddEvent", "index": len(d.Events), "value": e}), false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Added event "+e.ID, map[string]any{"event": e}), nil
}

// identify gives events from old desks their permanent IDs. The app accepts it
// only right before an event edit.
func identify(d *desk) []op {
	if len(d.Events) == 0 || d.Events[0].ID != "" {
		return nil
	}
	for i := range d.Events {
		d.Events[i].ID = "legacy-" + strconv.Itoa(i)
	}
	return []op{{"kind": "IdentifyEvents"}}
}

func cmdEventRemove(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "event remove <id>"); err != nil {
		return nil, err
	}
	var gone event
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		ops := identify(d)
		var ids []string
		for _, e := range d.Events {
			ids = append(ids, e.ID)
		}
		id, err := match(ids, pos[0])
		if err != nil {
			return nil, false, err
		}
		index := slices.Index(ids, id)
		gone = d.Events[index]
		return append(ops, op{"kind": "RemoveEvent", "index": index, "value": gone}), false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Removed event "+gone.ID, map[string]any{"event": gone}), nil
}

type agendaEvent struct {
	ID       string `json:"id"`
	Calendar string `json:"calendar"`
	Title    string `json:"title"`
	Start    int64  `json:"start"`
	End      int64  `json:"end"`
	AllDay   bool   `json:"allDay"`
}

func cmdCalendar(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "calendar today"); err != nil {
		return nil, err
	}
	_, accessErr := calendarCommand("status")(x, nil, nil)
	data, code, err := x.client.send("GET", "/agenda", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if code == 204 {
		if accessErr != nil {
			return nil, accessErr
		}
		return &answer{map[string]any{"available": false, "events": []any{}}, "No calendar is shared with the desk. Choose calendars in the Mac app."}, nil
	}
	var feed struct {
		AsOf      int64
		Calendars []struct{ ID, Name string }
		Events    []agendaEvent
	}
	if json.Unmarshal(data, &feed) != nil {
		return nil, internal("The calendar copy cannot be read.")
	}
	names := map[string]string{}
	for _, c := range feed.Calendars {
		if accessErr == nil || strings.HasPrefix(c.ID, "ics:") {
			names[c.ID] = c.Name
		}
	}
	if accessErr != nil && len(names) == 0 {
		return nil, accessErr
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	now := d.at(x.now())
	y, m, day := now.Date()
	from, to := time.Date(y, m, day, 0, 0, 0, 0, now.Location()).Unix(), time.Date(y, m, day+1, 0, 0, 0, 0, now.Location()).Unix()
	// All-day events are dates written as UTC midnights with an open end.
	date := time.Date(y, m, day, 0, 0, 0, 0, time.UTC).Unix()
	today := []agendaEvent{}
	for _, e := range feed.Events {
		if _, allowed := names[e.Calendar]; !allowed {
			continue
		}
		if e.AllDay && e.Start <= date && date < e.End || !e.AllDay && e.Start < to && (e.End > from || e.Start >= from) {
			today = append(today, e)
		}
	}
	sort.SliceStable(today, func(i, j int) bool {
		a, b := today[i], today[j]
		return a.AllDay && !b.AllDay || a.AllDay == b.AllDay && a.Start < b.Start
	})
	rows, b := []map[string]any{}, strings.Builder{}
	for _, e := range today {
		row := map[string]any{"title": e.Title, "calendar": names[e.Calendar], "allDay": e.AllDay}
		when := "All day       "
		if !e.AllDay {
			start, end := time.Unix(e.Start, 0).In(now.Location()), time.Unix(e.End, 0).In(now.Location())
			row["start"], row["end"] = start.Format(time.RFC3339), end.Format(time.RFC3339)
			when = start.Format("15:04") + " to " + end.Format("15:04")
		}
		rows = append(rows, row)
		b.WriteString(when + " " + oneLine(e.Title) + "\n")
	}
	if len(rows) == 0 {
		b.WriteString("Nothing on the calendar today.\n")
	}
	asof := time.Unix(feed.AsOf, 0).In(now.Location())
	if now.Sub(asof) > 24*time.Hour {
		b.WriteString("This copy is from " + asof.Format("2006-01-02 15:04") + ".")
	}
	dataOut := map[string]any{"available": true, "asof": asof.Format(time.RFC3339), "events": rows}
	if accessErr != nil {
		const warning = "Mac calendars could not be read."
		dataOut["warning"] = warning
		b.WriteString("\n" + warning)
	}
	return &answer{dataOut, b.String()}, nil
}
