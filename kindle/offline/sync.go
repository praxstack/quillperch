package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kindle-desk/panel/internal/store"
)

// The Mac listens and merges. The reader dials out, sends its desk when it
// changes and otherwise leaves one request open until the Mac has news.
//
// Every answer wakes the reader's radio, so an idle request stays open for
// minutes. Edits do not wait for it: news on the Mac answers it at once and an
// edit on the reader cancels it.
const syncWait = 5 * time.Minute

// Two desks that meet may both be full, and they are trimmed only after they
// have agreed on one that holds everything.
const syncBody = 12 << 20
const maxSkew = 45 * time.Second

// A held up request is minutes old at most, so only recent sessions matter.
const maxRetired = 64

// Between a request and its answer the reader checks this often that the Mac
// is still there. A vanished Mac is noticed within about four minutes, or at
// once when something is edited here.
const syncProbe = 2 * time.Minute

// While the desk is on the reader's screen, a Mac that is back should show
// within 15 seconds. Then the reader looks for it this often, and notices a
// dead connection within about as long.
const syncLook = 10 * time.Second

const clockDoubt = time.Minute

// skewed returns how far another clock is off. Up to a second it cannot be told
// from the time the message took, and correcting it would only add that error.
func skewed(ms int64) int64 {
	if ms > -1000 && ms < 1000 {
		return 0
	}
	return ms
}

// clockHeader carries the Mac's time in the answer to a short request. With a
// desk it carries the lead that the reader found from those answers. One
// message cannot tell a clock difference from a late start, such as a radio
// that was asleep. Older builds send neither, and then it has to do.
const clockHeader = "X-Pixel-Clock"

// lead is the least and the most, in milliseconds, that the Mac's clock can be
// ahead of the reader's. A message to the Mac limits the most, because it
// cannot arrive before it was sent. A message from the Mac limits the least.
type lead struct{ least, most int64 }

func (l lead) and(m lead) lead { return lead{max(l.least, m.least), min(l.most, m.most)} }

// possible is false when one of the clocks was set between the messages.
func (l lead) possible() bool { return l.least <= l.most }

// likely is no difference where every message allows that or it stays under a
// second, see skewed. Otherwise it is the middle, which is never far off.
func (l lead) likely() int64 {
	if l.least <= 0 && l.most >= 0 || skewed(l.least) == 0 && skewed(l.most) == 0 {
		return 0
	}
	return (l.least + l.most) / 2
}

func (l lead) String() string {
	return strconv.FormatInt(l.least, 10) + " " + strconv.FormatInt(l.most, 10)
}

// farOff is more milliseconds than any two clocks differ. Beyond it, sums of
// what another device sent could overflow.
const farOff = 1 << 53

func readLead(text string) (l lead, ok bool) {
	least, most, _ := strings.Cut(text, " ")
	var bad, worse error
	l.least, bad = strconv.ParseInt(least, 10, 64)
	l.most, worse = strconv.ParseInt(most, 10, 64)
	return l, bad == nil && worse == nil && l.possible() && l.least > -farOff && l.most < farOff
}

const agendaUnread = "unread"

// agendaDigest is empty only when there is certainly no calendar copy. The
// reader removes its own copy on that word.
func agendaDigest(dir string) string { return sentAgendaDigest(dir, agendaMore) }

// sentAgendaDigest names the copy a device with these features gets.
func sentAgendaDigest(dir, features string) string {
	if data, err := agendaFor(dir, features); err == nil {
		return fingerprint(data)
	}
	if _, err := os.Lstat(agendaPath(dir)); dir == "" || os.IsNotExist(err) {
		return ""
	}
	return agendaUnread
}

// syncStatus is what the page and the control socket show. States: connected,
// away, clock (the devices disagree about the time), copy (one of them could
// not save), update (one cannot read the other's desk) and pair (pair again).
type syncStatus struct {
	mu    sync.Mutex
	a     *app
	state string
	last  int64
	wrote int64 // the last time in the file on the drive
}

func (t *syncStatus) get() (string, int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.last
}

func (t *syncStatus) set(state string) {
	t.mu.Lock()
	changed := t.state != state
	t.state = state
	if state == "connected" {
		t.last = time.Now().Unix()
	}
	last := t.last
	// Rounds end every few minutes, and the file is on flash. A report asks the
	// running desk first, so an hour's precision is enough for the file.
	write := changed || last-t.wrote >= 3600 || last < t.wrote
	if write {
		t.wrote = last
	}
	t.mu.Unlock()
	if t.a.usb != "" && write {
		t.a.recordStatus(state, last)
	}
	if changed {
		t.a.announce()
	}
}

func (t *syncStatus) apart() bool {
	state, _ := t.get()
	return state != "connected"
}

// startSync keeps this desk and its twin alike until the returned function is
// called. A pairing that cannot be used leaves the desk working alone.
func (a *app) startSync(home, listen string) func() {
	status := &syncStatus{a: a, state: "away"}
	a.linkMu.Lock()
	defer a.linkMu.Unlock()
	a.peerStatus = status.get
	mac, err := loadPeer(home, macName)
	var reader *peer
	if err != nil {
		reader, err = loadPeer(home, readerName)
	}
	if err != nil {
		status.state = "pair"
		return func() {}
	}
	if mac != nil {
		a.pairEnds = mac.expires
	} else {
		a.pairEnds = reader.expires
	}
	ctx, cancel := context.WithCancel(context.Background())
	var work sync.WaitGroup
	run := func(f func()) {
		work.Add(1)
		go func() { defer work.Done(); f() }()
	}
	if mac != nil {
		h := newHub(a, mac, status)
		a.syncNow = h.now.ask
		lookup := hubAddresses
		if listen != "" {
			lookup = func() []string { return []string{listen} }
		}
		h.addresses = lookup
		run(func() { h.listen(ctx, lookup) })
		run(func() { h.s.watch(ctx.Done(), status.apart) })
	} else {
		c := newTwin(a, reader, status)
		a.syncNow = c.sync.ask
		a.display.mu.Lock()
		a.display.wake = c.wake
		a.display.mu.Unlock()
		a.sendScreen = c.sendScreen
		run(func() { c.run(ctx) })
		run(func() { c.s.watch(ctx.Done(), status.apart) })
	}
	return func() { cancel(); work.Wait() }
}

