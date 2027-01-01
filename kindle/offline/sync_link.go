package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kindle-desk/panel/internal/store"
)

var errClock = errors.New("the clocks of the two devices differ")
var errRefused = errors.New("one device cannot read the other's desk")
var errUnknown = errors.New("the last shared desk is not known here")

// syncLink remembers what both desks last agreed on. Every answer that changes
// it takes the next number, N, and the reader repeats the number of the last
// answer it took in. The contents alone cannot tell two answers apart: a desk
// can return to an earlier state.
//
// The Mac does the merging, so it also keeps the contents: Seen is the last
// reader desk it took in and Sent is the desk it answered with. The reader's
// next request shows which of the two it started from: it carries N if the
// answer arrived, and From if it was lost. A reader with no link names its first
// meeting with a random Base, or two first meetings would look like one that
// was repeated.
type syncLink struct {
	Peer  string   `json:"peer"`
	Own   string   `json:"own"`
	Other string   `json:"other,omitempty"`
	N     uint64   `json:"n,string"`
	From  uint64   `json:"from,string"`
	Base  string   `json:"base"`
	Seen  deskCopy `json:"seen"`
	Sent  deskCopy `json:"sent"`
	Saved saveMark `json:"saved"`             // the reader's save that held Seen
	Last  fields   `json:"choices,omitempty"` // compatible values for older peers
	// How the reader knows Last. An older build leaves it out when it saves.
	Choices string `json:"choicesFrom,omitempty"`
	Timer   fields `json:"timer,omitempty"` // on the reader: the last agreed timer
	// On the Mac, a full-list reply omits captures from both Sent and Seen.
	HeldCaptures json.RawMessage `json:"heldCaptures,omitempty"`
	// The save this link was made after. A desk that lacks it is an older copy
	// put back by hand, and what it lacks was not deleted.
	Seq    uint64 `json:"seq,string"`
	Digest string `json:"digest,omitempty"`
	// The devices were paired again since this link last moved. What the
	// desks remember of each other still holds. Each keeps a copy of its own
	// desk before the next joining, as at a first meeting.
	Again bool `json:"again,omitempty"`
}

// saveMark names one save of a desk.
type saveMark struct {
	Seq    uint64 `json:"seq,string"`
	Digest string `json:"digest,omitempty"`
}

func (l syncLink) after(seq uint64, digest string) syncLink {
	l.Seq, l.Digest = seq, digest
	return l
}

func (l syncLink) covers(r record) bool {
	for _, entry := range r.Receipts {
		if entry.Receipt.Seq == l.Seq {
			return entry.Digest == l.Digest
		}
	}
	return r.Sequence >= l.Seq
}

// Saving a merged desk and moving the link are two writes. Next is written
// first and names the save it belongs to, so a crash in between is resolved by
// looking for that save.
type syncFile struct {
	Pending string    `json:"pending,omitempty"` // one replaceable copy until the link advances
	Version int       `json:"version"`
	Link    syncLink  `json:"link"`
	Next    *syncLink `json:"next,omitempty"`
	Seq     uint64    `json:"seq,omitempty,string"`
	Digest  string    `json:"digest,omitempty"`
}

// editLog is the desk as last looked at, with the time of each edit in it. It
// stays outside the desk and outside every backup.
type editLog struct {
	Desk  deskCopy `json:"desk"`
	Edits edits    `json:"edits"`
	Save  syncLink `json:"save"` // only Seq and Digest: the save looked at
}

type syncState struct {
	a    *app
	peer string
	home string     // the private folder that holds the key
	sent []saveMark // saves the Mac may have seen since its last answer
	mu   sync.Mutex // held for a whole exchange. Taken before editMu.
	file syncFile

	editMu sync.Mutex // taken before a.mu
	log    editLog
	stored string // the desk in edited.json
}

