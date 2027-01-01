package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kindle-desk/panel/internal/store"
)

const receiptLimit = 64

type receipt struct {
	ID         string `json:"id"`
	Seq        uint64 `json:"seq,string"`
	Revision   uint64 `json:"revision,string"`
	Generation uint64 `json:"generation,string"`
}
type accepted struct {
	Receipt receipt `json:"receipt"`
	Digest  string  `json:"digest"`
}
type record struct {
	CapturedMs int64           `json:"capturedMs,omitempty"`
	Protocol   int             `json:"protocol"`
	StoreID    string          `json:"storeId"`
	LineageID  string          `json:"lineageId"`
	Revision   uint64          `json:"revision,string"`
	Sequence   uint64          `json:"sequence,string"`
	Receipts   []accepted      `json:"receipts"`
	State      json.RawMessage `json:"state"`
}

var idPattern = regexp.MustCompile("^[0-9a-f]{32}:[1-9][0-9]{0,19}$")
var identityPattern = regexp.MustCompile("^[0-9a-f]{48}$")
var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func decimal(n uint64) string { return strconv.FormatUint(n, 10) }
func validID(id string, n uint64) bool {
	return idPattern.MatchString(id) && strings.HasSuffix(id, ":"+decimal(n))
}

// A legacy snapshot stays byte-for-byte unchanged until its first accepted
// command. Restores enter through the same path and never inherit receipts.
func readRecord(v store.Snapshot) (record, bool) {
	if checkDesk(v.Payload, true) {
		return record{Protocol: 1, Revision: v.Generation, State: v.Payload}, true
	}
	var r record
	if !store.ValidDocument(v.Payload) || json.Unmarshal(v.Payload, &r) != nil || r.Protocol != 1 || r.CapturedMs < 0 || r.CapturedMs >= 253402300800000 ||
		!identityPattern.MatchString(r.StoreID) || !identityPattern.MatchString(r.LineageID) ||
		r.Sequence == 0 || r.Sequence >= v.Generation || r.Revision == 0 || r.Revision > v.Generation ||
		uint64(len(r.Receipts)) != min(r.Sequence, uint64(receiptLimit)) || !checkDesk(r.State, true) {
		return record{}, false
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, v.Payload) {
		return record{}, false
	}
	previous := uint64(0)
	for i, item := range r.Receipts {
		x := item.Receipt
		age := uint64(len(r.Receipts) - 1 - i)
		if x.Seq != r.Sequence-age || x.Generation != v.Generation-age || !validID(x.ID, x.Seq) ||
			x.Revision == 0 || x.Revision > x.Generation || (i > 0 && (x.Revision < previous || x.Revision-previous > 1)) ||
			!digestPattern.MatchString(item.Digest) {
			return record{}, false
		}
		previous = x.Revision
	}
	return r, previous == r.Revision
}

type fields map[string]json.RawMessage

func (m fields) exact(keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if m[k] == nil {
			return false
		}
	}
	return true
}
func number(raw json.RawMessage) (uint64, bool) {
	s, ok := deskString(raw)
	n, e := strconv.ParseUint(s, 10, 64)
	return n, ok && e == nil && s == decimal(n) && n != 0
}
func canonicalState(raw []byte) []byte {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return b
}

// Preserve the exact proposed bytes across repeated directory sync failures.
// In particular, a first edit contains newly generated lineage identifiers.
func (a *app) recheck() bool {
	if a.uncertain == nil {
		return true
	}
	if _, err := a.db.Reconcile(a.uncertain.Generation-1, a.uncertain.Payload); err != nil {
		return false
	}
	a.uncertain = nil
	return true
}