// deskLink is what sync offers the rest of the desk. All of it is empty while
// this desk has no partner. Pairing can start and stop sync at any time.
type deskLink struct {
	status func() (string, int64)
	now    func(context.Context) bool
	screen func(context.Context) bool
	ends   time.Time
}

func (a *app) link() deskLink {
	a.linkMu.RLock()
	defer a.linkMu.RUnlock()
	return managedDeskLink(deskLink{a.peerStatus, a.syncNow, a.sendScreen, a.pairEnds})
}

// beginSync and endSync are for one caller at a time.
func (a *app) beginSync(home, listen string) {
	a.endSync()
	a.stopSync = a.startSync(home, listen)
	a.announce()
}

func (a *app) endSync() {
	if a.stopSync == nil {
		return
	}
	a.stopSync()
	a.stopSync = nil
	a.linkMu.Lock()
	a.peerStatus, a.syncNow, a.sendScreen, a.pairEnds = nil, nil, nil, time.Time{}
	a.linkMu.Unlock()
	a.timerHeld.Store(false)
	a.capturesFull.Store(false)
	a.peerArchives.Store(false)
	a.announce()
}

// asking counts the times a person asked to sync now, and the newest of those
// that a whole exchange answered.
type asking struct {
	a              *app
	asked, settled atomic.Int64
}

// ask reports whether a whole exchange began and ended after it was called.
func (k *asking) ask(ctx context.Context) bool {
	mine := k.asked.Add(1)
	k.a.announce()
	for {
		next := k.a.changed()
		if k.settled.Load() >= mine {
			return true
		}
		select {
		case <-next:
		case <-ctx.Done():
			return false
		}
	}
}

func (k *asking) settle(n int64) {
	for old := k.settled.Load(); old < n; old = k.settled.Load() {
		if k.settled.CompareAndSwap(old, n) {
			k.a.announce()
			return
		}
	}
}

type hub struct {
	screenMu  sync.Mutex
	addresses func() []string // advertise only the addresses we listen on

	now     asking
	a       *app
	peer    *peer
	s       *syncState
	status  *syncStatus
	mu      sync.Mutex
	session string
	began   int64
	turn    uint64
	heard   time.Time
	doubt   time.Time // when the clocks were first found to differ
	waiting int       // requests of this session still open
	retired map[string]bool
	left    []string // the retired sessions, oldest first
	open    int
	visits  uint64
	wait    time.Duration
	knocks  []*cappedConn // open connections that have not shown the certificate, oldest first
}

func newHub(a *app, p *peer, status *syncStatus) *hub {
	// Older builds refuse to unpair if the unreleased hint is in Sync.
	_ = os.Remove(filepath.Join(p.home, "reader-ip"))
	return &hub{addresses: func() []string { return nil }, now: asking{a: a}, a: a, peer: p, s: openSync(a, p), status: status, retired: map[string]bool{}, wait: syncWait}
}

func (h *hub) server() *http.Server {
	return &http.Server{Handler: h, TLSConfig: h.peer.config.Clone(), ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, conn)
		},
		ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8192,
		ErrorLog: log.New(io.Discard, "", 0)}
}

// Anyone on the network can knock, so one address gets a few connections and
// all together get a few more. When those are taken the oldest makes room, and
// the reader's own no longer count once it has shown its certificate.
const maxHostConns = 6
const maxConns = 24

type cappedListener struct {
	net.Listener
	h *hub
}

type connKey struct{}

type cappedConn struct {
	net.Conn
	host string
	h    *hub
}

func (c *cappedConn) Close() error { c.h.passed(c); return c.Conn.Close() }

func (l cappedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		capped := &cappedConn{conn, host, l.h}
		if !l.h.admit(capped) {
			conn.Close()
			continue
		}
		// The reader checks the connection. Do not wake it as well.
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.SetKeepAlivePeriod(2 * syncProbe)
		}
		return capped, nil
	}
}

func (h *hub) admit(c *cappedConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	same := 0
	for _, other := range h.knocks {
		if other.host == c.host {
			same++
		}
	}
	if same >= maxHostConns {
		return false
	}
	if len(h.knocks) >= maxConns {
		h.knocks[0].Conn.Close()
		h.knocks = h.knocks[1:]
	}
	h.knocks = append(h.knocks, c)
	return true
}

// passed stops counting a connection that closed or showed the certificate.
func (h *hub) passed(c *cappedConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.knocks = slices.DeleteFunc(h.knocks, func(other *cappedConn) bool { return other == c })
}

var listenEvery = 3 * time.Second

