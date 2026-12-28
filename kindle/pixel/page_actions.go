package main

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type parkedThought struct {
	ID, Text string
	At       int64
	Done     bool
}

type cardReview struct{ Days, Due int64 }

const (
	builtInCards = 7               // the sample cards come first in the reviews
	cardOver     = 253402300799999 // a removed card is due at the end of time
)

func waiting(d *desk) ([]string, []parkedThought) {
	var ids []string
	var rows []parkedThought
	for _, row := range d.Captures {
		if !row.Done {
			ids, rows = append(ids, row.ID), append(rows, row)
		}
	}
	return ids, rows
}

func cmdParkedList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "parked list"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	_, rows := waiting(d)
	thoughts, b := []map[string]any{}, strings.Builder{}
	for _, row := range rows {
		thoughts = append(thoughts, map[string]any{"id": row.ID, "text": row.Text})
		b.WriteString(row.ID + "  " + oneLine(row.Text) + "\n")
	}
	if len(rows) == 0 {
		b.WriteString("No parked thoughts.")
	}
	return saved(d.Revision, b.String(), map[string]any{"parked": thoughts}), nil
}

func findParked(d *desk, want string) (parkedThought, error) {
	ids, rows := waiting(d)
	id, err := match(ids, want)
	if err != nil {
		return parkedThought{}, err
	}
	return rows[slices.Index(ids, id)], nil
}

func cmdParkedDone(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "parked done <id>"); err != nil {
		return nil, err
	}
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		row, err := findParked(d, pos[0])
		return []op{{"kind": "DoneCapture", "name": row.ID}}, false, err
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Dismissed the thought.", nil), nil
}

// place finds the first empty priority. A half-typed one on the other device
// holds its place too, as on the page.
func (d *desk) place(tasks []string, plan bool) (int, error) {
	var drafted struct{ Tasks []string }
	if plan {
		json.Unmarshal(d.Drafts["plan"], &drafted)
	}
	for i := range 4 {
		typing := plan && i < len(drafted.Tasks) && drafted.Tasks[i] != "" || !plan && d.Drafts["task"+strconv.Itoa(i)] != nil
		if (i >= len(tasks) || tasks[i] == "") && !typing {
			return i, nil
		}
	}
	return 0, refused("All four places are in use.", "Clear a priority first. The thought stays parked.")
}

