package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type pickRange struct {
	First, Last, Text string
	Index             int
}

type taskPick struct {
	ID, Day, Text   string
	Since           string      `json:",omitempty"` // First day across all picks.
	From            string      `json:",omitempty"` // Current range after a repick.
	Earlier         []pickRange `json:",omitempty"`
	Waiting         bool        `json:",omitempty"` // Only ticks through Day still belong to this pick.
	Index           int
	Due             string
	Done, Attempted bool
}

func (p taskPick) firstDay() string {
	if p.From != "" {
		return p.From
	}
	if p.Since != "" {
		return p.Since
	}
	return p.Day
}

// A replacement owns today's tick, even if it has exactly the same text.
func (p *taskPick) wait(today string) {
	p.Waiting = true
	if p.Done || p.Day != today {
		return
	}
	if p.firstDay() == today {
		// No past days in this slot. Only an earlier pick can still match.
		p.From, p.Day = today, ""
		if n := len(p.Earlier); n > 0 {
			p.Day = p.Earlier[n-1].Last
		}
		return
	}
	date, _ := time.Parse(time.DateOnly, today)
	p.Day = date.AddDate(0, 0, -1).Format(time.DateOnly)
}

func (p *taskPick) remember(prev taskPick) {
	prev.wait(p.Day)
	p.Earlier = prev.Earlier
	if first := prev.firstDay(); first <= prev.Day {
		p.Earlier = append(p.Earlier, pickRange{first, prev.Day, prev.Text, prev.Index})
	}
	if len(p.Earlier) > 0 {
		p.Earlier = p.Earlier[max(0, len(p.Earlier)-tickDays):]
		p.Since, p.From = p.Earlier[0].First, p.Day
	}
}

func (p taskPick) matches(tasks []string) bool {
	return !p.Waiting && p.Index >= 0 && p.Index < len(tasks) && tasks[p.Index] == p.Text
}

// follow keeps a pick with its task when a new day or the other device moved
// it. A task that left the desk is not found again by its words later on.
func (c *connector) follow(s fields) (changed bool) {
	tasks, _ := tasksOf(s)
	day, _ := deskString(s["day"])
	for i := range c.cfg.Picks {
		p := c.cfg.Picks[i]
		if p.Done || p.Waiting || p.Day == "" || p.Day > day || p.matches(tasks) {
			continue
		}
		at := slices.Index(tasks, p.Text)
		if (at < 0 && !parkedText(s, p.Text)) || (at >= 0 && c.elsewhere(p.Text)) {
			if p.Day < day {
				c.cfg.Picks[i].Waiting, changed = true, true
			}
			continue
		}
		if at < 0 || slices.Contains(tasks[at+1:], p.Text) ||
			slices.ContainsFunc(c.cfg.Picks, func(o taskPick) bool { return o.ID != p.ID && o.Text == p.Text && !o.Waiting }) {
			continue
		}
		// Until yesterday it stood in its old place.
		date, _ := time.Parse(time.DateOnly, day)
		was, first := p, p.firstDay()
		was.Day = date.AddDate(0, 0, -1).Format(time.DateOnly)
		if first > was.Day {
			was.From = first // Picked today, so yesterday's ticks are not its own.
		}
		next := taskPick{ID: p.ID, Day: day, Text: p.Text, Index: at, Due: p.Due}
		next.remember(was)
		c.cfg.Picks[i], changed = next, true
	}
	return changed
}

// elsewhere reports whether another connected list holds a task with this text.
func (c *connector) elsewhere(text string) bool {
	return slices.ContainsFunc(c.rows, func(o *connector) bool {
		return o != c && slices.Contains(o.snapshot.Load().linked[:], text)
	})
}

func parkedText(s fields, text string) bool {
	var rows []capture
	deskDecode(s["captures"], &rows)
	return slices.ContainsFunc(rows, func(row capture) bool {
		return !row.Done && (row.Text == text || strings.HasPrefix(row.Text, text+" · Next: "))
	})
}

func (c *connector) pick(id string) error {
	return c.pickOn(id, deskToday())
}

