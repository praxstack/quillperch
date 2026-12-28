package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	cardOver  = 253402300799999
	cardBatch = 64
	deskLimit = 4 << 20
)

type cardReview struct {
	Days int   `json:"days"`
	Due  int64 `json:"due"`
}

func reviewName(i int) string { return strconv.Itoa(7 + i) }

type listedCard struct {
	id, name string
	words    [3]string
}

// Sync pairs the second copy with the second copy, even if the first is
// retired. Cards from notes have their own source IDs and move separately.
func (d *desk) activeCards() []listedCard {
	sources := map[int]string{}
	for id, i := range d.CardSources {
		sources[i] = id
	}
	copies := map[[3]string]int{}
	var cards []listedCard
	for i, c := range d.Extra {
		if len(c) != 3 {
			continue
		}
		words, source, name := [3]string(c), sources[i], reviewName(i)
		copyNo := 0
		if source == "" {
			copies[words]++
			copyNo = copies[words]
		}
		if d.Reviews[name].Due == cardOver {
			continue
		}
		key, _ := json.Marshal([]any{words, source, copyNo})
		sum := sha256.Sum256(key)
		cards = append(cards, listedCard{hex.EncodeToString(sum[:16]), name, words})
	}
	return cards
}

func cmdCardList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "card list"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	cards, b := []map[string]string{}, strings.Builder{}
	for _, card := range d.activeCards() {
		c := card.words
		cards = append(cards, map[string]string{"id": card.id, "subject": c[0], "question": c[1], "answer": c[2]})
		b.WriteString(card.id + "  " + oneLine(c[0]) + ": " + oneLine(c[1]) + "\n      " + indent(c[2]) + "\n")
	}
	if len(cards) == 0 {
		b.WriteString("No cards of your own yet.")
	}
	return saved(d.Revision, b.String(), map[string]any{"cards": cards}), nil
}

// /state and the helper both use compact JSON with HTML escaping. The
// helper also drops the default awake setting on the next edit.
func (d *desk) cardEditSize() int {
	size := len(d.Raw)
	if d.Awake == "auto" {
		size -= len(`"awake":"auto",`)
	}
	return size
}

func (d *desk) gradeCard(name string, value cardReview) (op, int) {
	data, _ := json.Marshal(value)
	growth := len(data)
	if old, ok := d.Reviews[name]; ok {
		before, _ := json.Marshal(old)
		growth -= len(before)
	} else {
		growth += len(name) + 3 // quoted numeric key and colon
	}
	return op{"kind": "GradeCard", "name": name, "value": value}, growth
}

// A missing revision must not advance a batch of cards. Keep the check
// here so other commands keep accepting the same replies as before.
func (x *tool) changeCards(step func(*desk, time.Time) ([]op, error)) (revision, error) {
	writing := false
	rev, err := x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		ops, err := step(d, now)
		writing = len(ops) > 0
		return ops, false, err
	})
	if err == nil && writing && rev == 0 {
		return 0, &problem{exitUnsaved, "unconfirmed", "The app did not confirm the saved revision.", "Check the cards with pixel card list."}
	}
	return rev, err
}

type cardRemoval struct {
	id, subject string
	selected    map[string]bool
	batchIDs    []string
}

// Keep the original selection across retries. A shorter ID must never
// switch to another card, and a new card in the subject was not selected.
func (r *cardRemoval) batch(d *desk) ([]op, error) {
	cards := d.activeCards()
	if r.selected == nil {
		var ids []string
		for _, c := range cards {
			if r.subject == "" || c.words[0] == r.subject {
				ids = append(ids, c.id)
			}
		}
		if r.subject == "" {
			id, err := match(ids, r.id)
			if err != nil {
				return nil, err
			}
			ids = []string{id}
		}
		if len(ids) == 0 {
			return nil, refused("No cards have that subject.", "Check the subject with pixel card list.")
		}
		r.selected = map[string]bool{}
		for _, id := range ids {
			r.selected[id] = true
		}
	}
	r.batchIDs = nil
	var ops []op
	size, reviews := d.cardEditSize(), len(d.Reviews)
	for _, c := range cards {
		if !r.selected[c.id] {
			continue
		}
		edit, growth := d.gradeCard(c.name, cardReview{90, cardOver})
		if _, ok := d.Reviews[c.name]; !ok {
			if reviews > 0 {
				size++
			}
			reviews++
		}
		size += growth
		ops = append(ops, edit)
		r.batchIDs = append(r.batchIDs, c.id)
		if len(ops) == cardBatch {
			break
		}
	}
	if len(ops) == 0 && r.subject == "" {
		return nil, refused("That card is no longer on the desk.", "Check pixel card list.")
	}
	if size > deskLimit && size >= len(d.Raw) && len(ops) > 0 {
		return nil, refused("The reviews would take the desk over 4 MiB.", "Removing a card keeps its words on the desk.")
	}
	return ops, nil
}

func cmdCardRemove(x *tool, pos []string, opt map[string]string) (*answer, error) {
	subject, bySubject := opt["subject"]
	var r cardRemoval
	switch {
	case bySubject && len(pos) == 0:
		var err error
		if r.subject, err = text("subject", subject, 60, false); err != nil {
			return nil, err
		}
	case !bySubject && len(pos) == 1:
		r.id = pos[0]
	default:
		return nil, usage("Use pixel card remove <id> or pixel card remove --subject <subject>.")
	}
	removed := 0
	var rev revision
	for {
		next, err := x.changeCards(func(d *desk, _ time.Time) ([]op, error) {
			return r.batch(d)
		})
		if err != nil {
			if removed == 0 {
				return nil, err
			}
			report := saved(rev, fmt.Sprintf("Confirmed removal of %d cards.", removed), map[string]any{"removed": removed})
			return nil, &partialSave{err, report}
		}
		rev = next
		removed += len(r.batchIDs)
		for _, id := range r.batchIDs {
			delete(r.selected, id)
		}
		if len(r.selected) == 0 || len(r.batchIDs) < cardBatch {
			break
		}
	}
	message := fmt.Sprintf("Removed %d cards.", removed)
	if removed == 1 {
		message = "Removed one card."
	}
	return saved(rev, message, map[string]any{"removed": removed}), nil
}