func cmdParkedMove(x *tool, pos []string, _ map[string]string) (*answer, error) {
	const form = "parked move <id> <today|tomorrow> [title]"
	if len(pos) < 2 || pos[1] != "today" && pos[1] != "tomorrow" {
		return nil, usage("Use: pixel " + form)
	}
	title := ""
	rev, err := x.editToday(func(d *desk, today string) ([]op, error) {
		row, err := findParked(d, pos[0])
		if err != nil {
			return nil, err
		}
		if title = strings.Join(pos[2:], " "); title == "" {
			title = row.Text
		}
		if title, err = text("priority", title, 56, false); err != nil {
			return nil, usage(err.Error() + " Add a short title: pixel " + form)
		}
		done := op{"kind": "DoneCapture", "name": row.ID}
		if pos[1] == "today" {
			i, err := d.place(d.Tasks, false)
			return []op{{"kind": "SetPriority", "index": i, "day": today, "value": title}, setDone(i, today, false), done}, err
		}
		day, err := time.Parse(dateLayout, today)
		if err != nil {
			return nil, internal("The saved day cannot be read.")
		}
		next := plan{Date: day.AddDate(0, 0, 1).Format(dateLayout), Tasks: make([]string, 4)}
		// As on the page, tomorrow begins with what is still open today.
		from := slices.Clone(d.Tasks)
		for i := range from {
			if i < len(d.Done) && d.Done[i] {
				from[i] = ""
			}
		}
		if d.Tomorrow != nil {
			if d.Tomorrow.Date != next.Date {
				return nil, refused("Your plan is for "+d.Tomorrow.Date+", not tomorrow.", "Check it with: pixel plan show")
			}
			from = d.Tomorrow.Tasks
		}
		copy(next.Tasks, from)
		i, err := d.place(next.Tasks, true)
		next.Tasks[i] = title
		return []op{{"kind": "PlanTomorrow", "value": next}, done}, err
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Added for "+pos[1]+": "+title, map[string]any{"text": title, "for": pos[1]}), nil
}

func cmdNow(x *tool, pos []string, _ map[string]string) (*answer, error) {
	index, err := taskNumber(pos, "now <1-4>")
	if err == nil {
		err = count(pos, 1, 1, "now <1-4>")
	}
	if err != nil {
		return nil, err
	}
	task := ""
	rev, err := x.editToday(func(d *desk, _ string) ([]op, error) {
		if index >= len(d.Tasks) || d.Tasks[index] == "" || d.done(index) {
			return nil, refused(fmt.Sprintf("Priority %d is empty or done.", index+1), "Choose one that is open: pixel task list")
		}
		task = d.Tasks[index]
		return []op{setting("nowIndex", index)}, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Now: "+task, map[string]any{"number": index + 1, "text": task}), nil
}

func cmdDaily(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if len(pos) != 1 || pos[0] != "on" && pos[0] != "off" {
		return nil, usage("Use: pixel daily <on|off>")
	}
	rev, err := x.set(setting("fixed", pos[0] == "off"))
	if err != nil {
		return nil, err
	}
	return saved(rev, "Daily changes: "+pos[0], map[string]any{"daily": pos[0] == "on"}), nil
}

func cmdDaylight(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if len(pos) == 1 && pos[0] == "off" {
		rev, err := x.set(setting("solar", []int{}))
		if err != nil {
			return nil, err
		}
		return saved(rev, "Daylight times are off.", map[string]any{"daylight": nil}), nil
	}
	point := [2]int{}
	for i, limit := range []float64{90, 180} {
		if len(pos) != 2 {
			return nil, usage("Use: pixel daylight <latitude> <longitude>, or: pixel daylight off")
		}
		n, err := strconv.ParseFloat(pos[i], 64)
		if err != nil || !(math.Abs(n) <= limit) {
			return nil, usage("Latitude goes from -90 to 90 and longitude from -180 to 180.")
		}
		point[i] = int(math.Round(n * 10))
	}
	rev, err := x.set(setting("solar", point))
	if err != nil {
		return nil, err
	}
	place := []float64{float64(point[0]) / 10, float64(point[1]) / 10}
	return saved(rev, fmt.Sprintf("Daylight times for %.1f, %.1f.", place[0], place[1]), map[string]any{"daylight": place}), nil
}

func cmdQuoteNext(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "quote next"); err != nil {
		return nil, err
	}
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		if d.Quote == "" || d.Quote == "off" || d.Quote == "pick" {
			return nil, false, refused("The desk does not rotate quotes now.", "Choose a set first, such as: pixel quote set mix")
		}
		// One full round, as on the page: four sets of 40, or every line of your own.
		round := 160
		if d.Quote == "mine" && len(d.MyQuotes) > 0 {
			round = len(d.MyQuotes)
		}
		return []op{setting("quoteStep", (d.QuoteStep+1)%round)}, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "The desk shows another quote.", nil), nil
}

// dueCards are the person's own. The sample cards are on the desk only.
func dueCards(d *desk, now time.Time) []int {
	due := []int{}
	for i, c := range d.Extra {
		if len(c) == 3 && d.Reviews[strconv.Itoa(builtInCards+i)].Due <= now.UnixMilli() {
			due = append(due, i)
		}
	}
	return due
}

func cmdCardDue(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "card due"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	cards, b := []map[string]any{}, strings.Builder{}
	for _, i := range dueCards(d, x.now()) {
		c := d.Extra[i]
		cards = append(cards, map[string]any{"number": i + 1, "subject": c[0], "question": c[1]})
		fmt.Fprintf(&b, "%4d  %s: %s\n", i+1, oneLine(c[0]), oneLine(c[1]))
	}
	if len(cards) == 0 {
		b.WriteString("None of your own cards is due.")
	}
	return saved(d.Revision, b.String(), map[string]any{"cards": cards}), nil
}

func cmdCardReview(x *tool, pos []string, _ map[string]string) (*answer, error) {
	const form = "card review <number> [again|hard|good]"
	if err := count(pos, 1, 2, form); err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(pos[0])
	grade := -1
	if len(pos) == 2 {
		if grade = slices.Index([]string{"again", "hard", "good"}, pos[1]); grade < 0 {
			return nil, usage("Use: pixel " + form)
		}
	}
	if err != nil {
		return nil, usage("Give the card's number from: pixel card due")
	}
	name := strconv.Itoa(builtInCards + n - 1)
	card := func(d *desk) ([]string, error) {
		if n < 1 || n > len(d.Extra) || len(d.Extra[n-1]) != 3 || d.Reviews[name].Due == cardOver {
			return nil, refused("There is no card "+pos[0]+".", "See yours with: pixel card due")
		}
		return d.Extra[n-1], nil
	}
	if grade < 0 {
		d, err := x.client.desk()
		if err != nil {
			return nil, err
		}
		c, err := card(d)
		if err != nil {
			return nil, err
		}
		return saved(d.Revision, oneLine(c[1])+"\n      "+indent(c[2]), map[string]any{"number": n, "subject": c[0], "question": c[1], "answer": c[2]}), nil
	}
	var next cardReview
	var chosen []string
	var was cardReview
	place, equal, same := 0, 0, 0
	rev, err := x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		alike := func() (at []int) {
			for i, c := range d.Extra {
				if slices.Equal(c, chosen) && d.Reviews[strconv.Itoa(builtInCards+i)].Due != cardOver {
					at = append(at, i)
				}
			}
			return at
		}
		if chosen == nil {
			c, err := card(d)
			if err != nil {
				return nil, false, err
			}
			chosen, was = c, d.Reviews[name]
		}
		// A sync in between can move, remove or grade the card. While as many
		// cards as before have its words and its review, it is one of them.
		cards := alike()
		found := slices.DeleteFunc(slices.Clone(cards), func(i int) bool { return d.Reviews[strconv.Itoa(builtInCards+i)] != was })
		if equal == 0 {
			place, equal, same = slices.Index(found, n-1), len(cards), len(found)
		}
		at := 0
		switch {
		case len(found) >= same:
			at = found[place]
		case equal == 1 && len(cards) == 1:
			at = cards[0]
		default:
			return nil, false, refused("The cards changed in between.", "Look again with: pixel card due")
		}
		n, name = at+1, strconv.Itoa(builtInCards+at)
		// The page's own steps. Good doubles the wait, up to 90 days.
		next = cardReview{Days: int64(grade)}
		if grade == 2 {
			next.Days = min(90, max(1, d.Reviews[name].Days)*2)
		}
		next.Due = now.UnixMilli() + 600000
		if next.Days > 0 {
			next.Due = now.UnixMilli() + next.Days*86400000
		}
		return []op{{"kind": "GradeCard", "name": name, "value": map[string]int64{"days": next.Days, "due": next.Due}}}, false, nil
	})
	if err != nil {
		return nil, err
	}
	when := "in 10 minutes"
	if next.Days == 1 {
		when = "tomorrow"
	} else if next.Days > 1 {
		when = "in " + itoa(next.Days) + " days"
	}
	return saved(rev, "The card comes back "+when+".", map[string]any{"number": n, "days": next.Days, "due": next.Due}), nil
}

