package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"kindle-desk/panel/internal/store"
)

// The Mac's side. The listener exists only while a code is on the screen: it
// ends after 5 minutes, after 3 wrong codes, when the code was used, when the
// window closes, and when whoever shows the code stops asking about it.
const codeLife = 5 * time.Minute
const codeTries = 3
const codeLease = 15 * time.Second
const pairExchange = 10 * time.Second // for one connection, all of it
const pairProof = 60 * time.Second    // longer than the reader keeps trying
const maxPairConns = 8
const maxPairHost = 3

type macPairing struct {
	a      *app
	home   string
	listen string // where sync listens, if not on every private address
	// Stand-ins for the device.
	links func() []netip.Prefix
	name  func() string
	port  string
	now   func() time.Time // stands still while the Mac sleeps
	wall  func() time.Time // can be set by hand
	reach func(netip.Addr) []string
	life  time.Duration
	lease time.Duration
	proof time.Duration

	mu     sync.Mutex
	closed bool
	last   *codeSession
}

// codeSession is one code from the moment it is shown. Its fields are guarded
// by macPairing.mu.
type codeSession struct {
	id, secret string
	own        identity
	links      []netip.Prefix
	started    time.Time
	startedAt  time.Time // the same moment on the wall clock
	seen       time.Time
	state      string // waiting, finishing, paired or ended
	reason     string
	left       int
	listeners  []net.Listener
	conns      []net.Conn
	done       chan struct{} // closes when the code can no longer be used
	timer      *time.Timer
}

func newMacPairing(a *app, home, listen string) *macPairing {
	p := &macPairing{a: a, home: home, listen: listen, links: ownLinks, name: macLocalName, port: pairPort,
		now: time.Now, wall: func() time.Time { return time.Now().Round(0) }, life: codeLife, lease: codeLease, proof: pairProof}
	p.reach = p.addresses
	if at, err := netip.ParseAddrPort(listen); err == nil {
		p.links = func() []netip.Prefix { return []netip.Prefix{netip.PrefixFrom(at.Addr(), 24)} }
	}
	return p
}

func macLocalName() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "LocalHostName").Output()
	if name := strings.TrimSpace(string(out)) + ".local"; err == nil && localName.MatchString(name) {
		return name
	}
	return ""
}

// addresses is where the reader will look for this Mac: the address it has just
// reached, the other numbers and then the name.
func (p *macPairing) addresses(at netip.Addr) []string {
	if p.listen != "" {
		return []string{p.listen}
	}
	list := []string{net.JoinHostPort(at.String(), hubPort)}
	for _, address := range hubAddresses() {
		if address != list[0] {
			list = append(list, address)
		}
	}
	if name := p.name(); name != "" {
		list = append(list[:min(len(list), maxAddresses-1)], net.JoinHostPort(name, hubPort))
	}
	return cleanAddresses(list)
}

// networks lists this Mac's networks once each. Two adapters on one network
// need only one code, and both listen.
func networks(links []netip.Prefix) []netip.Prefix {
	var list []netip.Prefix
	for _, link := range links {
		if !slices.ContainsFunc(list, func(l netip.Prefix) bool { return l.Masked() == link.Masked() }) {
			list = append(list, link)
		}
	}
	return list
}

var pairReasons = map[string]string{
	"paired":     "This Mac is already paired with a Kindle. Unpair it first. Your desk stays on both.",
	"busy":       "A pairing code is already on the screen. Close it first.",
	"offline":    "This Mac is not on a private network. Join the same Wi-Fi as your Kindle, then try again.",
	"port":       "Another program is using the pairing port. Quit it or restart this Mac, then try again.",
	"expired":    "The code ran out. Get a new one.",
	"wrong":      "Three wrong codes were typed, so this one has ended. Get a new one.",
	"network":    "This Mac changed networks, so the code has ended. Get a new one.",
	"stopped":    "Pairing was stopped. Nothing was changed.",
	"storage":    "The pairing could not be saved. Check the free space on this Mac, then get a new code.",
	"unfinished": "The Kindle did not finish, so this Mac is not paired. If your Kindle shows a Mac, unpair it there first. Then get a new code and try again.",
	"folder":     "This Mac's desk folder cannot hold a pairing key. If you open the desk through a link to its folder, open the folder itself, then try again.",
	"unpair":     "This Mac could not be unpaired. Restart Quillperch and try again.",
}