func openSync(a *app, p *peer) *syncState {
	s := &syncState{a: a, peer: fingerprint(p.pinned), home: p.home}
	if raw, err := readTransfer(s.path("sync.json")); err != nil || json.Unmarshal(raw, &s.file) != nil || s.file.Version != 1 {
		s.file = syncFile{}
	}
	if raw, err := readTransfer(s.path("edited.json")); err == nil {
		if json.Unmarshal(raw, &s.log) != nil || s.log.Desk.ID == "" || shared(s.log.Desk.State).ID != s.log.Desk.ID {
			s.log = editLog{}
		}
		s.stored = s.log.Desk.ID
	}
	before := string(encoded(s.file))
	// An older copy was put back by hand. When its values were chosen is not
	// known, only that it was before anything the other device still has.
	// The save named by Next was the very next one, so a crash loses only that.
	if r, err := a.current(); err == nil && (!s.file.Link.covers(r) || r.Sequence+1 < s.file.Seq) {
		s.file = syncFile{Link: syncLink{Peer: s.file.Link.Peer, Own: s.file.Link.Own, N: s.file.Link.N}}
		s.log.Desk = shared(r.State)
		s.log.Edits = edits{Ms: map[string]int64{"": 0}, Ended: s.log.Edits.Ended, Cut: s.log.Edits.Cut}
	} else if err == nil && !s.log.Save.covers(r) {
		// Only saves made since the last sync are gone, as after a power cut.
		// The other device never saw them, so the link still holds.
		s.lose(shared(r.State))
	}
	// Write it down now, while the last saves of that copy still show.
	if _, err := s.settle(); err == nil && string(encoded(s.file)) != before {
		_ = s.save(s.file)
	}
	return s
}

func (s *syncState) path(name string) string { return filepath.Join(s.a.dir, name) }

func (s *syncState) save(file syncFile) error {
	file.Version = 1
	return replaceFile(s.path("sync.json"), encoded(file))
}

// current reads the newest saved desk, or fails while a save is unresolved.
func (a *app) current() (record, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil || a.recovery != nil || !a.recheck() {
		return record{}, errSave
	}
	r, ok := readRecord(a.db.View())
	if !ok {
		return record{}, errSave
	}
	return r, nil
}

// settle finishes an interrupted save and drops a link to some other desk, for
// example after a backup was restored in place.
func (s *syncState) settle() (record, error) {
	r, err := s.a.current()
	if err != nil {
		return r, err
	}
	if s.file.Next != nil {
		landed := r.Sequence >= s.file.Seq
		for _, entry := range r.Receipts {
			if entry.Receipt.Seq == s.file.Seq {
				landed = entry.Digest == s.file.Digest
			}
		}
		if landed {
			s.finishCopy()
			s.file.Link = *s.file.Next
		}
		s.file.Next = nil
	}
	link := s.file.Link
	if link.Peer == "" || (link.Own != "" && link.Own != r.LineageID) || !link.covers(r) {
		s.file = syncFile{Link: syncLink{Peer: s.peer, N: link.N}}
	} else if link.Peer != s.peer {
		// A new key, not a new desk. Dropping the link here made a new pairing
		// a first meeting, where the Kindle's older values beat newer ones on
		// the Mac. Whether the other desk is still the same one is checked
		// when it speaks: by its lineage on the Mac, by the base it names.
		s.file.Link.Peer, s.file.Link.Again = s.peer, true
	}
	s.file.Link.Own = r.LineageID
	return r, nil
}

// commit saves the desk that change returns and moves the link with it. The
// saved desk keeps the times the merge gave it: a sync save is not an edit.
func (s *syncState) commit(next syncLink, change func(json.RawMessage, edits) (merged, error)) error {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	noted := false
	var result merged
	_, err := s.a.updateNoting(func(state json.RawMessage) (json.RawMessage, error) {
		s.note(shared(state), time.Now().UnixMilli())
		var err error
		result, err = change(state, s.log.Edits)
		return result.State, err
	}, func(seq uint64, digest string) error {
		noted = true
		next = next.after(seq, digest)
		s.file.Next, s.file.Seq, s.file.Digest = &next, seq, digest
		return s.save(s.file)
	})
	if err != nil {
		if noted {
			if _, e := s.settle(); e == nil {
				_ = s.save(s.file)
			}
		}
		return err
	}
	s.log.Desk, s.log.Edits = shared(result.State), result.Edits
	if !noted {
		return s.record(next, s.log.Save)
	}
	s.finishCopy()
	s.file = syncFile{Link: next}
	s.log.Save = syncLink{}.after(next.Seq, next.Digest)
	return nil
}