// listen follows the Mac between networks. It binds each private address on
// its own, never all addresses at once.
func (h *hub) listen(ctx context.Context, lookup func() []string) {
	open := map[string]*http.Server{}
	closed := make(chan *http.Server)
	defer func() {
		for _, server := range open {
			server.Close()
		}
	}()
	failed := 0
	for {
		wanted, refused := lookup(), false
		if !h.peer.usable() {
			// Unpaired or expired. End what is still open too.
			wanted = nil
			h.status.set("pair")
		}
		for address, server := range open {
			if !slices.Contains(wanted, address) {
				server.Close()
				delete(open, address)
			}
		}
		for _, address := range wanted {
			if open[address] != nil || !localEndpoint(address) {
				continue
			}
			ln, err := net.Listen("tcp4", address)
			if err != nil {
				refused = true
				continue
			}
			server := h.server()
			open[address] = server
			go func() {
				server.ServeTLS(cappedListener{ln, h}, "", "")
				select {
				case closed <- server:
				case <-ctx.Done():
				}
			}()
		}
		// A copy that is closing holds the port for a moment. Another one that
		// stays open keeps the Kindle out, and both sides would only say "away".
		if failed++; !refused || len(open) != 0 {
			failed = 0
		}
		if state, _ := h.status.get(); failed >= 4 && state != "connected" {
			h.status.set("deaf")
		} else if failed == 0 && state == "deaf" {
			h.status.set("away")
		}
		select {
		case <-ctx.Done():
			return
		case ended := <-closed:
			// Forget a listener that failed by itself, so it is opened again.
			for address, server := range open {
				if server == ended {
					delete(open, address)
				}
			}
		case <-time.After(listenEvery):
		}
	}
}

// visit marks the reader as present. It counts as gone a few seconds after its
// last request ends.
func (h *hub) visit() func() {
	h.mu.Lock()
	h.open++
	h.visits++
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.open--
		visit := h.visits
		h.mu.Unlock()
		absent := 5 * time.Second
		if state, _ := h.status.get(); state != "connected" {
			absent = 45 * time.Second // the reader is slower to ask again
		}
		time.AfterFunc(absent, func() {
			h.mu.Lock()
			gone := h.open == 0 && h.visits == visit
			h.mu.Unlock()
			if gone {
				h.status.set("away")
				h.s.remember()
			}
		})
	}
}

// current rejects a request that was overtaken. A reader never has two
// exchanges of its own in progress, so an older turn is an abandoned one. A
// request from a session that began earlier was held up on the way. It must not
// push out the session that is talking now.
//
// Every request has a turn of its own, so one that begins with a turn already
// taken is a repeat.
func (h *hub) current(q syncRequest, begins bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if q.Session != h.session {
		live := h.waiting > 0 || time.Since(h.heard) < 10*time.Second
		if h.retired[q.Session] || (h.session != "" && live && min(q.Began, q.Now) <= h.began) {
			return false
		}
		if h.session != "" {
			h.retired[h.session] = true
			if h.left = append(h.left, h.session); len(h.left) > maxRetired {
				delete(h.retired, h.left[0])
				h.left = h.left[1:]
			}
		}
		h.session, h.began, h.turn, h.waiting = q.Session, min(q.Began, q.Now), 0, 0
	}
	if q.Turn < h.turn || (begins && q.Turn == h.turn) {
		return false
	}
	h.turn, h.heard = q.Turn, time.Now()
	return true
}

// clocks notes whether the clocks of the two devices differ. Around midnight
// one device is a moment ahead, so say it only when it lasts.
func (h *hub) clocks(differ bool) {
	h.mu.Lock()
	if !differ {
		h.doubt = time.Time{}
	} else if h.doubt.IsZero() {
		h.doubt = time.Now()
	}
	lasting := differ && time.Since(h.doubt) >= clockDoubt
	h.mu.Unlock()
	if lasting {
		h.status.set("clock")
	}
}

// holding counts a request of the current session while it waits.
func (h *hub) holding(session string, n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session == h.session {
		h.waiting += n
	}
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(awakeHeader, "1")
	w.Header().Set(timerHeader, timerAny)
	w.Header().Set(featuresHeader, announced)
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || !h.peer.usable() || r.Host != macName || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
		w.WriteHeader(403)
		return
	}
	if conn, ok := r.Context().Value(connKey{}).(*tls.Conn); ok {
		if capped, ok := conn.NetConn().(*cappedConn); ok {
			h.passed(capped)
		}
	}
	if r.Method == "HEAD" && r.URL.Path == pairProbe {
		w.WriteHeader(204) // decides nothing, see usePairing
		return
	}
	if !h.a.pairing.proven() {
		w.WriteHeader(403)
		return
	}
	if r.Method == "HEAD" && r.URL.Path == pairFinal {
		w.WriteHeader(204)
		return
	}
	defer h.visit()()
	id, picture := strings.CutPrefix(r.URL.Path, "/v2/sync/asset/")
	name, kept := strings.CutPrefix(r.URL.Path, "/v2/sync/kept/")
	year, archive := strings.CutPrefix(r.URL.Path, "/v2/sync/archive/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/v2/sync/screen":
		h.receiveScreen(w, r)
	case (r.Method == "GET" || r.Method == "POST") && r.URL.Path == highlightsPath:
		h.serveHighlights(w, r)
	case r.Method == "POST" && r.URL.Path == "/v2/sync":
		// TLS has verified the paired certificate. Only trust the socket address.
		if remote, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
			ip := remote.Addr().Unmap()
			if ip.Is4() && ip.IsPrivate() {
				path := filepath.Join(filepath.Dir(h.peer.home), "reader-ip")
				if old, _ := smallFile(path, true); string(old) != ip.String() {
					_ = replaceFile(path, []byte(ip.String()))
				}
			}
		}
		h.sync(w, r)
	case r.Method == "HEAD" && r.URL.Path == "/v2/sync/agenda":
		w.Header().Set(clockHeader, strconv.FormatInt(time.Now().UnixMilli(), 10))
		w.WriteHeader(204)
	case r.Method == "GET" && r.URL.Path == "/v2/sync/agenda":
		data, err := agendaFor(h.a.dir, r.Header.Get(featuresHeader))
		if err != nil {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	case r.Method == "GET" && r.URL.Path == "/v2/sync/archive":
		h.listYears(w)
	case archive && r.Method == "PUT":
		h.joinYear(w, r, year)
	case kept && r.Method == "GET":
		items, err := h.a.readKept(name)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(keptFile{Items: items})
	case kept && r.Method == "PUT":
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxKept))
		if err != nil || h.a.takeKept(name, data) != nil {
			w.WriteHeader(422)
			return
		}
		h.a.tidyKept(nil)
		h.a.announce()
		w.WriteHeader(204)
	case picture && r.Method == "GET":
		data, err := getAsset(h.a.dir, id)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(data)
	case picture && r.Method == "PUT":
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAsset))
		if err != nil || !slices.Contains(h.a.missingPictures(), id) || fingerprint(data) != id {
			w.WriteHeader(422)
			return
		}
		if _, err = putAsset(h.a.dir, data); err != nil {
			w.WriteHeader(422)
			return
		}
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func (a *app) missingPictures() []string {
	r, err := a.current()
	if err != nil {
		return nil
	}
	return lacking(a.dir, r.State)
}