type pairView struct {
	ID      string `json:"id,omitempty"`
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message"`
	// Unpaired says that this code replaced an earlier pairing.
	Unpaired bool       `json:"unpaired,omitempty"`
	Seconds  int        `json:"seconds,omitempty"`
	Codes    []codeView `json:"codes,omitempty"`
}

type codeView struct {
	Digits  string `json:"digits"`
	Network string `json:"network"`
}

type pairRefusal string

func (r pairRefusal) Error() string { return here(pairReasons[string(r)]) }

// start shows a code. To replace a pairing, it first makes sure that a code can
// be shown, so nobody loses a pairing for nothing.
func (p *macPairing) start(replace bool) (pairView, error) {
	if err := pairingAccess(); err != nil {
		return pairView{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return pairView{}, pairRefusal("stopped")
	}
	if s := p.last; s != nil && (s.state == "waiting" || s.state == "finishing") {
		return pairView{}, pairRefusal("busy")
	}
	if !holdsKeys(p.home) {
		return pairView{}, pairRefusal("folder")
	}
	settlePairing(p.home)
	paired := occupied(p.home)
	if paired && !replace {
		return pairView{}, pairRefusal("paired")
	}
	secretPart, err := newSecret()
	if err != nil {
		return pairView{}, pairRefusal("storage")
	}
	own, err := newIdentity(macName)
	if err != nil {
		return pairView{}, pairRefusal("storage")
	}
	s := &codeSession{id: secret()[:32], secret: secretPart, own: own, state: "waiting", left: codeTries,
		started: p.now(), startedAt: p.wall(), seen: p.now(), done: make(chan struct{})}
	found := false
	for _, link := range p.links() {
		if !pairable(link) {
			continue
		}
		found = true
		// One private address each, never all addresses at once.
		ln, err := net.Listen("tcp4", net.JoinHostPort(link.Addr().String(), p.port))
		if err != nil {
			continue
		}
		s.links = append(s.links, link)
		s.listeners = append(s.listeners, ln)
	}
	if len(s.listeners) == 0 {
		if found {
			return pairView{}, pairRefusal("port")
		}
		return pairView{}, pairRefusal("offline")
	}
	if paired {
		p.a.endSync()
		if forgetPeer(p.home) != nil {
			s.shut(nil)
			return pairView{}, pairRefusal("unpair")
		}
	}
	p.last = s
	for i, ln := range s.listeners {
		go p.accept(s, ln, s.links[i])
	}
	go p.watch(s)
	v := p.view(s)
	v.Unpaired = paired
	return v, nil
}

// watch ends a code that has run out or that nobody shows any more.
func (p *macPairing) watch(s *codeSession) {
	for {
		select {
		case <-s.done:
			return
		case <-time.After(250 * time.Millisecond):
		}
		current := p.links()
		p.mu.Lock()
		if s.state == "waiting" {
			switch now := p.now(); {
			case p.ranOut(s):
				p.end(s, "expired")
			case !currentPolicy().Pairing || now.Sub(s.seen) > p.lease:
				p.end(s, "stopped")
			case !slices.ContainsFunc(s.links, func(l netip.Prefix) bool { return slices.Contains(current, l) }):
				p.end(s, "network")
			}
		}
		p.mu.Unlock()
	}
}

// ranOut asks both clocks. The steady one stands still while the Mac sleeps and
// the other can be set back.
func (p *macPairing) ranOut(s *codeSession) bool {
	return p.now().Sub(s.started) >= p.life || p.wall().Sub(s.startedAt) >= p.life
}

// shut stops listening and drops every connection but one.
func (s *codeSession) shut(keep net.Conn) {
	for _, ln := range s.listeners {
		ln.Close()
	}
	for _, conn := range s.conns {
		if conn != keep {
			conn.Close()
		}
	}
	s.listeners, s.conns = nil, nil
	s.secret = ""
	select {
	case <-s.done:
	default:
		close(s.done)
	}
}

// end needs p.mu. A pairing that was stored but not used goes away again.
func (p *macPairing) end(s *codeSession, reason string) {
	stored := s.state == "finishing"
	if s.state != "waiting" && !stored {
		return
	}
	if stored && reason == "stopped" {
		reason = "unfinished" // the Kindle may already have its half
	}
	s.state, s.reason = "ended", reason
	s.shut(nil)
	if s.timer != nil {
		s.timer.Stop()
	}
	if stored {
		p.a.endSync()
		_ = forgetPeer(p.home)
	}
}

func (p *macPairing) accept(s *codeSession, ln net.Listener, link netip.Prefix) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		from, err := netip.ParseAddrPort(conn.RemoteAddr().String())
		// Only a device on this same network can have been given this code.
		if err != nil || !link.Contains(from.Addr().Unmap()) || !p.admit(s, conn) {
			conn.Close()
			continue
		}
		go func() {
			defer p.leave(s, conn)
			p.serve(s, conn, link.Addr())
		}()
	}
}