func (c *connector) pickOn(id, today string) error {
	if !c.cfg.Enabled || !hasChoice(c.view.Items, id) {
		return errChoice
	}
	var text, due string
	for _, row := range c.view.Items {
		if row.ID == id {
			text, due = row.Name, row.due
		}
	}
	if deskUTF16Len(text) > 56 {
		text = shorten(text, 56)
	}
	r, err := c.app.current()
	if err != nil {
		return errConnect
	}
	var s, drafts fields
	deskDecode(r.State, &s)
	day, _ := deskString(s["day"])
	if day != today {
		return errors.New("Open today’s desk first.")
	}
	deskDecode(s["drafts"], &drafts)
	tasks, _ := tasksOf(s)
	c.follow(s)
	old := slices.IndexFunc(c.cfg.Picks, func(p taskPick) bool { return p.ID == id })
	if old >= 0 && c.cfg.Picks[old].Done {
		return errors.New("Your tick is saved. Please wait until it is sent.")
	}
	if old >= 0 && c.cfg.Picks[old].matches(tasks) {
		return errors.New("This priority is already on your desk.")
	}
	for i, task := range tasks {
		if task != "" || drafts["task"+strconv.Itoa(i)] != nil {
			continue
		}
		// A slot can change sources. Lock only sources with a matching pick.
		sources := []*connector{c}
		for _, other := range c.rows {
			if other == c || other.snapshot.Load().linked[i] == "" {
				continue
			}
			if !other.mu.TryLock() {
				return errors.New("A check is in progress. Try again shortly.")
			}
			defer other.mu.Unlock()
			sources = append(sources, other)
		}
		ops := []fields{
			{"kind": encoded("SetPriority"), "index": encoded(i), "day": s["day"], "value": encoded(text)},
			{"kind": encoded("SetDone"), "index": encoded(i), "day": s["day"], "value": encoded(false)},
		}
		if _, err = c.app.applyTo(r.Revision, ops); err != nil {
			return errors.New("Your desk changed. Choose the task again.")
		}
		for _, other := range sources {
			for j := range other.cfg.Picks {
				if p := &other.cfg.Picks[j]; p.Index == i {
					p.wait(day)
				}
			}
			if other != c {
				other.publish()
				if other.save() != nil {
					return errSave
				}
			}
		}
		p := taskPick{ID: id, Day: day, Text: text, Index: i, Due: due}
		if old >= 0 {
			p.remember(c.cfg.Picks[old])
			c.cfg.Picks = slices.Delete(c.cfg.Picks, old, old+1)
		}
		c.cfg.Picks = append(c.cfg.Picks, p)
		if c.save() != nil {
			return errors.New("The priority was saved but its tick could not be linked.")
		}
		c.view.Notice = ""
		c.publish()
		return nil
	}
	return errors.New("Make room for a priority first.")
}

// The desk clears done at midnight. Keep only exact matches, outside its
// schema, so an offline reader can still report a tick after rollover.
const tickDays = 14
const maxTicks = 4 * tickDays

func tickID(day string, i int, text string) string {
	return fingerprint(encoded([]any{day, i, text}))
}

func tickIDs(s fields) []string {
	day, _ := deskString(s["day"])
	tasks, done := tasksOf(s)
	var ids []string
	for i, text := range tasks {
		if text != "" && done[i] {
			ids = append(ids, tickID(day, i, text))
		}
	}
	return ids
}

func (a *app) savedTicks(file string) []string {
	raw, _ := readBounded(filepath.Join(a.dir, file), 4<<10)
	var ids []string
	json.Unmarshal(raw, &ids)
	return ids
}

func (a *app) rememberTicks(file string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	old := a.savedTicks(file)
	all := old
	for _, id := range ids {
		if !slices.Contains(all, id) {
			all = append(all, id)
		}
	}
	if len(all) == len(old) {
		return nil
	}
	return replaceFile(filepath.Join(a.dir, file), encoded(all[max(0, len(all)-maxTicks):]))
}

// A tick for an earlier day can arrive after the priority has rolled over. The
// other device may have had the task in another place. Only words that belong
// to one pick alone count from there.
func (p taskPick) savedDay(today time.Time, ids []string, carried, alone bool) string {
	first := p.firstDay()
	ticked := func(day string, index int, text string) bool {
		for i := 0; i < 4; i++ {
			if (i == index || alone && text == p.Text) && slices.Contains(ids, tickID(day, i, text)) {
				return true
			}
		}
		return false
	}
	for n := 1; n <= tickDays && len(ids) > 0; n++ {
		day := today.AddDate(0, 0, -n).Format(time.DateOnly)
		if day >= first && (carried || day <= p.Day) && ticked(day, p.Index, p.Text) {
			return day
		}
		for _, r := range p.Earlier {
			if r.First <= day && day <= r.Last && ticked(day, r.Index, r.Text) {
				return day
			}
		}
	}
	return ""
}