func lacking(dir string, state json.RawMessage) []string {
	have := listAssets(dir)
	var missing []string
	for _, id := range pictures(state) {
		if !slices.Contains(have, id) {
			missing = append(missing, id)
		}
	}
	return missing
}

func (h *hub) sync(w http.ResponseWriter, r *http.Request) {
	// Before the desk is read. A large one takes seconds on a weak network,
	// which is not a clock difference.
	arrived := time.Now().UnixMilli()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, syncBody))
	var q syncRequest
	if err != nil || !store.ValidDocument(body) || json.Unmarshal(body, &q) != nil || len(q.Session) != 32 || q.Turn == 0 {
		w.WriteHeader(422)
		return
	}
	asked := h.now.asked.Load()
	q.awakeOK = r.Header.Get(awakeHeader) == "1"
	q.reads = r.Header.Get(timerHeader) == timerAny
	q.knows = r.Header.Get(featuresHeader)
	h.a.meets(q.knows)
	skew, late := skewed(arrived-q.Now), int64(0)
	if l, ok := readLead(r.Header.Get(clockHeader)); ok {
		if l = l.and(lead{l.least, arrived - q.Now}); l.possible() {
			skew = l.likely()
			late = arrived - q.Now - skew
		}
	}
	if q.Now < 0 || q.Now > farOff || max(skew, -skew, late) > maxSkew.Milliseconds() {
		h.clocks(true)
		w.WriteHeader(http.StatusTooEarly)
		return
	}
	q.Edits = q.Edits.moved(skew)
	if q.Wait {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(h.wait + 20*time.Second))
		_ = controller.SetWriteDeadline(time.Now().Add(h.wait + 20*time.Second))
	}
	limit := time.NewTimer(h.wait)
	defer limit.Stop()
	held := false
	defer func() {
		if held {
			h.holding(q.Session, -1)
		}
	}()
	begins := true
	for last := !q.Wait; ; {
		next := h.a.changed()
		h.s.mu.Lock()
		var got answer
		err = errAgain
		for try := 0; errors.Is(err, errAgain) && try < 8; try++ {
			if !h.peer.usable() {
				h.s.mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if r.Context().Err() != nil || !h.current(q, begins) {
				h.s.mu.Unlock()
				w.WriteHeader(http.StatusGone)
				return
			}
			begins = false
			got, err = h.s.exchange(q)
		}
		h.s.mu.Unlock()
		if err != nil {
			code := http.StatusServiceUnavailable
			switch {
			case errors.Is(err, errUnknown):
				code = http.StatusConflict
			case errors.Is(err, errCopy), errors.Is(err, errSave):
				h.status.set("copy")
				code = http.StatusInsufficientStorage
			case errors.Is(err, errClock):
				h.clocks(true)
				code = http.StatusTooEarly
			case errors.Is(err, errEdit):
				h.status.set("update")
				code = http.StatusUnprocessableEntity
			}
			w.WriteHeader(code)
			return
		}
		h.clocks(false)
		h.a.setCapturesFull(got.CapturesFull)
		if q.Trouble == "copy" || q.Trouble == "update" {
			h.status.set(q.Trouble) // it did not take the last answer
		} else {
			h.status.set("connected")
		}
		if got.Left {
			h.a.tidyKept(nil)
			h.a.announce()
		}
		agenda := sentAgendaDigest(h.a.dir, q.knows)
		if agenda == agendaUnread {
			// Say nothing about a calendar copy that cannot be read just now.
			agenda = q.Agenda
		}
		agreed := got.ID == q.ID || got.CapturesFull && q.Wait && got.ID == q.Base
		if agreed {
			// Only now is it certain that the reader has it too.
			h.now.settle(asked)
			h.a.agrees(q.knows)
		}
		// The reader is waiting for news. Answer, so it starts a new exchange.
		last = last || h.now.asked.Load() > asked
		// During a hold the request includes the reader's whole list. Even
		// an identical answer must end the wait once that list fits.
		years := h.a.yearSums().digest()
		if last || got.ID != q.Base || agenda != q.Agenda || q.Archive != nil && *q.Archive != years {
			reply := syncReply{CapturesFull: got.CapturesFull, Now: time.Now().UnixMilli(), N: got.N, ID: got.ID, Edits: got.Edits, Agenda: agenda,
				Want: lacking(h.a.dir, got.State), Addresses: h.addresses(), Kept: h.a.keptFiles("kept-"), Archive: years}
			if got.ID != q.ID {
				reply.State = got.State
			}
			w.Header().Set("Content-Type", "application/json")
			if statuses := h.a.connectorStatus(); statuses != "" {
				w.Header().Set(connectorHeader, statuses)
			}
			json.NewEncoder(w).Encode(reply)
			return
		}
		if !held {
			held = true
			h.holding(q.Session, 1)
		}
		select {
		case <-next:
		case <-limit.C:
			last = true
		case <-r.Context().Done():
			return
		case <-h.a.done:
			w.WriteHeader(503)
			return
		case <-h.a.leaving:
			w.WriteHeader(503)
			return
		}
	}
}

