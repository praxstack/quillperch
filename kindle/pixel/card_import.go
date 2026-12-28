package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	importLimit   = 1000
	deskCardLimit = 2000
	writingRoom   = 256 << 10
)

// Check every remaining row against the latest desk before each save.
// Only the first batch of operations goes to the helper.
func planCards(d *desk, rows []importRow, now time.Time, confirmed int) ([]op, int, error) {
	// A live copy wins. Otherwise keep the first removed copy's review.
	existing := map[[3]string]string{}
	for i, card := range d.Extra {
		if len(card) != 3 {
			continue
		}
		words, name := [3]string(card), reviewName(i)
		if d.Reviews[name].Due != cardOver {
			existing[words] = ""
		} else if _, known := existing[words]; !known {
			existing[words] = name
		}
	}

	var ops []op
	additions, index, size := confirmed, len(d.Extra), d.cardEditSize()
	read := len(rows)
	for i := range rows {
		row := &rows[i]
		if row.Status == "skipped" {
			continue
		}
		if row.repeat != 0 {
			row.Status, row.Reason = "already", fmt.Sprintf("Repeats line %d.", row.repeat)
			continue
		}
		name, found := existing[row.words]
		if found && name == "" {
			row.Status, row.Reason = "already", "Same subject, question and answer."
			continue
		}
		row.Reason = ""
		var edit op
		if found {
			row.Status = "restored"
			grade, growth := d.gradeCard(name, cardReview{0, now.UnixMilli()})
			edit = grade
			size += growth
		} else {
			row.Status = "added"
			data, _ := json.Marshal(row.words)
			size += len(data)
			if index > 0 {
				size++
			}
			edit = op{"kind": "AddCard", "index": index, "value": row.words}
			index++
		}
		additions++
		switch {
		case additions > importLimit:
			return nil, 0, refused(fmt.Sprintf("Line %d. One import can add at most 1,000 cards, including restored cards.", row.Line), "Split the file into smaller imports.")
		case index > deskCardLimit:
			return nil, 0, refused(fmt.Sprintf("Line %d. The desk would have more than 2,000 personal cards.", row.Line), "Removed cards still count.")
		case size > deskLimit-writingRoom:
			return nil, 0, refused(fmt.Sprintf("Line %d. This import would leave less than 256 KiB for daily writing on the 4 MiB desk.", row.Line), "Try a smaller import. Removed cards still take up space.")
		}
		if len(ops) < cardBatch {
			ops = append(ops, edit)
		} else if read == len(rows) {
			read = i
		}
	}
	return ops, read, nil
}

func importReport(rows []importRow, dry bool, rev revision) *answer {
	var added, restored, already, skipped, pending, firstPending, unconfirmed int
	var b strings.Builder
	for _, row := range rows {
		if row.Warning != "" {
			fmt.Fprintf(&b, "Line %d. %s\n", row.Line, row.Warning)
		}
		switch row.Status {
		case "added":
			added++
		case "restored":
			added++
			restored++
			if dry {
				fmt.Fprintf(&b, "Line %d. Would restore the removed card.\n", row.Line)
			} else {
				fmt.Fprintf(&b, "Line %d. Restored the removed card.\n", row.Line)
			}
		case "already":
			already++
			fmt.Fprintf(&b, "Line %d. Already there. %s\n", row.Line, row.Reason)
		case "skipped":
			skipped++
			fmt.Fprintf(&b, "Line %d. Skipped. %s\n", row.Line, row.Reason)
		case "pending", "unconfirmed":
			if row.Status == "unconfirmed" {
				unconfirmed++
			}
			if pending == 0 {
				firstPending = row.Line
			}
			pending++
		}
	}
	switch {
	case dry:
		fmt.Fprintf(&b, "Dry run. Would add %d", added)
	case unconfirmed > 0:
		fmt.Fprintf(&b, "The app confirmed %d additions", added)
	default:
		fmt.Fprintf(&b, "Added %d", added)
	}
	if restored > 0 {
		fmt.Fprintf(&b, ", including %d restored", restored)
	}
	fmt.Fprintf(&b, ". %d already there. Skipped %d.", already, skipped)
	if pending > 0 {
		fmt.Fprintf(&b, "\n%d pending from line %d", pending, firstPending)
		if unconfirmed > 0 {
			fmt.Fprintf(&b, ", including %d unconfirmed", unconfirmed)
		}
		b.WriteString(".")
	}
	data := map[string]any{"added": added, "restored": restored, "already": already,
		"skipped": skipped, "pending": pending, "dryRun": dry, "rows": rows}
	if unconfirmed > 0 {
		const warning = "The last batch may already be saved. Run the same import again to check."
		data["unconfirmed"], data["warning"] = unconfirmed, warning
		b.WriteString(" " + warning)
	} else if pending > 0 {
		b.WriteString(" You can run the import again.")
	}
	if rev != 0 {
		data["revision"] = uint64(rev)
	}
	return &answer{data, b.String()}
}

func cmdCardImport(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if x.agent {
		return nil, refused("Import cards from the command line.", "")
	}
	if err := count(pos, 1, 1, "card import <file|-> [--subject <subject>] [--dry-run]"); err != nil {
		return nil, err
	}
	subject, override := opt["subject"]
	if override {
		var err error
		if subject, err = text("subject", subject, 60, false); err != nil {
			return nil, err
		}
	}
	data, err := readCardFile(pos[0], x.in)
	if err != nil {
		return nil, err
	}
	rows, err := parseCards(data, pos[0], subject)
	if err != nil {
		return nil, err
	}
	_, dry := opt["dry-run"]
	var rev revision
	confirmed := 0
	for start := 0; start < len(rows); {
		var n, batch int
		// A conflict can change both the number of edits and their positions.
		next, err := x.changeCards(func(d *desk, now time.Time) ([]op, error) {
			ops, read, err := planCards(d, rows[start:], now, confirmed)
			n, batch = read, len(ops)
			if dry {
				return nil, err
			}
			return ops, err
		})
		if err != nil {
			var p *problem
			uncertain := batch > 0 && !dry && errors.As(err, &p) && (p.Code == "unconfirmed" || p.Exit == exitInternal)
			for i := start; i < len(rows); i++ {
				row := &rows[i]
				if row.Status == "skipped" {
					continue
				}
				if uncertain && i < start+n && (row.Status == "added" || row.Status == "restored") {
					row.Status = "unconfirmed"
				} else if rev == 0 && batch == 0 {
					row.Status = "blocked"
				} else {
					row.Status = "pending"
				}
				row.Reason = ""
			}
			return nil, &partialSave{err, importReport(rows, dry, rev)}
		}
		rev = next
		if dry {
			break
		}
		start += n
		confirmed += batch
	}
	return importReport(rows, dry, rev), nil
}