func (c *connector) deliver() error {
	if len(c.cfg.Picks) == 0 || !c.permitted() {
		return nil
	}
	r, err := c.app.current()
	if err != nil {
		return errConnect
	}
	var s fields
	deskDecode(r.State, &s)
	tasks, done := tasksOf(s)
	day, _ := deskString(s["day"])
	date, _ := time.Parse(time.DateOnly, day)
	oldest := date.AddDate(0, 0, -tickDays).Format(time.DateOnly)
	ids := append(c.app.savedTicks("ticks.json"), c.app.savedTicks("reader-ticks.json")...)
	if c.follow(s) && c.save() != nil {
		return errSave
	}
	// Settle ownership before a successful delivery removes the newer pick.
	var latest [4]string
	for _, p := range c.cfg.Picks {
		if p.matches(tasks) {
			latest[p.Index] = max(latest[p.Index], p.Day)
		}
	}
	for i := range c.cfg.Picks {
		p := &c.cfg.Picks[i]
		if p.matches(tasks) && p.Day < latest[p.Index] {
			p.Waiting = true
		}
	}
	var failure error
	for i := len(c.cfg.Picks) - 1; i >= 0; i-- {
		p := &c.cfg.Picks[i]
		same := p.matches(tasks)
		alone := !c.elsewhere(p.Text) && !slices.ContainsFunc(c.cfg.Picks, func(o taskPick) bool { return o.ID != p.ID && o.Text == p.Text })
		if saved := p.savedDay(date, ids, same, alone); saved != "" {
			p.Day, p.Done = saved, true
		} else if same && (!p.Done || p.Day == day) {
			changed := p.Day != day || p.Done != done[p.Index]
			if p.Day < day && p.Since == "" {
				p.Since = p.Day
			}
			p.Day, p.Done = day, done[p.Index]
			if !p.Done {
				if changed && c.save() != nil {
					return errSave
				}
				continue
			}
		} else if !p.Done {
			if p.Day == day {
				p.wait(day)
				if p.Day >= oldest && c.save() != nil {
					return errSave
				}
			}
			if p.Day >= oldest {
				continue
			}
			if p.Day != "" {
				c.view.Notice = "A priority could not be matched after 14 days."
			}
		}
		if p.Done {
			retry := p.Attempted
			p.Attempted = true
			if err = c.save(); err != nil {
				return err
			}
			err = c.finishPick(*p, retry)
			if errors.Is(err, errTaskGone) {
				c.view.Notice = errTaskGone.Error()
			} else if err != nil {
				failure = err
				continue
			}
		}
		c.cfg.Picks = slices.Delete(c.cfg.Picks, i, i+1)
		if err = c.save(); err != nil {
			return err
		}
	}
	return failure
}

var errTaskGone = errors.New("That task is no longer there.")

func (c *connector) finishPick(p taskPick, retry bool) error {
	if c.view.ID == "todoist" && retry {
		var task struct {
			ID          string
			Checked     *bool
			Completed   *bool  `json:"is_completed"`
			CompletedAt string `json:"completed_at"`
			Due         struct{ Date string }
		}
		if err := c.api("GET", "/tasks/"+url.PathEscape(p.ID), nil, &task); err != nil {
			return err
		}
		if task.ID != p.ID {
			return errConnect
		}
		if task.Checked == nil {
			task.Checked = task.Completed
		}
		if task.CompletedAt != "" || task.Checked != nil && *task.Checked || task.Due.Date != p.Due {
			return nil
		}
		if task.Checked == nil {
			return errConnect
		}
	}
	return c.complete(p.ID)
}

func (c *connector) complete(id string) error {
	switch c.view.ID {
	case "reminders":
		result, err := c.native("reminders", "complete", string(encoded([]string{c.cfg.Target, id})))
		if result.Error == "missing" {
			return errTaskGone
		}
		if result.Access != "allowed" {
			return errConnect
		}
		return err
	case "todoist":
		return c.api("POST", "/tasks/"+url.PathEscape(id)+"/close", nil, nil)
	case "notion":
		return c.api("PATCH", "/pages/"+url.PathEscape(id), map[string]any{"properties": map[string]any{"Done": map[string]bool{"checkbox": true}}}, nil)
	}
	return errChoice
}