// twin is the reader's side.
type twin struct {
	sending      atomic.Bool
	capture      func(context.Context) ([]byte, error)
	sync         asking
	taken        int64     // the newest request to sync now that a round took up
	betweenReads func()    // tests
	yearsAfter   time.Time // when to try the archive again
	theirYears   *string   // the digest of the Mac's year files, once heard
	met          bool      // the current round reached the Mac and finished
	a            *app
	peer         *peer
	s            *syncState
	status       *syncStatus
	client       *http.Client
	link         *http.Transport
	session      string
	began        int64
	turn         uint64
	misses       atomic.Int32
	full         bool         // the Mac asked for the whole desk
	at           atomic.Value // the address that answered last
	absent       map[string]time.Time
	wake         chan struct{}
	tried        atomic.Value // the desk the last attempt set out with
	conn         atomic.Value // the newest *tls.Conn
	doubt        time.Time
	heard        int64  // when the last answer began to arrive, before its desk was read
	said         string // the Mac's time in it
	ahead        *lead  // how far the Mac's clock is ahead, nil with an older Mac
	asked        bool   // the Mac has answered since the last failure
	awakeOK      bool
	reads        bool // and knows every timer
	knows        string
	refused      string // a calendar copy that was not taken, until the time below
	retry        time.Time
	// Stand-ins for the device: its date, how long it has been awake, and its
	// place on the network.
	now     func() int64
	shown   func() bool // the desk is on the screen
	awake   func() time.Duration
	network func() string
	tick    time.Duration
	trouble string // why the last answer was not taken, for the Mac to show
	// loseReply is a test hook that drops an answer the Mac already acted on.
	loseReply func() bool
}

func newTwin(a *app, p *peer, status *syncStatus) *twin {
	c := &twin{capture: a.captureScreen, sync: asking{a: a}, a: a, peer: p, s: openSync(a, p), status: status, absent: map[string]time.Time{}, wake: make(chan struct{}, 1)}
	// The reader kept only the agreed ID. Recover before the next edit can
	// replace either copy.
	if link := &c.s.file.Link; link.met() {
		if r, err := a.current(); err == nil && link.restoreChoices(c.s.log.Desk, shared(r.State)) {
			_ = c.s.save(c.s.file)
		}
	}
	c.now = func() int64 { return time.Now().UnixMilli() }
	c.shown = a.onScreen
	started := time.Now()
	c.awake = func() time.Duration { return time.Since(started) }
	c.network, c.tick = ownAddresses, 5*time.Second
	c.meet()
	c.link = &http.Transport{DisableCompression: true, MaxIdleConns: 2, IdleConnTimeout: 45 * time.Second,
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			list := loadAddresses(p.home)
			if _, all := retryPlan(int(c.misses.Load()), c.shown()); !all {
				list = list[:min(len(list), 2)]
			}
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			go c.hurry(ctx, cancel)
			conn, at, err := p.reach(ctx, list)
			if err != nil {
				return nil, err
			}
			c.at.Store(at)
			c.conn.Store(conn)
			c.probe(c.shown())
			return conn, nil
		}}
	c.client = &http.Client{Transport: c.link, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c
}

// meet starts a new session. The Mac refuses requests of older ones.
func (c *twin) meet() { c.session, c.began, c.turn = secret()[:32], c.now(), 0 }

func ownAddresses() string {
	list, _ := net.InterfaceAddrs()
	text := ""
	for _, address := range list {
		text += address.String() + " "
	}
	return text
}

// probe sets how soon a connection to a vanished Mac counts as dead.
func (c *twin) probe(shown bool) {
	conn, _ := c.conn.Load().(*tls.Conn)
	if conn == nil {
		return
	}
	if tcp, ok := conn.NetConn().(*net.TCPConn); ok {
		config := net.KeepAliveConfig{Enable: true, Idle: syncProbe, Interval: syncProbe / 8, Count: 8}
		if shown {
			config = net.KeepAliveConfig{Enable: true, Idle: syncLook, Interval: 2 * time.Second, Count: 2}
		}
		_ = tcp.SetKeepAliveConfig(config)
	}
}

// changedSince reports whether the desk differs from the one last sent.
func (c *twin) changedSince() bool {
	tried, _ := c.tried.Load().(string)
	now, _, err := c.s.observe()
	return err == nil && tried != "" && now.ID != tried
}

// hurry gives up looking for the Mac when something is edited meanwhile, so the
// next attempt starts at once. An attempt gets a second first, or quick edits
// would never let one finish.
func (c *twin) hurry(ctx context.Context, cancel func()) {
	asked := c.sync.asked.Load()
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Second):
	}
	for {
		next := c.a.changed()
		if c.changedSince() || c.sync.asked.Load() > asked {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-next:
		}
	}
}

// retryPlan spaces out attempts while the Mac is away. With the desk on the
// screen it is every few seconds. Trying every known address also asks the
// whole network, so after five minutes that happens once a minute, and after an
// hour every ten minutes. The rest try the two addresses that worked last.
// Off the screen it is every
// 30 seconds for the first five minutes, every minute for half an hour, then
// every two minutes, and later on most attempts try only the two addresses that
// worked last. An edit, a wake-up, a new network or opening the desk starts over.
func retryPlan(misses int, shown bool) (wait time.Duration, all bool) {
	first := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}
	if shown {
		if misses < 3 {
			return first[misses], true
		}
		return syncLook, misses < 33 || (misses < 360 && misses%6 == 0) || misses%60 == 0
	}
	switch {
	case misses < len(first):
		return first[misses], true
	case misses < 14:
		return 30 * time.Second, true
	case misses < 39:
		return time.Minute, misses%4 == 0
	}
	return 2 * time.Minute, misses%4 == 0
}