// move records a new link without a desk change. The watcher may be looking at
// a newer save right now, so take the last one it finished.
func (s *syncState) move(next syncLink) error {
	s.editMu.Lock()
	seen := s.log.Save
	s.editMu.Unlock()
	return s.record(next, seen)
}

// record writes down a link that names the save last seen.
func (s *syncState) record(next, seen syncLink) error {
	old := s.file.Link
	if string(encoded(next.after(old.Seq, old.Digest))) == string(encoded(old)) {
		return nil
	}
	next = next.after(seen.Seq, seen.Digest)
	if err := s.save(syncFile{Link: next}); err != nil {
		return err
	}
	s.finishCopy()
	s.file = syncFile{Link: next}
	return nil
}

// observe returns the shared desk and when a person last changed each part.
func (s *syncState) observe() (deskCopy, edits, error) {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	r, err := s.a.current()
	if err != nil {
		return deskCopy{}, edits{}, err
	}
	s.log.Save = syncLink{}
	if n := len(r.Receipts); n > 0 {
		s.log.Save = s.log.Save.after(r.Sequence, r.Receipts[n-1].Digest)
	}
	now := shared(r.State)
	s.note(now, r.CapturedMs)
	return now, s.log.Edits.copied(), nil
}

// note times the parts that differ from the desk last looked at. Opening the
// desk, half-typed text and the midnight rollover change none, or the device
// opened last would win every conflict.
func (s *syncState) note(now deskCopy, ms int64) {
	old := s.log.Desk
	if now.ID == old.ID {
		return
	}
	s.log.Desk = now
	var a, b fields
	if !deskDecode(old.State, &a) || !deskDecode(now.State, &b) {
		// When a desk seen for the first time was edited is not known. Its last
		// save may have been no edit at all.
		s.log.Edits = edits{Ms: map[string]int64{"": 0}}
		return
	}
	day, _ := deskString(b["day"])
	next := s.log.Edits.rolled(a, day)
	before := units(rolled(a, day))
	// Freeze the old whole-plan time for untouched slots before advancing it.
	if before["tomorrow"] != nil {
		for i := 0; i < 4; i++ {
			next.Ms[planUnit(i)] = next.at(planUnit(i))
		}
	}
	for unit, value := range units(b) {
		// A timer that ran out keeps the time it was started, or it would undo
		// a timer started since on the other device.
		if !same(before[unit], value) && (unit != "timer" || !ranOut(a, b)) {
			next.Ms[unit] = ms
			if strings.HasPrefix(unit, "task") {
				next.For[unit] = day
			}
		}
	}
	if end := integer(a["end"]); end > 0 && integer(b["end"]) != end && string(a["rest"]) != "true" {
		counted := !same(a["history"], b["history"])
		next.ended(end, counted)
		if !counted && !ranOut(a, b) && ms < end {
			next.Cut[strconv.FormatInt(end, 10)] = true
			newestEnds(next.Cut)
		}
	}
	s.log.Edits = next
}

// lose forgets when the parts were edited whose logged values the desk no
// longer has. Every other time still stands. Throwing them all away made each
// edit saved while apart lose to an older value on the other device.
func (s *syncState) lose(now deskCopy) {
	if now.ID == s.log.Desk.ID {
		return
	}
	var a, b fields
	if deskDecode(s.log.Desk.State, &a) && deskDecode(now.State, &b) {
		next, before := s.log.Edits.copied(), units(a)
		for unit, value := range units(b) {
			if !same(before[unit], value) {
				next.Ms[unit] = 0
				delete(next.For, unit)
			}
		}
		s.log.Edits = next
	} else {
		s.log.Edits = edits{Ms: map[string]int64{"": 0}, Ended: s.log.Edits.Ended, Cut: s.log.Edits.Cut}
	}
	s.log.Desk = now
}

// remember keeps the times of edits made while the devices are apart.
func (s *syncState) remember() {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	if s.log.Desk.ID != s.stored && replaceFile(s.path("edited.json"), encoded(s.log)) == nil {
		s.stored = s.log.Desk.ID
	}
}

// watch follows every save until the desk closes.
func (s *syncState) watch(stop <-chan struct{}, apart func() bool) {
	defer s.remember()
	for {
		next := s.a.changed()
		if _, _, err := s.observe(); err == nil && apart() {
			s.remember()
		}
		select {
		case <-next:
		case <-stop:
			return
		}
	}
}

