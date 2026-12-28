package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kindle-desk/panel/internal/store"
)

var errEdit = errors.New("edit does not fit the current desk")
var errSave = errors.New("save unavailable")
var errMoved = errors.New("the desk changed since it was read")

// Every writer other than the page uses apply: the control socket and sync.
// The edit runs against the newest desk and takes the next sequence number, so
// an open page notices and renumbers its own pending edit.
func (a *app) apply(ops []fields) (uint64, error) { return a.applyTo(0, ops) }

// applyTo refuses with errMoved unless the desk is still at revision base.
// Base 0 takes the newest desk, whatever it holds.
func (a *app) applyTo(base uint64, ops []fields) (uint64, error) {
	if len(ops) == 0 || len(ops) > 64 {
		return 0, errEdit
	}
	now := deskNow()
	rev, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
		if base != 0 && a.revision() != base {
			return nil, errMoved
		}
		next, ticks, ok := prepareEdits(state, ops)
		if !ok || !a.plausibleClock(state, ops, now) {
			return nil, errEdit
		}
		return next, a.rememberTicks("ticks.json", ticks)
	})
	if err == nil && confirmsClock(ops) {
		a.mu.Lock()
		a.anchorClock(now)
		a.mu.Unlock()
	}
	return rev, err
}

// update commits whatever change returns. An unchanged desk is not written.
func (a *app) update(change func(json.RawMessage) (json.RawMessage, error)) (uint64, error) {
	return a.updateNoting(change, nil)
}

// updateNoting calls note with the sequence number and digest of the coming
// save, just before it is written. Sync uses them after a crash to learn
// whether that save landed. A failed note cancels the save.
func (a *app) updateNoting(change func(json.RawMessage) (json.RawMessage, error), note func(seq uint64, digest string) error) (uint64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.updateLocked(change, note)
}

func (a *app) updateLocked(change func(json.RawMessage) (json.RawMessage, error), note func(uint64, string) error) (uint64, error) {
	select {
	case <-a.done:
		return 0, errSave
	default:
	}
	if a.db == nil || a.recovery != nil || !a.recheck() {
		return 0, errSave
	}
	v := a.db.View()
	r, ok := readRecord(v)
	if !ok {
		return 0, errSave
	}
	next, err := change(r.State)
	if err != nil {
		return 0, err
	}
	if !validDesk(next) {
		return 0, errEdit
	}
	next, filed, err := a.fileOld(r.State, next)
	if err != nil {
		return 0, errSave
	}
	if filed {
		defer a.announce() // the desk itself may stay the same
		a.yearsEdited = true
	}
	if string(canonicalState(next)) == string(canonicalState(r.State)) && !a.yearsEdited {
		return r.Revision, nil
	}
	rev, err := a.commitLocked(v, r, next, note)
	if err == nil {
		a.announce()
	}
	return rev, err
}

func (a *app) commitLocked(v store.Snapshot, r record, next json.RawMessage, note func(uint64, string) error) (uint64, error) {
	before := r.State
	seq := r.Sequence + 1
	id := secret()[:32] + ":" + decimal(seq)
	result, data, err := r.advance(next, id, seq, fingerprint(next), v.Generation, a.yearsEdited)
	if err != nil {
		return 0, errEdit
	}
	if note != nil {
		if err = note(seq, fingerprint(next)); err != nil {
			return 0, errSave
		}
	}
	if err = a.db.Commit(v.Generation, data); err != nil {
		landed := false
		if errors.Is(err, store.ErrRecovery) {
			var check error
			if landed, check = a.db.Reconcile(v.Generation, data); check != nil {
				a.uncertain = &store.Snapshot{Generation: v.Generation + 1, Payload: data}
			}
		}
		if !landed {
			return 0, errSave
		}
	}
	a.yearsEdited = false
	a.replaced.note(before, next)
	return result.Revision, nil
}

// advance builds the next stored record and its receipt. An edit of an archived
// day counts as one too, or a second writer would not notice it.
func (r *record) advance(state json.RawMessage, id string, seq uint64, digest string, generation uint64, edited bool) (receipt, []byte, error) {
	if edited || string(canonicalState(r.State)) != string(canonicalState(state)) {
		r.Revision++
		r.CapturedMs = time.Now().UnixMilli()
	}
	if r.StoreID == "" {
		r.StoreID = secret()
		r.LineageID = secret()
	}
	r.State = state
	r.Sequence = seq
	result := receipt{id, seq, r.Revision, generation + 1}
	r.Receipts = append(r.Receipts, accepted{result, digest})
	if len(r.Receipts) > receiptLimit {
		r.Receipts = r.Receipts[1:]
	}
	data, err := json.Marshal(r)
	return result, data, err
}

// changed returns a channel that closes on the next saved change. Take it
// before reading the revision, or a change in between is missed.
func (a *app) changed() <-chan struct{} {
	a.noticeMu.Lock()
	defer a.noticeMu.Unlock()
	if a.notice == nil {
		a.notice = make(chan struct{})
	}
	return a.notice
}

func (a *app) announce() {
	a.noticeMu.Lock()
	defer a.noticeMu.Unlock()
	if a.notice != nil {
		close(a.notice)
	}
	a.notice = make(chan struct{})
}

func (a *app) revision() uint64 {
	if a.db == nil {
		return 0
	}
	r, _ := readRecord(a.db.View())
	return r.Revision
}