var errWake = errors.New("reader woke up")

func (c *twin) run(ctx context.Context) {
	defer c.link.CloseIdleConnections()
	go c.noticeSleep(ctx)
	if readerTarget() {
		go c.sendHighlights(ctx, clippingsFile)
	}
	for ctx.Err() == nil {
		began := time.Now()
		err := c.round(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == errWake {
			c.link.CloseIdleConnections()
			c.misses.Store(0)
			continue
		}
		if err == nil && !c.met {
			continue // something newer to send
		}
		if err == nil {
			c.misses.Store(0)
			c.doubt = time.Time{}
			c.trouble = ""
			c.status.set("connected")
			c.sync.settle(c.taken)
			continue
		}
		misses := int(c.misses.Load())
		shown := c.shown()
		wait, _ := retryPlan(misses, shown)
		misses++
		c.misses.Store(int32(misses))
		switch {
		case !c.peer.usable():
			c.status.set("pair")
			wait = 2 * time.Minute
		case errors.Is(err, errClock):
			// Around midnight one device is a moment ahead. Say something
			// only when it lasts.
			wait = min(wait, 4*time.Second)
			if c.doubt.IsZero() {
				c.doubt = time.Now()
			}
			if time.Since(c.doubt) > time.Minute {
				c.status.set("clock")
				wait = 15 * time.Second
			}
		case errors.Is(err, errCopy), errors.Is(err, errSave), errors.Is(err, errRefused), errors.Is(err, errEdit):
			// The Mac is there. Say what is wrong, here and on the Mac.
			c.doubt = time.Time{}
			c.trouble = "update"
			if errors.Is(err, errCopy) || errors.Is(err, errSave) {
				c.trouble = "copy"
			}
			c.status.set(c.trouble)
			wait = max(wait, 15*time.Second)
		default:
			c.link.CloseIdleConnections()
			c.doubt = time.Time{}
			// One broken connection is normal when the Mac restarts.
			if misses > 1 || c.taken > c.sync.settled.Load() {
				c.status.set("away")
				c.s.remember()
			}
		}
		if shown {
			// Count from the start of the attempt, which can itself take long.
			wait -= time.Since(began)
		}
		if c.pause(ctx, began, wait, shown) {
			c.misses.Store(0)
		}
	}
}

// pause waits before the next attempt. It reports whether to start over with
// short waits: the reader woke up, the desk came on the screen, or something was
// edited since the last attempt set out. Attempts begin at least a second apart.
func (c *twin) pause(ctx context.Context, began time.Time, wait time.Duration, shown bool) bool {
	least := time.Second - time.Since(began)
	timer := time.NewTimer(max(wait, least))
	defer timer.Stop()
	edited := false
	for {
		next := c.a.changed()
		if !edited && (c.changedSince() || c.sync.asked.Load() > c.taken || (!shown && c.shown())) {
			edited = true
			timer.Reset(max(time.Second-time.Since(began), 0))
		}
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return edited
		case <-c.wake:
			return true
		case <-next:
		}
	}
}

// noticeSleep compares two clocks. Only one of them runs while the device is
// asleep. Connections from before a sleep or on another network are dead, so
// start again at once.
func (c *twin) noticeSleep(ctx context.Context) {
	date, awake, place, shown := c.now(), c.awake(), c.network(), c.shown()
	ticker := time.NewTicker(c.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if now := c.shown(); now != shown {
				shown = now
				c.probe(shown)
			}
			newDate, newAwake, newPlace := c.now(), c.awake(), c.network()
			if newDate-date-(newAwake-awake).Milliseconds() > 5000 || newPlace != place {
				c.peer.asked.Store(0)
				select {
				case c.wake <- struct{}{}:
				default:
				}
			}
			date, awake, place = newDate, newAwake, newPlace
		}
	}
}