func deskToday() string { return deskNow().Format(time.DateOnly) }

// early is the page's rule in guard.js. A flight west leaves the desk one day
// ahead of the clock. Further ahead, or with a clock that went back, it is wrong.
func early(m fields) bool {
	day, _ := deskString(m["day"])
	now := deskNow()
	return day > now.AddDate(0, 0, 1).Format(time.DateOnly) ||
		(day > now.Format(time.DateOnly) && now.UnixMilli() < integer(m["lastTrustedMs"])-60000)
}

// ready refuses a desk the page would hold back. Adopting it would trip the
// clock guard there.
func ready(state json.RawMessage) error {
	var m fields
	deskDecode(state, &m)
	if early(m) || string(m["clockHold"]) == "true" {
		return errClock
	}
	return nil
}

type syncRequest struct {
	Trouble string          `json:"trouble,omitempty"` // why the last answer was not taken: copy or update
	Ticks   []string        `json:"yesterday,omitempty"`
	Session string          `json:"session"`
	Began   int64           `json:"began"` // when the session began, on the reader's clock
	Turn    uint64          `json:"turn"`
	Now     int64           `json:"now"`
	Lineage string          `json:"lineage"`
	N       uint64          `json:"n,string"` // the last answer the reader took in
	Base    string          `json:"base"`
	Saves   []saveMark      `json:"saves"` // the reader's latest saves, newest first
	ID      string          `json:"id"`
	State   json.RawMessage `json:"state,omitempty"`
	Edits   edits           `json:"edits"`
	Agenda  string          `json:"agenda"`
	Wait    bool            `json:"wait"`
	Archive *string         `json:"archive,omitempty"` // the last digest of the Mac's year files that the reader heard
	awakeOK bool
	reads   bool // the reader knows every timer
	knows   string
}

type syncReply struct {
	CapturesFull bool            `json:"capturesFull,omitempty"`
	Now          int64           `json:"now"`
	N            uint64          `json:"n,string"`
	ID           string          `json:"id"`
	State        json.RawMessage `json:"state,omitempty"`
	Edits        edits           `json:"edits"`
	Kept         []string        `json:"kept,omitempty"`
	Agenda       string          `json:"agenda"`
	Want         []string        `json:"want,omitempty"`
	Addresses    []string        `json:"addresses,omitempty"`
	Archive      string          `json:"archive,omitempty"` // names the years beside the Mac's desk
}

// answer is the desk both devices hold from here on.
type answer struct {
	deskCopy
	N            uint64
	Edits        edits
	Left         bool // something did not fit
	CapturesFull bool
}