// waitChange returns early when the desk differs from after.
func (a *app) waitChange(r *http.Request, after uint64, limit time.Duration) uint64 {
	return a.waitNews(r, after, limit, func() bool { return false })
}

// waitNews also returns early when other reports news of its own.
func (a *app) waitNews(r *http.Request, after uint64, limit time.Duration, other func() bool) uint64 {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		next := a.changed()
		if now := a.revision(); now != after || other() {
			return now
		}
		select {
		case <-next:
		case <-timer.C:
			return after
		case <-r.Context().Done():
			return after
		case <-a.done:
			return after
		case <-a.leaving:
			return after
		}
	}
}

// servePeer tells the page how sync is doing. With now it first tries a whole
// exchange, for a little under the five seconds a person is asked to wait.
func (a *app) servePeer(w http.ResponseWriter, r *http.Request, now bool) {
	done := false
	link := a.link()
	if now && link.now != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 4500*time.Millisecond)
		done = link.now(ctx)
		cancel()
	}
	last := int64(0)
	if link.status != nil {
		_, last = link.status()
	}
	w.Header().Set("Content-Type", "application/json")
	news := map[string]any{"peer": a.peerNews(), "last": last, "done": done}
	if a.dialing != nil {
		news["pair"] = true
	}
	json.NewEncoder(w).Encode(a.withNotesStatus(news))
}

// An open page always has a request waiting here, or soon sends the next one.
// That tells sync that the desk is on the screen.
func (a *app) look() {
	was := a.onScreen()
	now := time.Now()
	a.looked.Store(&now)
	if !was {
		a.announce()
	}
}

func (a *app) onScreen() bool {
	at := a.looked.Load()
	return at != nil && time.Since(*at) < 40*time.Second
}

var errEarlierPage = errors.New("an earlier page")

// pageBody fails at its end when another page took over while it was on its way.
type pageBody struct {
	io.ReadCloser
	current func() bool
}

func (b pageBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF && !b.current() {
		err = errEarlierPage
	}
	return n, err
}

// Requests that wait or carry pictures. They authenticate themselves and never
// hold a.mu while waiting, so saving is never blocked by a listener.
func (a *app) live(w http.ResponseWriter, r *http.Request, path string) bool {
	picture := r.Method == "GET" && len(path) > len("/v2/asset/") && path[:len("/v2/asset/")] == "/v2/asset/"
	post := r.Method == "POST" && (path == "/v2/connect" || path == "/v2/changes" || path == "/v2/asset" || path == "/v2/agenda" || path == "/v2/peer" || path == "/v2/pair")
	if !picture && !post {
		return false
	}
	a.mu.Lock()
	ok := a.hasCookie(r) && (a.grant == "" || a.headless) && a.recovery == nil
	if post {
		ok = ok && r.Header.Get("Origin") == "http://"+a.listenHost && r.Header.Get("X-Pixel") == a.write
	}
	a.mu.Unlock()
	if !ok {
		w.WriteHeader(403)
		return true
	}
	if post {
		r.Body = pageBody{r.Body, func() bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.hasCookie(r) && r.Header.Get("X-Pixel") == a.write
		}}
	}
	controller := http.NewResponseController(w)
	switch {
	case picture:
		data, err := getAsset(a.dir, path[len("/v2/asset/"):])
		if err != nil {
			w.WriteHeader(404)
			return true
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(data)
	case path == "/v2/connect":
		a.serveConnect(w, r)
	case path == "/v2/pair":
		a.servePair(w, r)
	case path == "/v2/peer":
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8))
		if err != nil {
			w.WriteHeader(413)
			return true
		}
		if string(body) == "report" || string(body) == "back" {
			a.usbAction(w, string(body))
			return true
		}
		if string(body) == "picture" {
			screen := a.link().screen
			if screen == nil {
				w.WriteHeader(403)
				return true
			}
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			if !screen(ctx) {
				w.WriteHeader(503)
				return true
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]bool{"sent": true})
			return true
		}
		a.servePeer(w, r, string(body) == "now")
	case path == "/v2/agenda":
		a.serveAgenda(w)
	case path == "/v2/asset":
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAsset))
		id, problem := putAsset(a.dir, body)
		if err != nil || problem != nil {
			w.WriteHeader(422)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"id": id})
	default:
		// The page may add the sync state and the number of the calendar copy it
		// shows, to hear when either changes.
		body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 48))
		known, rest, watching := strings.Cut(string(body), " ")
		shown, copied, reading := strings.Cut(rest, " ")
		calendars := func() string { return decimal(a.calendars.Load()) }
		after, err := strconv.ParseUint(known, 10, 64)
		if err != nil {
			w.WriteHeader(422)
			return true
		}
		a.look()
		defer a.look()
		// The read limit also ends the request once it passes.
		_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
		_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
		peer := a.peerNews
		now := a.waitNews(r, after, 20*time.Second, func() bool {
			return watching && peer() != shown || reading && calendars() != copied
		})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(a.withNotesStatus(map[string]any{"revision": decimal(now), "peer": peer(), "agenda": calendars()}))
	}
	return true
}

// refresh gives the current writer the newest desk without a new token.
func (a *app) refresh(w http.ResponseWriter) {
	if !a.recheck() {
		w.WriteHeader(503)
		return
	}
	r, ok := readRecord(a.db.View())
	if !ok {
		w.WriteHeader(503)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"revision": decimal(r.Revision), "sequence": decimal(r.Sequence), "state": r.State})
}