func cmdSync(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "sync"); err != nil {
		return nil, err
	}
	var r struct {
		Done  bool
		State string
	}
	if err := x.client.json("POST", "/sync", nil, 10*time.Second, &r); err == errUnfit {
		return nil, refused("This Mac is not paired with a Kindle.", "Pair with: pixel pair --code")
	} else if err != nil {
		return nil, err
	}
	if !r.Done {
		return nil, refused("The Kindle did not answer.", "Wake it and check that it is on the same network. The desks sync by themselves once it is back.")
	}
	return &answer{map[string]any{"synced": true, "state": r.State}, "The desks are in sync."}, nil
}

func cmdKeptList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "kept list"); err != nil {
		return nil, err
	}
	var r struct {
		Kept []struct {
			Name  string                                 `json:"name"`
			Items []struct{ Kind, Day, Text, By string } `json:"items"`
		} `json:"kept"`
	}
	if err := x.client.json("POST", "/kept", nil, 10*time.Second, &r); err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, k := range r.Kept {
		b.WriteString(k.Name + "\n")
		for _, item := range k.Items {
			b.WriteString("  " + strings.TrimSpace(item.Kind+" "+item.Day))
			if item.Text != "" {
				b.WriteString("\n      " + indent(item.Text))
			}
			b.WriteString("\n")
		}
	}
	if len(r.Kept) == 0 {
		b.WriteString("Nothing was kept. Everything is on the desk.")
	}
	return &answer{map[string]any{"kept": r.Kept}, b.String()}, nil
}

func cmdKeptDone(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "kept done <name>"); err != nil {
		return nil, err
	}
	if _, _, err := x.client.send("POST", "/kept", []byte(pos[0]), 10*time.Second); err == errUnfit {
		return nil, refused("There is no kept entry with that name.", "See them with: pixel kept list")
	} else if err != nil {
		return nil, err
	}
	return &answer{map[string]any{"name": pos[0]}, "Put away. The file stays in the desk's folder."}, nil
}

func cmdPairRemove(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "pair remove"); err != nil {
		return nil, err
	}
	if x.agent {
		return nil, usage("Ask the person first. They can unpair with: pixel pair remove")
	}
	r, err := x.askPair("unpair", "", false)
	if err != nil {
		return nil, err
	}
	return &answer{map[string]any{"state": r.State}, r.Message}, nil
}

func cmdConnectPick(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 2, 2, "connect pick <id> <item>"); err != nil {
		return nil, err
	}
	var data map[string]any
	q := map[string]string{"action": "pick", "id": pos[0], "target": pos[1]}
	if err := x.client.json("POST", "/connect", encode(q), 42*time.Second, &data); err != nil {
		return nil, err
	}
	message := "Sent the task to the desk."
	if v, ok := data["connector"].(map[string]any); ok {
		if s, _ := v["notice"].(string); s != "" {
			message = s
		}
	}
	return &answer{data, message}, nil
}
