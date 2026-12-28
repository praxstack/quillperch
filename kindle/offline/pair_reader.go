package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// The reader's side. It only ever dials, and only the address in the code.
const pairAttempt = 15 * time.Second // from the first dial to the last answer
const pairUse = 25 * time.Second     // to use the new pairing once
const pairFinish = 20 * time.Second  // to make it final on the Mac, within pairProof

type readerPairing struct {
	a    *app
	home string
	// Stand-ins for the device.
	links func() []netip.Prefix
	port  string
	use   time.Duration
	last  time.Duration

	mu     sync.Mutex
	closed bool
	state  string // empty, working, paired or failed
	reason string
	left   int
	cancel context.CancelFunc
	work   sync.WaitGroup
}

func newReaderPairing(a *app, home string) *readerPairing {
	return &readerPairing{a: a, home: home, links: ownLinks, port: pairPort, use: pairUse, last: pairFinish}
}

var readerReasons = map[string]string{
	"paired":      "This Kindle is already paired with a Mac. Unpair it first.",
	"offline":     "This Kindle is not on Wi-Fi. Join the same Wi-Fi as your Mac, then try again.",
	"length":      "That code does not fit this Kindle's network. Check the digits. If they are right, your Mac and Kindle are on different networks. Join both to the same Wi-Fi and get a new code.",
	"absent":      "No Mac answered. Check the digits, and that the code is still on your Mac. If they are right, your Mac and Kindle are on different networks. Join both to the same Wi-Fi and get a new code.",
	"wrong":       "That code is not right.",
	"cut":         "The connection was cut. Try the same code again. If that does not help, get a new one on your Mac.",
	"ended":       "That code has ended. Get a new one on your Mac.",
	"clock":       "The date or time is wrong on your Mac or your Kindle. Correct it, then get a new code.",
	"version":     "Quillperch is a different version on your Mac. Update both, then try again.",
	"stranger":    "The answer did not come from your Mac, so nothing was paired. Get a new code and try again.",
	"macstorage":  "Your Mac could not save the pairing. Look at the message there.",
	"storage":     "This Kindle could not save the pairing. Free some space, then get a new code on your Mac.",
	"unfinished":  "Your Mac and Kindle could not finish, so nothing was paired here. If your Mac says it is paired, unpair it there. Then get a new code and try again.",
	"folder":      "This Kindle cannot keep a pairing key safely, so nothing was paired.",
	"unconfirmed": "This Kindle is paired, but your Mac did not confirm it. If your Mac says it is not paired, unpair this Kindle and start again with a new code.",
	"unpair":      "This Kindle could not be unpaired. Close the desk, open it and try again.",
	"stopped":     "",
}

type readerView struct {
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	Paired  bool   `json:"paired"`
	Digits  int    `json:"digits"` // how long a code is on this network, or 0 without one
}

func (p *readerPairing) view() readerView {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := readerView{State: p.state, Reason: p.reason, Message: readerReasons[p.reason], Paired: p.state != "working" && occupied(p.home)}
	if p.reason == "wrong" {
		switch p.left {
		case 0:
			v.Message += " It has now ended. Get a new one on your Mac."
		case 1:
			v.Message += " Check it on your Mac. 1 try is left."
		default:
			v.Message += " Check it on your Mac. 2 tries are left."
		}
	}
	for _, link := range p.links() {
		if v.Digits == 0 && pairable(link) {
			v.Digits = hostDigits(link.Bits()) + secretDigits
		}
	}
	return v
}

func (p *readerPairing) start(code string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == "working" || p.closed {
		return
	}
	settlePairing(p.home)
	p.state, p.left = "failed", 0
	links := slices.DeleteFunc(p.links(), func(l netip.Prefix) bool { return !pairable(l) })
	targets, secret := readCode(code, links)
	switch {
	case !holdsKeys(p.home):
		p.reason = "folder"
	case occupied(p.home):
		p.reason = "paired"
	case len(links) == 0:
		p.reason = "offline"
	case len(targets) == 0:
		p.reason = "length"
	default:
		p.state, p.reason = "working", ""
		ctx, cancel := context.WithCancel(context.Background())
		p.cancel = cancel
		p.work.Add(1)
		go func() {
			defer p.work.Done()
			defer cancel()
			reason, left := p.pair(ctx, targets, secret)
			p.mu.Lock()
			defer p.mu.Unlock()
			if reason != "" && reason != "unconfirmed" && ctx.Err() != nil {
				reason, left = "stopped", 0
			}
			p.state, p.reason, p.left = "failed", reason, left
			if reason == "" {
				p.state = "paired"
			}
			if reason == "" || reason == "unconfirmed" {
				p.a.beginSync(p.home, "")
			}
		}()
	}
}

