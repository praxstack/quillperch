package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func quoteIDs(list []quote) (ids []string) {
	for _, q := range list {
		ids = append(ids, q.ID)
	}
	return
}

func cmdQuoteList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "quote list"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Showing: %s %s\n", d.Quote, d.QuotePick)
	line := func(q quote) {
		b.WriteString("  " + q.ID + "  " + oneLine(q.Text))
		if q.By != "" {
			b.WriteString(" (" + oneLine(q.By) + ")")
		}
		b.WriteString("\n")
	}
	for _, q := range d.MyQuotes {
		line(q)
	}
	for _, q := range builtin.Quotes {
		line(q)
	}
	return saved(d.Revision, b.String(), map[string]any{"quote": d.Quote, "quotePick": d.QuotePick,
		"mine": append([]quote{}, d.MyQuotes...), "builtin": append([]quote{}, builtin.Quotes...)}), nil
}

func cmdQuoteSet(x *tool, pos []string, _ map[string]string) (*answer, error) {
	sets := []string{"off", "mix", "start", "focus", "steady", "hard", "mine", "pick"}
	if len(pos) != 1 || !slices.Contains(sets, pos[0]) {
		return nil, usage("Use: pixel quote set <" + strings.Join(sets, "|") + ">")
	}
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		if pos[0] == "mine" && len(d.MyQuotes) == 0 {
			return nil, false, refused("You have no quotes of your own yet.", "Add one with: pixel quote add")
		}
		if pos[0] == "pick" && d.QuotePick == "" {
			return nil, false, refused("No quote is picked yet.", "Choose one with: pixel quote pick <id>")
		}
		return []op{setting("quote", pos[0]), setting("quoteStep", 0)}, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Quotes: "+pos[0], map[string]any{"quote": pos[0]}), nil
}

func cmdQuotePick(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "quote pick <id>"); err != nil {
		return nil, err
	}
	id := ""
	rev, err := x.change(func(d *desk, _ time.Time) (ops []op, more bool, err error) {
		if id, err = match(append(quoteIDs(d.MyQuotes), quoteIDs(builtin.Quotes)...), pos[0]); err != nil {
			return nil, false, err
		}
		return []op{setting("quotePick", id), setting("quote", "pick")}, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Showing quote "+id, map[string]any{"quote": "pick", "quotePick": id}), nil
}

func cmdQuoteAdd(x *tool, pos []string, opt map[string]string) (*answer, error) {
	words, err := text("quote", strings.Join(pos, " "), 160, false)
	if err != nil {
		return nil, err
	}
	by := ""
	if opt["by"] != "" {
		if by, err = text("name", opt["by"], 60, false); err != nil {
			return nil, err
		}
	}
	// One ID for every attempt keeps a retry from adding the quote twice.
	id := newID()
	_, pick := opt["pick"]
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		if len(d.MyQuotes) >= 200 && !slices.Contains(quoteIDs(d.MyQuotes), id) {
			return nil, false, refused("The desk already holds 200 of your quotes.", "Remove one with: pixel quote remove <id>")
		}
		ops := []op{{"kind": "AddQuote", "value": map[string]string{"id": id, "text": words, "by": by}}}
		if pick {
			ops = append(ops, setting("quotePick", id), setting("quote", "pick"))
		}
		return ops, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Added quote "+id, map[string]any{"id": id}), nil
}

func cmdQuoteRemove(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "quote remove <id>"); err != nil {
		return nil, err
	}
	id := ""
	rev, err := x.change(func(d *desk, _ time.Time) (ops []op, more bool, err error) {
		if id, err = match(quoteIDs(d.MyQuotes), pos[0]); err != nil {
			return nil, false, err
		}
		ops = []op{{"kind": "RemoveQuote", "name": id}}
		if d.QuotePick == id {
			ops = append(ops, setting("quotePick", ""))
		}
		if d.Quote == "pick" && d.QuotePick == id || d.Quote == "mine" && len(d.MyQuotes) == 1 {
			ops = append(ops, setting("quote", "mix"))
		}
		return ops, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Removed quote "+id, map[string]any{"id": id}), nil
}