func hostOf(conn net.Conn) string {
	host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	return host
}

func (p *macPairing) admit(s *codeSession, conn net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	same := 0
	for _, other := range s.conns {
		if hostOf(other) == hostOf(conn) {
			same++
		}
	}
	if s.state != "waiting" || same >= maxPairHost {
		return false
	}
	if len(s.conns) >= maxPairConns {
		// The oldest makes room, so silent ones cannot shut the reader out.
		s.conns[0].Close()
		s.conns = s.conns[1:]
	}
	s.conns = append(s.conns, conn)
	return true
}

func (p *macPairing) leave(s *codeSession, conn net.Conn) {
	conn.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	s.conns = slices.DeleteFunc(s.conns, func(other net.Conn) bool { return other == conn })
}

func (p *macPairing) serve(s *codeSession, conn net.Conn, at netip.Addr) {
	_ = conn.SetDeadline(time.Now().Add(pairExchange))
	hello, err := receivePair(conn)
	if err != nil {
		return
	}
	if hello.V != pairVersion {
		_ = sendPair(conn, pairMessage{Error: "version"})
		return
	}
	card, problem := readCard(hello.Card, readerName)
	if problem != "" {
		_ = sendPair(conn, pairMessage{Error: problem})
		return
	}
	p.mu.Lock()
	secret, live := s.secret, s.state == "waiting"
	p.mu.Unlock()
	if !live {
		_ = sendPair(conn, pairMessage{Error: "ended"})
		return
	}
	key, err := newSpake(false, readerName, macName, codeNumber(secret))
	if err != nil {
		return
	}
	theirs := fingerprint(card.Raw)
	if key.finish(hello.Share, boundCards(theirs, s.own.fingerprint)) != nil {
		_ = sendPair(conn, pairMessage{Error: "bad"})
		return
	}
	// Our confirmation waits until theirs is right. Sent earlier, it would let
	// a stranger test a guess and hang up before the guess is counted.
	if sendPair(conn, pairMessage{Card: string(s.own.public), Share: key.share}) != nil {
		return
	}
	answer, err := receivePair(conn)
	if err != nil {
		return
	}
	addresses := p.reach(at)
	_ = sendPair(conn, p.settle(s, conn, key, answer.Confirm, hello.Card, theirs, addresses))
}

// settle decides on one attempt and gives the reply. Everything happens under
// one lock, so attempts that arrive together are still counted one by one.
func (p *macPairing) settle(s *codeSession, conn net.Conn, key *spake, confirm []byte, card, theirs string, addresses []string) pairMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.state == "waiting" && p.ranOut(s) {
		p.end(s, "expired")
	}
	if s.state != "waiting" {
		return pairMessage{Error: "ended"}
	}
	if !key.confirmed(confirm) {
		s.left--
		if left := s.left; left > 0 {
			return pairMessage{Error: "wrong", Left: left}
		}
		// Keep this connection open for the answer.
		s.conns = slices.DeleteFunc(s.conns, func(other net.Conn) bool { return other == conn })
		p.end(s, "wrong")
		return pairMessage{Error: "wrong"}
	}
	// The code is used up from here on, whatever happens next.
	s.shut(conn)
	if err := storePairing(p.home, macName, s.own, card, theirs, nil); err != nil {
		s.state, s.reason = "ended", "storage"
		if errors.Is(err, errPaired) {
			s.reason = "paired"
		}
		return pairMessage{Error: "storage"}
	}
	s.state = "finishing"
	p.a.beginSync(p.home, p.listen)
	s.timer = time.AfterFunc(p.proof, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.end(s, "unfinished")
	})
	return pairMessage{Confirm: key.confirmation(), Box: seal(key, addresses)}
}