// pair returns an empty reason once both sides have used the new pairing.
func (p *readerPairing) pair(ctx context.Context, targets []netip.Addr, secret string) (string, int) {
	attempt, cancel := context.WithTimeout(ctx, pairAttempt)
	defer cancel()
	conns := make(chan net.Conn, len(targets))
	for _, at := range targets {
		go func() {
			conn, err := dialPair(attempt, at, p.port)
			if err != nil {
				conn = nil
			}
			conns <- conn
		}()
	}
	reason, left := "absent", 0
	for range targets {
		conn := <-conns
		if conn == nil {
			continue
		}
		if reason != "" && (reason == "absent" || reason == "cut" || reason == "stranger") {
			reason, left = p.exchange(attempt, conn, secret)
		}
		conn.Close()
	}
	if reason != "" {
		return reason, left
	}
	using, stop := context.WithTimeout(ctx, p.use)
	defer stop()
	if !usePairing(using, p.home) || provePairing(p.home) != nil {
		_ = forgetPeer(p.home)
		return "unfinished", 0
	}
	// From here on the Mac may be paired at any moment, whether its answer
	// arrives or not. So this side keeps its half.
	finishing, done := context.WithTimeout(ctx, p.last)
	defer done()
	if !finishPairing(finishing, p.home) {
		return "unconfirmed", 0
	}
	return "", 0
}

// exchange runs the four messages and stores the result.
func (p *readerPairing) exchange(ctx context.Context, conn net.Conn, secret string) (string, int) {
	if at, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(at)
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	own, err := newIdentity(readerName)
	if err != nil {
		return "storage", 0
	}
	key, err := newSpake(true, readerName, macName, codeNumber(secret))
	if err != nil {
		return "storage", 0
	}
	refused := func(m pairMessage) (string, int) {
		switch m.Error {
		case "wrong":
			return "wrong", min(max(m.Left, 0), codeTries-1)
		case "ended", "clock", "version":
			return m.Error, 0
		case "storage":
			return "macstorage", 0
		}
		return "stranger", 0
	}
	if sendPair(conn, pairMessage{Card: string(own.public), Share: key.share}) != nil {
		return "cut", 0
	}
	hello, err := receivePair(conn)
	if err != nil {
		return "cut", 0
	}
	if hello.Error != "" {
		return refused(hello)
	}
	if hello.V != pairVersion {
		return "version", 0
	}
	card, problem := readCard(hello.Card, macName)
	if problem == "clock" {
		return "clock", 0
	}
	if problem != "" {
		return "stranger", 0
	}
	theirs := fingerprint(card.Raw)
	if key.finish(hello.Share, boundCards(own.fingerprint, theirs)) != nil {
		return "stranger", 0
	}
	if sendPair(conn, pairMessage{Confirm: key.confirmation()}) != nil {
		return "cut", 0
	}
	last, err := receivePair(conn)
	if err != nil {
		return "unfinished", 0
	}
	if last.Error != "" {
		return refused(last)
	}
	// Trust nothing the Mac sent before this check.
	if !key.confirmed(last.Confirm) {
		return "stranger", 0
	}
	addresses := unseal(key, last.Box)
	if len(addresses) == 0 {
		return "stranger", 0
	}
	if ctx.Err() != nil {
		return "unfinished", 0
	}
	switch err := storePairing(p.home, readerName, own, hello.Card, theirs, addresses); {
	case errors.Is(err, errPaired):
		return "paired", 0
	case err != nil:
		return "storage", 0
	}
	return "", 0
}

// stop ends an attempt. Whatever it stored is removed again.
func (p *readerPairing) stop() {
	p.mu.Lock()
	cancel := p.cancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	p.work.Wait()
}

func (p *readerPairing) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.stop()
}

func (p *readerPairing) unpair() {
	p.stop()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.state == "working" {
		return
	}
	p.a.endSync()
	p.state, p.reason = "", ""
	if forgetPeer(p.home) != nil {
		p.state, p.reason = "failed", "unpair"
		return
	}
	p.a.dropSharedCalendar()
}

// servePair answers the desk page. The caller has checked the session. The
// code arrives in the body and is never written down.
func (a *app) servePair(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	if denyManaged(w, pairingAccess()) {
		return
	}
	if a.dialing == nil {
		w.WriteHeader(403)
		return
	}
	action, code, _ := strings.Cut(string(body), " ")
	switch action {
	case "":
	case "code":
		a.dialing.start(code)
	case "stop":
		a.dialing.stop()
	case "unpair":
		a.dialing.unpair()
	default:
		w.WriteHeader(422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(a.dialing.view())
}