// exchange takes in the reader's desk. The caller holds s.mu.
func (s *syncState) exchange(q syncRequest) (answer, error) {
	r, err := s.settle()
	if err != nil {
		return answer{}, err
	}
	own, edited, err := s.observe()
	if err != nil {
		return answer{}, err
	}
	if shared(r.State).ID != own.ID {
		return answer{}, errAgain // edited between the two reads
	}
	if err = ready(r.State); err != nil {
		return answer{}, err
	}
	if !readable(r.State, q.knows) {
		return answer{}, errEdit
	}
	link := s.file.Link
	if link.Other != "" && link.Other != q.Lineage {
		link = syncLink{Peer: s.peer, N: link.N}
	}
	var base deskCopy
	arrived := q.N != 0 && q.N == link.N && q.Base == link.Sent.ID
	// A reader without the save that was seen here went back to an older copy.
	// It did not delete what it lacks.
	lost := !arrived && q.N == link.From && q.Base == link.Base && q.Base != "" && link.Seen.ID != "" && slices.Contains(q.Saves, link.Saved)
	if arrived {
		base = link.Sent
	} else if lost {
		base = link.Seen
	}
	theirs := deskCopy{q.ID, q.State}
	if q.State == nil {
		if theirs = base; base.ID != q.ID || q.ID == "" {
			return answer{}, errUnknown
		}
	} else if shared(q.State).ID != q.ID || !validDesk(q.State) {
		return answer{}, errEdit
	}
	hide, whole := withhold(q.reads, own.State, timerPart(base.State), timerPart(theirs.State)), own.ID
	hide.hideAwake = !q.awakeOK
	if base.State != nil && (link.Last == nil || q.knows != announced) {
		link.recoverChoices(base.State)
	}
	hide.limit(q.knows, link.Last)
	own = shared(hide.outgoing(own.State))
	s.a.setTimerHeld(hide.on)
	if err = ready(theirs.State); err != nil {
		return answer{}, err
	}
	if s.a.connectors != nil {
		ids := q.Ticks
		if len(ids) > maxTicks || slices.ContainsFunc(ids, func(id string) bool { return !digestPattern.MatchString(id) }) {
			ids = nil
		}
		var reader fields
		deskDecode(theirs.State, &reader)
		now := deskNow()
		if d, _ := deskString(reader["day"]); d < now.Format(time.DateOnly) && d >= now.AddDate(0, 0, -tickDays).Format(time.DateOnly) {
			ids = append(ids, tickIDs(reader)...)
		}
		if err := s.a.rememberTicks("reader-ticks.json", ids); err != nil {
			return answer{}, errSave
		}
	}
	if theirs.ID == base.ID && own.ID == link.Sent.ID {
		// Nothing new on either side since the last answer.
		return answer{deskCopy: own, N: link.N, Edits: hide.wireEdits(r.State, edited)}, nil
	}
	next := syncLink{Peer: s.peer, Own: r.LineageID, Other: q.Lineage, N: max(link.N, q.N) + 1, From: q.N, Base: q.Base, Seen: theirs, Sent: own}
	if len(q.Saves) > 0 {
		next.Saved = q.Saves[0]
	}
	// Neither side remembers the other. If one does, its times still count.
	never := base.ID == "" && link.Seen.ID == "" && !(syncLink{Base: q.Base}).met()
	if base.ID == "" || s.file.Link.Again {
		if err = s.keepCopy(r.State); err != nil {
			return answer{}, err
		}
	}
	if theirs.ID == base.ID || (theirs.ID == own.ID && edited.alike(q.Edits)) {
		next.Last = link.rememberChoices(own.State)
		return answer{deskCopy: own, N: next.N, Edits: hide.wireEdits(r.State, edited)}, s.move(next)
	}
	// A rollback can leave a richer base than either projected desk. In
	// particular, merging two absent lists must not create an empty list.
	mergeBase := base.State
	if link.HeldCaptures != nil || len(hide.omit) > 0 || len(hide.choices) > 0 {
		var before fields
		if deskDecode(base.State, &before) {
			if link.HeldCaptures != nil {
				before["captures"] = link.HeldCaptures
			}
			hide.project(before)
			mergeBase = encoded(before)
		}
	}
	incoming := theirs.State
	if lost {
		incoming = retryCaptures(incoming, link.Sent.State)
	}
	result := mergeMeeting(mergeBase, own.State, incoming, edited, q.Edits, never)
	next.Sent = shared(result.State)
	if result.CapturesFull {
		// Neither a lost answer nor a confirmed one agrees on a partial list.
		var before fields
		deskDecode(mergeBase, &before)
		next.HeldCaptures = before["captures"]
		hide.omit = append(hide.omit, "captures")
		next.Sent = withoutCaptures(next.Sent)
		next.Seen = withoutCaptures(theirs)
		if arrived && next.Sent.ID == base.ID && next.Seen.ID == base.ID && withoutCaptures(own).ID == base.ID {
			return answer{deskCopy: base, N: link.N, Edits: hide.wireEdits(r.State, edited), CapturesFull: true}, nil
		}
	}
	next.Last = link.rememberChoices(next.Sent.State)
	err = s.commit(next, func(state json.RawMessage, now edits) (merged, error) {
		// An edit slipped in since the desk was read. Start over.
		if shared(state).ID != whole {
			return merged{}, errAgain
		}
		// A draft may have changed without changing the shared desk.
		result.State = overlay(state, result.State)
		result = hide.restore(state, result, now, q.Edits)
		if err := storeYears(s.a.dir, result.Old); err != nil {
			return result, err
		}
		return result, s.a.keepLeft(own, theirs, result.Left)
	})
	if err == nil && base.ID == "" {
		s.remember()
	}
	return answer{deskCopy: next.Sent, N: next.N, Edits: hide.wireEdits(r.State, result.Edits),
		Left: len(result.Left) > 0, CapturesFull: result.CapturesFull}, err
}