// proven is asked at every request over sync but the reader's probe. The first
// one shows that the pairing is final on the reader, and makes it final here.
// The reader sends pairFinal for this, and any request of sync does as well.
func (p *macPairing) proven() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.last
	if s == nil || s.state == "waiting" || s.state == "paired" {
		return true
	}
	if s.state != "finishing" || provePairing(p.home) != nil {
		return false
	}
	s.timer.Stop()
	s.state = "paired"
	return true
}

func (p *macPairing) view(s *codeSession) pairView {
	v := pairView{ID: s.id, State: s.state, Reason: s.reason, Message: here(pairReasons[s.reason])}
	switch s.state {
	case "waiting":
		v.Message = "On your Kindle, tap the sync button, then Pair a Mac. Type this code."
		if s.left == 2 {
			v.Message = "A wrong code was typed. 2 tries are left."
		} else if s.left == 1 {
			v.Message = "A wrong code was typed. 1 try is left."
		}
		v.Seconds = max(0, int((p.life - p.now().Sub(s.started)).Seconds()))
		for _, link := range networks(s.links) {
			v.Codes = append(v.Codes, codeView{pairCode(link, s.secret), networkName(link)})
		}
	case "finishing":
		v.Message = "The code is right. Finishing on both devices."
	case "paired":
		v.Message = "Paired. Your desk is now shared with your Kindle."
	}
	return v
}

// networkName is 192.168.1.x for the usual home network.
func networkName(link netip.Prefix) string {
	if link.Bits() == 24 {
		name := link.Addr().String()
		return name[:strings.LastIndexByte(name, '.')] + ".x"
	}
	return link.Masked().String()
}

func (p *macPairing) status(id string) (pairView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil || p.last.id != id {
		return pairView{}, false
	}
	p.last.seen = p.now()
	return p.view(p.last), true
}

func (p *macPairing) stop(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil || p.last.id != id {
		return false
	}
	p.end(p.last, "stopped")
	return true
}

func (p *macPairing) unpair() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.last; p.closed || s != nil && (s.state == "waiting" || s.state == "finishing") {
		return pairRefusal("busy")
	}
	p.a.endSync()
	if forgetPeer(p.home) != nil {
		return pairRefusal("unpair")
	}
	return nil
}

func (p *macPairing) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.last != nil {
		p.end(p.last, "stopped")
	}
}

// servePairing answers the app's window and the pixel command on the private
// control socket. The code never leaves it.
func (a *app) servePairing(w http.ResponseWriter, r *http.Request) {
	body, ok := controlBody(w, r, 256)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var q struct {
		Action, ID string
		Replace    bool
	}
	if !store.ValidDocument(body) || json.Unmarshal(body, &q) != nil {
		controlFail(w, 422, "Check the request.")
		return
	}
	if a.pairing == nil {
		controlFail(w, 503, "recovery")
		return
	}
	var view pairView
	var err error
	switch q.Action {
	case "start":
		view, err = a.pairing.start(q.Replace)
	case "status":
		if view, ok = a.pairing.status(q.ID); !ok {
			err = pairRefusal("stopped")
		}
	case "stop":
		if !a.pairing.stop(q.ID) {
			err = pairRefusal("stopped")
		}
		view.State = "ended"
	case "unpair":
		err = a.pairing.unpair()
		view.State, view.Message = "unpaired", here("This Mac is unpaired. If your Kindle still shows a Mac, unpair it there too.")
	default:
		controlFail(w, 422, "Check the request.")
		return
	}
	var refusal pairRefusal
	if errors.As(err, &refusal) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		json.NewEncoder(w).Encode(map[string]string{"error": refusal.Error(), "reason": string(refusal)})
		return
	}
	controlReply(w, view)
}