func (c *twin) round(ctx context.Context) error {
	next := c.a.changed()
	c.met = false
	c.taken = c.sync.asked.Load()
	taken := c.taken
	asked := taken > c.sync.settled.Load()
	c.s.mu.Lock()
	r, err := c.s.settle()
	if err == nil {
		err = c.s.begin()
	}
	link := c.s.file.Link
	base, n, agreed := link.Base, link.N, link.Timer
	c.s.mu.Unlock()
	if err != nil {
		return err
	}
	c.tried.Store(shared(r.State).ID)
	if err = ready(r.State); err != nil {
		return err
	}
	if c.betweenReads != nil {
		c.betweenReads()
	}
	own, edited, err := c.s.observe()
	if err != nil {
		return err
	}
	// A fresh connection can reach an older build even if the last request
	// succeeded. An old Mac can also answer a bare hash with an older desk.
	if !c.asked || c.knows != "" || c.awakeOK || hasExtensions(own.State) || bytes.Contains(own.State, []byte(`"awake":`)) {
		if err = c.compareClocks(ctx); err != nil {
			return err
		}
	}
	if !link.met() || link.Again {
		if shared(r.State).ID != own.ID {
			return nil // edited meanwhile: start over
		}
		if err = c.s.keepCopy(r.State); err != nil {
			return err
		}
	}
	// An archive pass can come between the two reads above.
	if !readable(r.State, c.knows) || !readable(own.State, c.knows) {
		return errRefused
	}
	reads, knows, awakeOK := c.reads, c.knows, c.awakeOK
	hide, whole := withhold(reads, own.State, agreed), own.ID
	hide.hideAwake = !awakeOK
	hide.limit(knows, link.Last)
	edited = hide.wireEdits(own.State, edited)
	own = shared(hide.outgoing(own.State))
	c.a.setTimerHeld(hide.on)
	c.turn++
	agenda := agendaDigest(c.a.dir)
	if time.Now().Before(c.retry) {
		// Do not ask for the same calendar copy again and again.
		agenda = c.refused
	}
	// While lists are full, send all the rows for another fit check but
	// keep the usual long wait when the rest of the desk is unchanged.
	unchanged := own.ID == base || c.a.capturesFull.Load() && withoutCaptures(own).ID == base
	q := syncRequest{Trouble: c.trouble, Ticks: c.a.savedTicks("ticks.json"), Session: c.session, Began: c.began, Turn: c.turn, Lineage: r.LineageID, N: n, Base: base, Saves: c.s.saves(r), ID: own.ID, Edits: edited, Agenda: agenda,
		Now: c.now(), Wait: unchanged && !c.status.apart() && !asked && !(c.yearsApart() && !time.Now().Before(c.yearsAfter)), Archive: c.theirYears}
	if own.ID != base || c.full || asked {
		q.State = own.State
	}
	limit := 20 * time.Second
	if q.Wait {
		limit += syncWait
	}
	ask, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	moved := make(chan error, 1)
	if q.Wait {
		// An edit here ends the wait, so the next round can send it. So does a
		// year file that changed, or that can be tried again.
		years, again := c.a.yearSums().digest(), make(<-chan time.Time)
		if c.yearsApart() {
			timer := time.NewTimer(time.Until(c.yearsAfter))
			defer timer.Stop()
			again = timer.C
		}
		go func() {
			for {
				select {
				case <-again:
					moved <- nil
					cancel()
					return
				case <-ask.Done():
					return
				case <-c.wake:
					moved <- errWake
					cancel()
					return
				case <-next:
				}
				next = c.a.changed()
				if now, _, err := c.s.observe(); (err == nil && now.ID != whole) || c.a.yearSums().digest() != years || c.sync.asked.Load() > taken {
					moved <- nil
					cancel()
					return
				}
			}
		}()
	}
	raw, code, err := c.fetch(ask, "POST", "/v2/sync", encoded(q), syncBody)
	if err != nil {
		select {
		case reason := <-moved:
			return reason
		default:
			return err
		}
	}
	if reads != c.reads || knows != c.knows || awakeOK != c.awakeOK {
		c.asked = false
		return nil // renegotiate before adopting a differently projected desk
	}
	switch code {
	case 200:
	case http.StatusConflict:
		if c.full {
			return errPeer
		}
		c.full = true
		return nil
	case http.StatusTooEarly:
		return errClock
	case http.StatusInsufficientStorage:
		return errCopy
	case http.StatusGone:
		// The Mac listens to another session. Begin again as the newest one.
		c.meet()
		return errPeer
	case http.StatusUnprocessableEntity:
		return errRefused
	default:
		return errPeer
	}
	var reply syncReply
	if json.Unmarshal(raw, &reply) != nil || (reply.State == nil) != (reply.ID == own.ID) {
		return errRefused
	}
	got := answer{deskCopy: deskCopy{reply.ID, reply.State}, N: reply.N}
	if reply.State == nil {
		got.deskCopy = own
	} else if !validDesk(got.State) || shared(got.State).ID != got.ID {
		return errRefused
	}
	if c.loseReply != nil && c.loseReply() {
		return errPeer
	}
	behind := skewed(c.heard - reply.Now)
	if c.ahead != nil {
		told := lead{reply.Now - c.heard, math.MaxInt64}
		if !c.ahead.and(told).possible() || c.ahead.least-told.least >= clockSure.Milliseconds() {
			// Late, or a clock was set during a long wait. Ask which. Without
			// an answer, go by what is known: the desk itself has arrived.
			// Sync now waits 4.5 seconds for all of this.
			known := c.ahead
			again, done := context.WithTimeout(ctx, 2*time.Second)
			_ = c.compareClocks(again)
			done()
			if c.ahead == nil {
				c.ahead = known
			}
		}
		if l := c.ahead.and(told); l.possible() {
			behind = -l.likely()
		}
	}
	got.Edits = reply.Edits.moved(behind)
	// Fetch new pictures first, so the page never shows an empty frame. A slow
	// picture must not hold up the edit itself.
	brief, done := context.WithTimeout(ctx, 2*time.Second)
	c.pull(brief, got.State)
	done()
	if !c.peer.usable() {
		return errPeer
	}
	if reply.CapturesFull {
		hide.omit = append(hide.omit, "captures")
	}
	c.s.mu.Lock()
	err = c.s.adopt(whole, got, hide)
	c.s.mu.Unlock()
	if errors.Is(err, errAgain) {
		return nil // edited meanwhile: send that
	}
	if err != nil {
		return err
	}
	c.a.setCapturesFull(reply.CapturesFull)
	c.a.agrees(knows)
	c.full = false
	c.learn(reply.Addresses)
	if reply.Agenda != agenda {
		if c.agenda(ctx, reply.Agenda) {
			c.retry = time.Time{}
		} else {
			c.refused, c.retry = reply.Agenda, time.Now().Add(10*time.Minute)
		}
	}
	c.kept(ctx, reply.Kept)
	c.pull(ctx, got.State)
	for _, id := range reply.Want {
		if data, err := getAsset(c.a.dir, id); err == nil {
			if _, _, err = c.fetch(ctx, "PUT", "/v2/sync/asset/"+id, data, 0); err != nil {
				return err
			}
		}
	}
	c.theirYears = &reply.Archive
	c.years(ctx)
	c.met = true
	return nil
}

// An answer later than clockSure is worth another question. Until the lead is
// known within clockExact, so is the first one.
const (
	clockSure  = time.Second
	clockExact = 200 * time.Millisecond
)