var errAgain = errors.New("the desk changed during the exchange")

const firstBase = "first-"

// met reports whether the reader has taken in an answer of this Mac.
func (l syncLink) met() bool { return l.Base != "" && !strings.HasPrefix(l.Base, firstBase) }

var errCopy = errors.New("no copy of the desk could be kept")

// Keep the pending name across restarts. Only this meeting can replace
// it. Old copies, including ones made before this scheme, are never scanned.
func (s *syncState) pendingPath() string {
	return filepath.Join(s.home, "before-pending-"+fingerprint([]byte(s.file.Pending+"-"+s.peer))+".json")
}

func (s *syncState) finishCopy() {
	if s.file.Pending != "" {
		// Give it a permanent name in case an old sync.json is put back by hand.
		// Even if the rename fails the link no longer names this slot.
		_ = store.Rename(s.pendingPath(), filepath.Join(s.home, "before-"+secret()+"-"+s.peer[:12]+".json"))
		s.file.Pending = ""
	}
}

func (s *syncState) keepCopy(state json.RawMessage) error {
	if !privateHome(s.home) {
		return errCopy
	}
	if s.file.Pending == "" {
		next := s.file
		next.Pending = secret()
		if s.save(next) != nil {
			return errCopy
		}
		s.file = next
	}
	path := s.pendingPath()
	if _, saved, err := inspectDesk(path); err == nil && string(canonicalState(saved)) == string(canonicalState(state)) {
		return nil
	}
	data, err := portableBytes(state, time.Now())
	if err != nil || freeSpace(s.home) < uint64(len(data))+spareSpace || replaceFile(path, data) != nil {
		return errCopy
	}
	if seen, _, err := inspectDesk(path); err != nil || seen.Digest != fingerprint(data) {
		return errCopy
	}
	return nil
}

// The volume with the key also holds the settings of the reader itself.
const spareSpace = 1 << 20

var freeSpace = func(dir string) uint64 {
	free, _ := freeBytes(dir)
	return free
}

// saves lists what the desk was lately saved as. The Mac looks for the save it
// saw last. Half-typed text is saved often, so the ones sent stay on the list.
func (s *syncState) saves(r record) []saveMark {
	list := []saveMark{}
	for i := len(r.Receipts) - 1; i >= 0; i-- {
		list = append(list, saveMark{r.Receipts[i].Receipt.Seq, r.Receipts[i].Digest})
	}
	if uint64(len(list)) == r.Sequence {
		list = append(list, saveMark{})
	}
	if !slices.Contains(s.sent, list[0]) {
		s.sent = append(s.sent, list[0])
		s.sent = s.sent[max(0, len(s.sent)-4*receiptLimit):]
	}
	return append(list, s.sent...)
}

// begin names a first meeting. The name is saved before it is used.
func (s *syncState) begin() error {
	if s.file.Link.Base != "" {
		return nil
	}
	next := s.file
	next.Link.Base = firstBase + secret()[:32]
	if err := s.save(next); err != nil {
		return err
	}
	s.file = next
	return nil
}

// adopt takes the Mac's answer. Only the Mac merges: if the desk has changed
// since it was sent, the answer counts as lost and the new desk is sent.
func (s *syncState) adopt(sent string, got answer, hide withheld) error {
	if err := ready(got.State); err != nil {
		return err
	}
	next := s.file.Link
	first := !next.met()
	next.Again = false
	next.Last, next.Choices = next.rememberChoices(got.State), choicesAgreed
	next.Base, next.N, next.Timer = got.ID, got.N, timerPart(got.State)
	err := s.commit(next, func(state json.RawMessage, now edits) (merged, error) {
		if shared(state).ID != sent {
			return merged{}, errAgain
		}
		// The request may still use an ID the Mac just reassigned.
		own := retryCaptures(hide.outgoing(state), got.State)
		result := takeAnswer(own, got.State, now, got.Edits)
		return hide.restore(state, result, now, got.Edits), storeYears(s.a.dir, result.Old)
	})
	if err == nil {
		s.sent = nil
		if first {
			s.remember()
		}
	}
	return err
}