func (c *connector) api(method, path string, body any, out any) error {
	token, err := c.key("get", c.view.ID, "")
	if err != nil || token == "" {
		return errConnect
	}
	var data []byte
	if body != nil {
		data = encoded(body)
	}
	req, err := http.NewRequest(method, c.base+path, bytes.NewReader(data))
	if err != nil {
		return errConnect
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if c.view.ID == "notion" {
		req.Header.Set("Notion-Version", "2026-12-01")
	}
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errConnect }}
	resp, err := client.Do(req)
	if err != nil {
		return errConnect
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errTaskGone
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errConnect
	}
	if out != nil {
		data, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
		if err != nil || len(data) > 4<<20 || json.Unmarshal(data, out) != nil || bytes.Contains(encoded(out), []byte(token)) {
			return errConnect
		}
	}
	return nil
}

type richTitle []struct {
	Text string `json:"plain_text"`
}

func (t richTitle) name() string {
	var b strings.Builder
	for _, part := range t {
		b.WriteString(part.Text)
	}
	return b.String()
}

type taskPage[T any] struct {
	Next    string `json:"next_cursor"`
	Results []T
}

func (c *connector) remoteRows(choices bool) ([]connectChoice, error) {
	var rows []connectChoice
	cursor := ""
	for page := 0; page < 20; page++ {
		method, path := "GET", "/tasks/filter?query=today"
		var body map[string]any
		if c.view.ID == "notion" {
			method = "POST"
			if choices {
				path = "/search"
				body = map[string]any{"filter": map[string]string{"property": "object", "value": "data_source"}}
			} else {
				path = "/data_sources/" + url.PathEscape(c.cfg.Target) + "/query"
				body = map[string]any{"filter": map[string]any{"and": []any{
					map[string]any{"property": "Date", "date": map[string]string{"equals": time.Now().Format(time.DateOnly)}},
					map[string]any{"property": "Done", "checkbox": map[string]bool{"equals": false}},
				}}}
			}
			if cursor != "" {
				body["start_cursor"] = cursor
			}
		} else if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		add := func(id, name, due string) {
			name = taskName(name)
			if name != "" && agendaID.MatchString(id) && id != "." && id != ".." {
				rows = append(rows, connectChoice{ID: id, Name: shorten(name, 512), due: due})
			}
		}
		if choices {
			// Search returns a property schema, not the property values of a page.
			var reply taskPage[struct {
				ID    string
				Title richTitle
			}]
			if err := c.api(method, path, body, &reply); err != nil || reply.Results == nil {
				return nil, errConnect
			}
			for _, item := range reply.Results {
				add(item.ID, item.Title.name(), "")
			}
			cursor = reply.Next
		} else {
			var reply taskPage[struct {
				ID, Content string
				Due         struct{ Date string }
				Properties  map[string]struct {
					Type  string
					Title richTitle
				}
			}]
			if err := c.api(method, path, body, &reply); err != nil || reply.Results == nil {
				return nil, errConnect
			}
			for _, item := range reply.Results {
				name := item.Content
				if c.view.ID == "notion" {
					for _, p := range item.Properties {
						if p.Type == "title" {
							name = p.Title.name()
						}
					}
				}
				add(item.ID, name, item.Due.Date)
			}
			cursor = reply.Next
		}
		if cursor == "" {
			return rows, nil
		}
	}
	return nil, errConnect
}

func taskName(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)), " ")
}

func (c *connector) tasks() error {
	var err error
	var choices, items []connectChoice
	switch c.view.ID {
	case "reminders":
		var result nativeResult
		result, err = c.native("reminders", "list", "")
		if err != nil || result.Access != "allowed" {
			return errConnect
		}
		if c.cfg.Pending {
			c.cfg.Pending = false
			c.cfg.Enabled = true
			c.view.Notice = ""
		}
		choices = result.Choices
		if hasChoice(choices, c.cfg.Target) {
			result, err = c.native("reminders", "items", c.cfg.Target)
			if result.Access != "allowed" {
				return errConnect
			}
			for _, row := range result.Items {
				row.Name = taskName(row.Name)
				if row.Name != "" {
					items = append(items, row)
				}
			}
		}
	case "notion":
		choices, err = c.remoteRows(true)
		if err == nil && hasChoice(choices, c.cfg.Target) {
			items, err = c.remoteRows(false)
		}
	case "todoist":
		items, err = c.remoteRows(false)
	}
	if err != nil {
		return errConnect
	}
	c.view.Choices, c.view.Items = choices, items
	if c.view.ID != "todoist" && !hasChoice(choices, c.cfg.Target) {
		return errChoice
	}
	return nil
}