func (a *app) command(w http.ResponseWriter, body []byte) {
	var c fields
	if !store.ValidDocument(body) || !deskDecode(body, &c) || !c.exact("id", "seq", "baseRevision", "kind", "args") {
		w.WriteHeader(422)
		return
	}
	id, _ := deskString(c["id"])
	seq, ok := number(c["seq"])
	base, valid := number(c["baseRevision"])
	if !ok || !valid || !validID(id, seq) {
		w.WriteHeader(422)
		return
	}
	if !a.recheck() {
		w.WriteHeader(503)
		return
	}
	v := a.db.View()
	r, ok := readRecord(v)
	if !ok {
		w.WriteHeader(503)
		return
	}
	digest := fingerprint(body)
	for _, entry := range r.Receipts {
		if entry.Receipt.ID == id {
			if entry.Digest != digest {
				w.WriteHeader(409)
				return
			}
			json.NewEncoder(w).Encode(entry.Receipt)
			return
		}
	}
	if seq != r.Sequence+1 || base != r.Revision || v.Generation == math.MaxUint64 {
		w.WriteHeader(409)
		return
	}
	var ops []fields
	if !deskEnum(c["kind"], "Commit") || !deskDecode(c["args"], &ops) || len(ops) == 0 || len(ops) > 64 {
		w.WriteHeader(422)
		return
	}
	state, ticks, ok := prepareEdits(r.State, ops)
	if !ok {
		w.WriteHeader(422)
		return
	}
	now := deskNow()
	if !a.plausibleClock(r.State, ops, now) {
		w.WriteHeader(http.StatusLocked)
		return
	}
	if a.rememberTicks("ticks.json", ticks) != nil {
		w.WriteHeader(503)
		return
	}
	before := r.State
	state, filed, err := a.fileOld(r.State, state)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	a.yearsEdited = a.yearsEdited || filed
	result, data, err := r.advance(state, id, seq, digest, v.Generation, a.yearsEdited)
	if err != nil {
		w.WriteHeader(422)
		return
	}
	acknowledge := func() {
		a.yearsEdited = false
		a.replaced.note(before, state, ops...)
		a.announce()
		if confirmsClock(ops) {
			a.anchorClock(now)
		}
		json.NewEncoder(w).Encode(result)
	}
	if err = a.db.Commit(v.Generation, data); err != nil {
		if errors.Is(err, store.ErrRecovery) {
			landed, check := a.db.Reconcile(v.Generation, data)
			if check == nil && landed {
				acknowledge()
				return
			}
			if check != nil {
				a.uncertain = &store.Snapshot{Generation: v.Generation + 1, Payload: data}
				err = check
			}
		}
		switch {
		case errors.Is(err, store.ErrConflict):
			w.WriteHeader(409)
		case errors.Is(err, store.ErrInvalid):
			w.WriteHeader(422)
		default:
			w.WriteHeader(503)
		}
		return
	}
	acknowledge()
}

func confirmsClock(ops []fields) bool {
	for _, op := range ops {
		if deskEnum(op["kind"], "HoldClock") && string(op["value"]) == "false" {
			return true
		}
	}
	return false
}

func (a *app) anchorClock(now time.Time) {
	a.clockBase = now
	a.wallBase = now.UnixMilli()
	a.uptimeBase = readerUptime()
}

// Use the same independent time source for the page and every writer.
func (a *app) clockChanged(now time.Time) bool {
	projected := now.UnixMilli()
	if !a.clockBase.IsZero() {
		projected = a.wallBase + now.Sub(a.clockBase).Milliseconds()
		if up := readerUptime(); a.uptimeBase != 0 && up > 0 && up >= a.uptimeBase {
			projected = a.wallBase + up - a.uptimeBase
		}
	}
	delta := now.UnixMilli() - projected
	return delta > 60000 || delta < -60000 ||
		((delta > 2000 || delta < -2000) && time.UnixMilli(projected).In(now.Location()).Format(time.DateOnly) != now.Format(time.DateOnly))
}

// Use the device clock, never the submitted timestamp, as the upper bound.
// Queued edits may legitimately arrive late. Check each operation, including
// intermediate stamps that are overwritten before the final snapshot.
func (a *app) plausibleClock(raw []byte, ops []fields, now time.Time) bool {
	var s fields
	if !deskDecode(raw, &s) {
		return false
	}
	var stamp, deadline int64
	deskDecode(s["lastTrustedMs"], &stamp)
	deskDecode(s["end"], &deadline)
	unstable := a.clockChanged(now)
	// NextDay may precede the confirmation in the same atomic edit.
	held := string(s["clockHold"]) == "true"
	confirming := confirmsClock(ops)
	if confirming && !held {
		return false
	}
	unstable = (unstable || held) && !confirming
	timerSeen := false
	for _, op := range ops {
		kind, _ := deskString(op["kind"])
		switch kind {
		case "NextDay":
			if unstable || !deskEnum(op["value"], now.Format(time.DateOnly)) {
				return false
			}
		case "SampleClock":
			if !deskDecode(op["value"], &stamp) || stamp > now.UnixMilli() {
				return false
			}
		case "Start", "Finish", "Pause", "Reset", "Follow":
			if timerSeen {
				return false
			}
			timerSeen = true
			var left, end int64
			deskDecode(op["left"], &left)
			deskDecode(op["end"], &end)
			switch kind {
			case "Follow":
				start := end - left*1000
				if unstable || now.UnixMilli() < stamp-60000 ||
					(end != 0 && (start > now.UnixMilli() || now.UnixMilli()-start > 60000)) {
					return false
				}
			case "Start":
				// Rendering can take time between the tick and the tap handler.
				start := end - left*1000
				if unstable || start > now.UnixMilli() || now.UnixMilli()-start > 60000 || start < stamp || start-stamp > 5000 {
					return false
				}
			case "Pause":
				if deadline-left*1000 > now.UnixMilli() {
					return false
				}
			case "Finish":
				if op["id"] != nil {
					// confirm checks the block's own end.
					if unstable {
						return false
					}
					continue
				}
				if unstable || deadline > now.UnixMilli() {
					return false
				}
				date := time.UnixMilli(deadline).In(now.Location()).Format(time.DateOnly)
				if !deskEnum(op["day"], "", date) {
					return false
				}
			}
		}
	}
	return true
}