// compareClocks asks the Mac for its time. The first answer can be slow because
// the radio or the connection had to wake, so it asks again until all answers
// together are exact enough.
func (c *twin) compareClocks(ctx context.Context) error {
	c.ahead = nil
	for range 3 {
		sent := c.now()
		if _, _, err := c.fetch(ctx, "HEAD", "/v2/sync/agenda", nil, 0); err != nil {
			return err
		}
		said, err := strconv.ParseInt(c.said, 10, 64)
		if err != nil {
			return nil
		}
		found := lead{said - c.heard, said - sent}
		if !found.possible() {
			continue // the clock here was set meanwhile
		}
		if c.ahead != nil {
			if both := c.ahead.and(found); both.possible() {
				found = both
			}
		}
		c.ahead = &found
		if found.most-found.least < clockExact.Milliseconds() {
			break
		}
	}
	return nil
}

func (c *twin) pull(ctx context.Context, state json.RawMessage) {
	for _, id := range lacking(c.a.dir, state) {
		if time.Now().Before(c.absent[id]) {
			continue
		}
		data, code, err := c.fetch(ctx, "GET", "/v2/sync/asset/"+id, nil, maxAsset)
		if err != nil {
			return
		}
		if code != 200 || fingerprint(data) != id {
			// Neither device may have this picture. Ask again later.
			c.absent[id] = time.Now().Add(time.Minute)
			continue
		}
		if _, err = putAsset(c.a.dir, data); err != nil {
			c.absent[id] = time.Now().Add(time.Minute)
		}
	}
}

// agenda copies the Mac's calendar feed, or removes it when sharing ends. It
// reports whether the reader now has what the Mac has.
func (c *twin) agenda(ctx context.Context, digest string) bool {
	if digest == "" {
		if err := os.Remove(agendaPath(c.a.dir)); err != nil {
			return os.IsNotExist(err)
		}
		c.a.calendars.Add(1)
		c.a.announce()
		return true
	}
	data, code, err := c.fetch(ctx, "GET", "/v2/sync/agenda", nil, maxAgenda)
	if err != nil || code != 200 || acceptAgenda(c.a.dir, data) != nil {
		return false
	}
	c.a.calendars.Add(1)
	c.a.announce()
	return true
}

// kept fetches what the Mac had to leave out of a merged desk, to show it here
// too, and hands over what the page here had to leave out.
func (c *twin) kept(ctx context.Context, names []string) {
	for _, name := range append(c.a.keptFiles("kept-"), c.a.keptFiles("read-")...) {
		path := filepath.Join(c.a.dir, name)
		file, err := loadKept(path)
		if err != nil || !file.Here {
			continue
		}
		plain := encoded(keptFile{Items: file.Items})
		_, code, err := c.fetch(ctx, "PUT", "/v2/sync/kept/kept-"+name[len("kept-"):], plain, 0)
		if err == nil && code == 204 {
			c.a.sentKept(name, plain)
		}
	}
	for _, name := range names {
		if !keptName.MatchString(name) || c.a.knowsKept(name) {
			continue
		}
		data, code, err := c.fetch(ctx, "GET", "/v2/sync/kept/"+name, nil, maxKept)
		if err == nil && code == 200 && c.a.takeKept(name, data) == nil {
			c.a.announce()
		}
	}
	c.a.tidyKept(names)
}

// learn keeps the Mac's current addresses ahead of older ones.
func (c *twin) learn(told []string) {
	old := loadAddresses(c.peer.home)
	var list []string
	if at, ok := c.at.Load().(string); ok {
		list = append(list, at)
	}
	list = append(append(list, told...), old...)
	// A name still works after every address has changed. Never push it out.
	var names, direct []string
	for _, address := range cleanAll(list) {
		if localEndpoint(address) {
			direct = append(direct, address)
		} else {
			names = append(names, address)
		}
	}
	names = names[:min(len(names), 2)]
	list = append(direct[:min(len(direct), maxAddresses-len(names))], names...)
	news := func(address string) bool { return !slices.Contains(old, address) }
	// The first two are the ones tried most, so the one that works leads.
	if slices.ContainsFunc(list, news) || (len(list) > 0 && list[0] != old[0]) {
		_ = saveAddresses(c.peer.home, list)
	}
}

func cleanAll(list []string) []string {
	var kept []string
	for _, address := range list {
		if validAddress(address) && !slices.Contains(kept, address) {
			kept = append(kept, address)
		}
	}
	return kept
}

func (c *twin) fetch(ctx context.Context, method, path string, body []byte, limit int64) ([]byte, int, error) {
	if !c.peer.usable() {
		return nil, 0, errPeer
	}
	if _, limited := ctx.Deadline(); !limited {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+macName+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errPeer
	}
	req.Header.Set(awakeHeader, "1")
	req.Header.Set(timerHeader, timerAny)
	req.Header.Set(featuresHeader, announced)
	if method == "POST" && c.ahead != nil {
		req.Header.Set(clockHeader, c.ahead.String())
	}
	c.asked = false
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, errPeer
	}
	c.heard, c.said = c.now(), resp.Header.Get(clockHeader)
	defer resp.Body.Close()
	if resp.StatusCode == 200 && path == "/v2/sync" {
		c.a.takeConnectorStatus(resp.Header.Get(connectorHeader))
	}
	c.awakeOK = resp.Header.Get(awakeHeader) == "1"
	c.asked, c.reads = true, resp.Header.Get(timerHeader) == timerAny
	c.knows = resp.Header.Get(featuresHeader)
	c.a.meets(c.knows)
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, 0, errPeer
	}
	if int64(len(data)) > limit {
		return nil, 0, errRefused
	}
	return data, resp.StatusCode, nil
}
