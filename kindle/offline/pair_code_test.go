package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Both sides on loopback, with their own homes, desks and ports. The same code
// runs as in the programs. Only the network and the times are stand-ins.
type codePair struct {
	t           *testing.T
	mac, reader *app
	m           *macPairing
	r           *readerPairing
	cookie      *http.Cookie
}

func newCodePair(t *testing.T) *codePair {
	t.Helper()
	p := &codePair{t: t}
	p.mac = openDesk(t, filepath.Join(privateRoot(t), "mac"), newDesk(time.Now()))
	p.reader = openDesk(t, filepath.Join(privateRoot(t), "reader"), newDesk(time.Now()))
	p.m = newMacPairing(p.mac, filepath.Join(privateRoot(t), "Sync"), freePort(t))
	p.m.port = portOf(freePort(t))
	p.r = newReaderPairing(p.reader, filepath.Join(privateRoot(t), "client"))
	p.r.port, p.r.use = p.m.port, 4*time.Second
	p.r.links = func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("127.0.0.9/24")} }
	p.mac.pairing, p.reader.dialing = p.m, p.r
	t.Cleanup(func() { p.m.close(); p.r.close(); p.mac.endSync(); p.reader.endSync() })
	return p
}

func portOf(address string) string { _, port, _ := net.SplitHostPort(address); return port }

func (p *codePair) show() pairView {
	p.t.Helper()
	v, err := p.m.start(false)
	if err != nil || v.State != "waiting" || len(v.Codes) != 1 || len(v.Codes[0].Digits) != 9 {
		p.t.Fatal("no code", v, err)
	}
	return v
}

func (p *codePair) typed(code string) readerView {
	p.t.Helper()
	p.r.start(code)
	p.r.work.Wait()
	return p.r.view()
}

func (p *codePair) state(id string) pairView {
	p.t.Helper()
	v, ok := p.m.status(id)
	if !ok {
		p.t.Fatal("the code is unknown")
	}
	return v
}

// settled waits for the reader's first request of sync, which makes the pairing
// final on the Mac.
func (p *codePair) settled(id string) {
	p.t.Helper()
	soon(p.t, "a final pairing on the Mac", func() bool { return p.state(id).State == "paired" })
	if present(filepath.Join(p.m.home, unprovenMark)) || present(filepath.Join(p.r.home, unprovenMark)) {
		p.t.Fatal("a mark was left")
	}
}

// nothing checks that neither side kept any part of a pairing.
func (p *codePair) nothing() {
	p.t.Helper()
	for _, home := range []string{p.m.home, p.r.home} {
		if present(home) {
			entries, _ := os.ReadDir(home)
			p.t.Fatal("left behind", home, entries)
		}
	}
	if p.mac.peerNews() != "" || p.reader.peerNews() != "" {
		p.t.Fatal("sync runs without a pairing")
	}
}

func (p *codePair) deaf() {
	p.t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		conn, err := net.Dial("tcp4", "127.0.0.1:"+p.m.port)
		if err != nil {
			return
		}
		conn.Close()
		if time.Now().After(deadline) {
			p.t.Fatal("still listening")
		}
	}
}

func (p *codePair) dial() net.Conn {
	p.t.Helper()
	conn, err := net.Dial("tcp4", "127.0.0.1:"+p.m.port)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	return conn
}

func other(code string) string {
	last := byte('0' + (code[len(code)-1]-'0'+1)%10)
	return code[:len(code)-1] + string(last)
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never happened:", what)
		}
	}
}

func TestCodesNameOneAddress(t *testing.T) {
	for _, c := range []struct{ mac, reader, code string }{
		{"192.168.1.7/24", "192.168.1.20/24", "007123456"},
		{"192.168.1.254/24", "192.168.1.20/24", "254123456"},
		{"10.1.2.3/16", "10.1.200.9/16", "00515123456"},
		{"10.1.2.3/8", "10.200.0.1/8", "00066051123456"},
		{"172.16.5.130/25", "172.16.5.140/25", "002123456"},
		{"192.168.9.66/26", "192.168.9.70/26", "02123456"},
		{"192.168.4.9/22", "192.168.7.1/22", "0009123456"},
		{"10.0.0.1/30", "10.0.0.2/30", "1123456"},
	} {
		mac, reader := netip.MustParsePrefix(c.mac), netip.MustParsePrefix(c.reader)
		if got := pairCode(mac, "123456"); got != c.code {
			t.Error(c.mac, got)
		}
		at, secret := readCode(c.code, []netip.Prefix{reader})
		if len(at) != 1 || at[0] != mac.Addr() || secret != "123456" {
			t.Error(c.reader, at, secret)
		}
	}
	home := []netip.Prefix{netip.MustParsePrefix("192.168.1.20/24")}
	for _, bad := range []string{"", "123456", "00123456", "0007123456", "000123456", "255123456", "300123456", "020123456",
		"00712345a", "007 12345", "+07123456", "007123456007123456"} {
		if at, _ := readCode(bad, home); at != nil {
			t.Error("accepted", bad, at)
		}
	}
	// Two networks of one size are both possible. A third is not.
	two := append(home, netip.MustParsePrefix("10.0.0.5/24"), netip.MustParsePrefix("172.16.0.5/16"))
	if at, _ := readCode("007123456", two); len(at) != 2 {
		t.Error(at)
	}
	// Two adapters on one network need one code.
	if got := networks([]netip.Prefix{home[0], netip.MustParsePrefix("192.168.1.21/24"), two[1]}); len(got) != 2 {
		t.Error(got)
	}
	seen := map[string]bool{}
	for range 200 {
		s, err := newSecret()
		if err != nil || len(s) != secretDigits || strings.Trim(s, "0123456789") != "" {
			t.Fatal(s, err)
		}
		seen[s] = true
	}
	if len(seen) < 190 {
		t.Fatal("secrets repeat")
	}
}

func TestPairMessagesHaveALimit(t *testing.T) {
	framed := func(n int, data string) io.Reader {
		return strings.NewReader(string(binary.BigEndian.AppendUint16(nil, uint16(n))) + data)
	}
	if m, err := receivePair(framed(17, `{"v":1,"left":2} `)); err != nil || m.Left != 2 {
		t.Fatal(m, err)
	}
	for name, r := range map[string]io.Reader{"empty": framed(0, ""), "short": framed(50, `{"v":1}`), "no size": strings.NewReader("\x00"),
		"large": framed(maxPairMessage+1, `{"v":1}`+strings.Repeat(" ", maxPairMessage-6)), "not JSON": framed(3, "abc")} {
		if _, err := receivePair(r); err == nil {
			t.Error("accepted", name)
		}
	}
	if sendPair(io.Discard, pairMessage{Card: strings.Repeat("x", maxPairMessage)}) == nil {
		t.Error("sent too much")
	}
}

// From nothing to a shared desk, over the control socket's and the page's own
// requests, without a restart.
func TestACodePairsTwoDesksAndSyncStarts(t *testing.T) {
	p := newCodePair(t)
	control := httptest.NewServer(p.mac.controlRoutes())
	defer control.Close()
	ask := func(body string) (int, map[string]any) {
		t.Helper()
		resp, err := http.Post(control.URL+"/pair", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]any
		json.NewDecoder(resp.Body).Decode(&got)
		return resp.StatusCode, got
	}
	tap := func(route, body string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "http://"+host+"/v2/"+route, strings.NewReader(body))
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("X-Pixel", p.reader.write)
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: p.reader.cookie})
		w := httptest.NewRecorder()
		p.reader.ServeHTTP(w, r)
		var got map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatal(route, w.Code, w.Body)
		}
		return got
	}
	if tap("peer", "")["pair"] != true || tap("pair", "")["paired"] != false || tap("pair", "")["digits"] != 9.0 {
		t.Fatal("the page is not offered pairing")
	}
	code, shown := ask(`{"action":"start"}`)
	if code != 200 {
		t.Fatal(code, shown)
	}
	id := shown["id"].(string)
	digits := shown["codes"].([]any)[0].(map[string]any)["digits"].(string)
	if tap("pair", "code "+digits)["state"] != "working" {
		t.Fatal("the reader did not begin")
	}
	soon(t, "paired reader", func() bool { return tap("pair", "")["state"] == "paired" })
	p.settled(id)
	if _, got := ask(`{"action":"status","id":"` + id + `"}`); got["state"] != "paired" || got["codes"] != nil {
		t.Fatal(got)
	}
	p.deaf()
	edit(t, p.reader, set("pet", "owl"))
	soon(t, "an edit on the Mac", func() bool { r, _ := p.mac.current(); return strings.Contains(string(r.State), `"owl"`) })
	edit(t, p.mac, set("theme", "press"))
	soon(t, "an edit on the reader", func() bool { r, _ := p.reader.current(); return strings.Contains(string(r.State), `"press"`) })
	soon(t, "both connected", func() bool { return p.mac.peerNews() == "connected" && p.reader.peerNews() == "connected" })

	// Exactly the files that pairing over SSH leaves.
	names := func(home string) string {
		var list []string
		entries, _ := os.ReadDir(home)
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "before-") {
				list = append(list, e.Name())
			}
			if info, _ := e.Info(); info.Mode().Perm() != 0600 {
				t.Error(e.Name(), info.Mode())
			}
		}
		return strings.Join(list, " ")
	}
	if got := names(p.m.home); got != "identity.key peer.pem public.pem" {
		t.Error(got)
	}
	if got := names(p.r.home); got != "addresses identity.key peer.pem public.pem" {
		t.Error(got)
	}
	read := func(parts ...string) []byte { data, _ := os.ReadFile(filepath.Join(parts...)); return data }
	if !bytes.Equal(read(p.m.home, "peer.pem"), read(p.r.home, "public.pem")) || !bytes.Equal(read(p.r.home, "peer.pem"), read(p.m.home, "public.pem")) {
		t.Fatal("the certificates do not match")
	}

	// An existing pairing is never replaced by itself.
	before := read(p.r.home, "identity.key")
	if code, got := ask(`{"action":"start"}`); code != 422 || got["reason"] != "paired" {
		t.Fatal(code, got)
	}
	if got := tap("pair", "code "+digits); got["reason"] != "paired" || got["paired"] != true {
		t.Fatal(got)
	}
	if !bytes.Equal(before, read(p.r.home, "identity.key")) || p.reader.peerNews() != "connected" {
		t.Fatal("the pairing was damaged")
	}

	// Unpair both and pair again, still in the same two processes.
	copied := agendaPath(p.reader.dir)
	if err := os.WriteFile(copied, []byte(`{"asof":1,"calendars":[],"events":[],"off":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := tap("pair", "unpair"); got["paired"] != false || tap("peer", "")["peer"] != "" {
		t.Fatal(got)
	}
	if _, err := os.Stat(copied); !os.IsNotExist(err) {
		t.Fatal("kept a calendar copy that nothing updates")
	}
	if code, got := ask(`{"action":"unpair"}`); code != 200 || got["state"] != "unpaired" {
		t.Fatal(code, got)
	}
	_, shown = ask(`{"action":"start"}`)
	tap("pair", "code "+shown["codes"].([]any)[0].(map[string]any)["digits"].(string))
	soon(t, "a second pairing", func() bool { return p.mac.peerNews() == "connected" && p.reader.peerNews() == "connected" })
	// A repeated pairing must also work from disk.
	p.reader.beginSync(p.r.home, "")
	soon(t, "sync after a restart", func() bool { return p.reader.peerNews() == "connected" })
}

func TestOnlyThePageMayPair(t *testing.T) {
	p := newCodePair(t)
	for name, change := range map[string]func(*http.Request){
		"no cookie":      func(r *http.Request) { r.Header.Del("Cookie") },
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "http://example.invalid") },
		"another writer": func(r *http.Request) { r.Header.Set("X-Pixel", "x") },
	} {
		r := httptest.NewRequest("POST", "http://"+host+"/v2/pair", strings.NewReader("unpair"))
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("X-Pixel", p.reader.write)
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: p.reader.cookie})
		change(r)
		w := httptest.NewRecorder()
		if p.reader.ServeHTTP(w, r); w.Code != 403 {
			t.Error(name, w.Code)
		}
	}
	w := httptest.NewRecorder()
	p.mac.servePair(w, httptest.NewRequest("POST", "/v2/pair", strings.NewReader("code 001123456")))
	if w.Code != 403 {
		t.Error("the Mac's page can dial")
	}
}

func TestAWrongCodeCountsAndThreeEndIt(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	good := v.Codes[0].Digits
	for left := 2; left >= 0; left-- {
		got := p.typed(other(good))
		if got.State != "failed" || got.Reason != "wrong" || p.r.left != left {
			t.Fatal(left, got, p.r.left)
		}
		p.nothing()
	}
	if got := p.state(v.ID); got.State != "ended" || got.Reason != "wrong" {
		t.Fatal(got)
	}
	p.deaf()
	if got := p.typed(good); got.Reason != "absent" {
		t.Fatal("a used up code still works", got)
	}
	p.nothing()
	// Two wrong ones and then the right one is fine.
	v = p.show()
	p.typed(other(v.Codes[0].Digits))
	p.typed(other(v.Codes[0].Digits))
	if got := p.typed(v.Codes[0].Digits); got.State != "paired" {
		t.Fatal(got)
	}
	p.settled(v.ID)
}

// guess takes part in the exchange by hand, up to its own confirmation.
func (p *codePair) guess(conn net.Conn, secret string) (*spake, pairMessage) {
	p.t.Helper()
	own, _ := newIdentity(readerName)
	key, _ := newSpake(true, readerName, macName, codeNumber(secret))
	if err := sendPair(conn, pairMessage{Card: string(own.public), Share: key.share}); err != nil {
		p.t.Fatal(err)
	}
	hello, err := receivePair(conn)
	if err != nil {
		p.t.Fatal(err)
	}
	card, problem := readCard(hello.Card, macName)
	if problem != "" || key.finish(hello.Share, boundCards(own.fingerprint, fingerprint(card.Raw))) != nil {
		p.t.Fatal(problem)
	}
	return key, hello
}

// Many guesses at the same moment still get three tries between them, and the
// Mac says nothing that could be tested before it has counted.
func TestParallelGuessesShareTheThreeTries(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	var conns []net.Conn
	var keys []*spake
	for range maxPairHost {
		conn := p.dial()
		key, hello := p.guess(conn, "000000")
		if hello.Confirm != nil || hello.Box != nil {
			t.Fatal("the Mac confirmed first")
		}
		conns, keys = append(conns, conn), append(keys, key)
	}
	var work sync.WaitGroup
	var mu sync.Mutex
	replies := map[string]int{}
	for i, conn := range conns {
		work.Add(1)
		go func() {
			defer work.Done()
			_ = sendPair(conn, pairMessage{Confirm: keys[i].confirmation()})
			m, _ := receivePair(conn)
			mu.Lock()
			replies[m.Error]++
			mu.Unlock()
		}()
	}
	work.Wait()
	if replies["wrong"] != 3 || p.state(v.ID).Reason != "wrong" {
		t.Fatal(replies, p.state(v.ID))
	}
	p.nothing()
}

func TestARecordedExchangeIsWorthNothing(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	code := v.Codes[0].Digits
	conn := p.dial()
	own, _ := newIdentity(readerName)
	key, _ := newSpake(true, readerName, macName, codeNumber(code[3:]))
	first := pairMessage{Card: string(own.public), Share: key.share}
	_ = sendPair(conn, first)
	hello, _ := receivePair(conn)
	card, _ := readCard(hello.Card, macName)
	if key.finish(hello.Share, boundCards(own.fingerprint, fingerprint(card.Raw))) != nil {
		t.Fatal("no key")
	}
	second := pairMessage{Confirm: key.confirmation()}
	conn.Close()
	// The right confirmation, but for an exchange that is over.
	again := p.dial()
	_ = sendPair(again, first)
	receivePair(again)
	_ = sendPair(again, second)
	if m, err := receivePair(again); err != nil || m.Error != "wrong" || m.Left != 2 {
		t.Fatal(m, err)
	}
	p.nothing()
	if got := p.typed(code); got.State != "paired" {
		t.Fatal(got)
	}
}

func TestACodeWorksOnce(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	secret := v.Codes[0].Digits[3:]
	a, b := p.dial(), p.dial()
	keyA, _ := p.guess(a, secret)
	keyB, _ := p.guess(b, secret)
	_ = sendPair(a, pairMessage{Confirm: keyA.confirmation()})
	m, err := receivePair(a)
	if err != nil || !keyA.confirmed(m.Confirm) || len(unseal(keyA, m.Box)) != 1 {
		t.Fatal(m, err)
	}
	_ = sendPair(b, pairMessage{Confirm: keyB.confirmation()})
	if m, err := receivePair(b); err == nil && m.Error == "" {
		t.Fatal("used twice")
	}
	p.deaf()
	// This stranger never used the pairing, so closing the window removes it.
	if p.state(v.ID).State != "finishing" || !occupied(p.m.home) || !p.m.stop(v.ID) {
		t.Fatal(p.state(v.ID))
	}
	p.nothing()
}

func TestACodeExpires(t *testing.T) {
	p := newCodePair(t)
	var mu sync.Mutex
	var ahead time.Duration
	p.m.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Now().Add(ahead) }
	p.m.lease = time.Hour
	move := func(d time.Duration) { mu.Lock(); ahead = d; mu.Unlock() }
	v := p.show()
	move(codeLife - 5*time.Second)
	time.Sleep(600 * time.Millisecond)
	if got := p.state(v.ID); got.State != "waiting" || got.Seconds > 5 {
		t.Fatal(got)
	}
	// An exchange that began in time does not outlive the code either.
	conn := p.dial()
	key, _ := p.guess(conn, v.Codes[0].Digits[3:])
	p.m.mu.Lock()
	move(codeLife)
	p.m.mu.Unlock()
	_ = sendPair(conn, pairMessage{Confirm: key.confirmation()})
	if m, err := receivePair(conn); err == nil && m.Error != "ended" {
		t.Fatal(m)
	}
	soon(t, "expiry", func() bool { return p.state(v.ID).Reason == "expired" })
	p.deaf()
	p.nothing()
}

func TestACodeEndsWithItsWindow(t *testing.T) {
	p := newCodePair(t)
	var gone atomic.Bool
	links := p.m.links
	p.m.links = func() []netip.Prefix {
		if gone.Load() {
			return nil
		}
		return links()
	}
	lease := func(d time.Duration) { p.m.mu.Lock(); p.m.lease = d; p.m.mu.Unlock() }
	v := p.show()
	if _, err := p.m.start(false); err != pairRefusal("busy") {
		t.Fatal("two codes at once", err)
	}
	if p.m.stop("another") || !p.m.stop(v.ID) || p.state(v.ID).Reason != "stopped" {
		t.Fatal("not stopped")
	}
	p.deaf()
	// Nobody asks any more, as after a crash of the window.
	lease(300 * time.Millisecond)
	p.show()
	p.deaf()
	lease(codeLease)
	// Another network.
	v = p.show()
	gone.Store(true)
	soon(t, "the end", func() bool { return p.state(v.ID).Reason == "network" })
	p.deaf()
	if _, err := p.m.start(false); err != pairRefusal("offline") {
		t.Fatal(err)
	}
	p.nothing()
}

// swap passes messages on and lets a test change them, as a device between the
// two could.
func (p *codePair) swap(change func(step int, m *pairMessage)) {
	p.t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { ln.Close() })
	p.r.port = portOf(ln.Addr().String())
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp4", "127.0.0.1:"+p.m.port)
			if err != nil {
				from.Close()
				continue
			}
			for step := range 4 {
				a, b := from, to
				if step%2 == 1 {
					a, b = to, from
				}
				m, err := receivePair(a)
				if err != nil {
					break
				}
				change(step, &m)
				sendPair(b, m)
			}
			from.Close()
			to.Close()
		}
	}()
}

func TestASwappedMessageIsNoticed(t *testing.T) {
	evilReader, _ := newIdentity(readerName)
	evilMac, _ := newIdentity(macName)
	for name, c := range map[string]struct {
		change func(step int, m *pairMessage)
		reason string
	}{
		"nothing": {func(int, *pairMessage) {}, ""},
		"the reader's certificate": {func(step int, m *pairMessage) {
			if step == 0 {
				m.Card = string(evilReader.public)
			}
		}, "wrong"},
		"the Mac's certificate": {func(step int, m *pairMessage) {
			if step == 1 {
				m.Card = string(evilMac.public)
			}
		}, "wrong"},
		"the Mac's confirmation": {func(step int, m *pairMessage) {
			if step == 3 {
				m.Confirm[0] ^= 1
			}
		}, "stranger"},
		"the addresses": {func(step int, m *pairMessage) {
			if step == 3 {
				m.Box[0] ^= 1
			}
		}, "stranger"},
	} {
		p := newCodePair(t)
		if c.reason != "" { // a slow disk needs the usual time to finish a true pairing
			p.m.proof = 500 * time.Millisecond
		}
		v := p.show()
		p.swap(c.change)
		got := p.typed(v.Codes[0].Digits)
		if got.Reason != c.reason {
			t.Error(name, got)
		}
		if c.reason == "" {
			p.settled(v.ID)
			continue
		}
		if present(p.r.home) {
			t.Error(name, "stored on the reader")
		}
		// A Mac that already stored its half drops it by itself.
		if s := p.state(v.ID); s.State == "waiting" {
			p.m.stop(v.ID)
		}
		soon(t, "a clean Mac after "+name, func() bool { return p.state(v.ID).State == "ended" })
		p.nothing()
	}
}

// Whoever answers in the Mac's place without the code gets nothing stored.
func TestAFalseMacIsRefused(t *testing.T) {
	p := newCodePair(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:"+p.m.port)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	guessed := make(chan bool, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		own, _ := newIdentity(macName)
		key, _ := newSpake(false, readerName, macName, codeNumber("000000"))
		hello, _ := receivePair(conn)
		card, _ := readCard(hello.Card, readerName)
		key.finish(hello.Share, boundCards(fingerprint(card.Raw), own.fingerprint))
		sendPair(conn, pairMessage{Card: string(own.public), Share: key.share})
		m, _ := receivePair(conn)
		guessed <- key.confirmed(m.Confirm)
		sendPair(conn, pairMessage{Confirm: key.confirmation(), Box: seal(key, []string{"127.0.0.1:1"})})
	}()
	if got := p.typed("001123456"); got.Reason != "stranger" || <-guessed {
		t.Fatal(got)
	}
	p.nothing()
}

func TestBadAndSlowClientsAreDropped(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	own, _ := newIdentity(readerName)
	mac, _ := newIdentity(macName)
	key, _ := newSpake(true, readerName, macName, codeNumber("1"))
	for name, m := range map[string]pairMessage{
		"no card":    {Share: key.share},
		"a Mac card": {Card: string(mac.public), Share: key.share},
		"no share":   {Card: string(own.public)},
		"bad share":  {Card: string(own.public), Share: make([]byte, 65)},
	} {
		conn := p.dial()
		_ = sendPair(conn, m)
		if got, err := receivePair(conn); err != nil || got.Error != "bad" || got.Share != nil {
			t.Error(name, got, err)
		}
		conn.Close()
	}
	for _, raw := range []string{"\xff\xff" + strings.Repeat("x", 100), "\x00\x05abc", "GET / HTTP/1.1\r\n\r\n", "\x00\x03abc"} {
		conn := p.dial()
		io.WriteString(conn, raw)
		conn.(*net.TCPConn).CloseWrite()
		if data, _ := io.ReadAll(conn); len(data) != 0 {
			t.Errorf("answered %q with %q", raw, data)
		}
		conn.Close()
	}
	// None of that was a guess, so none of it used up a try.
	if p.m.last.left != codeTries {
		t.Fatal(p.m.last.left)
	}
	soon(t, "free places", func() bool { p.m.mu.Lock(); defer p.m.mu.Unlock(); return len(p.m.last.conns) == 0 })
	// One device can hold only a few connections, and none for long.
	began := time.Now()
	var held []net.Conn
	for range maxPairHost {
		held = append(held, p.dial())
	}
	soon(t, "held connections", func() bool { p.m.mu.Lock(); defer p.m.mu.Unlock(); return len(p.m.last.conns) == maxPairHost })
	extra := p.dial()
	if _, err := extra.Read(make([]byte, 1)); err != io.EOF && !strings.Contains(err.Error(), "reset") {
		t.Fatal("one device holds too many", err)
	}
	for _, conn := range held {
		_ = conn.SetDeadline(time.Now().Add(pairExchange + 3*time.Second))
		if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
			t.Fatal("a silent client stays", err)
		}
	}
	if took := time.Since(began); took > pairExchange+3*time.Second {
		t.Fatal(took)
	}
	if got := p.typed(v.Codes[0].Digits); got.State != "paired" {
		t.Fatal("the reader was shut out", got)
	}
}

// Everything the reader can meet before the exchange.
func TestTheReaderSaysWhatIsWrong(t *testing.T) {
	p := newCodePair(t)
	for code, reason := range map[string]string{"001123456": "absent", "0001123456": "length", "300123456": "length", "": "length"} {
		if got := p.typed(code); got.State != "failed" || got.Reason != reason || got.Message == "" {
			t.Error(code, got)
		}
	}
	p.r.links = func() []netip.Prefix { return nil }
	if got := p.typed("001123456"); got.Reason != "offline" || got.Digits != 0 {
		t.Error(got)
	}
	for _, list := range []map[string]string{pairReasons, readerReasons} {
		for reason, text := range list {
			if strings.ContainsAny(text, "—") || (text == "" && reason != "stopped") {
				t.Error(reason, text)
			}
		}
	}
	p.nothing()
}

// The Mac is gone right after it confirmed. Neither side keeps its half.
func TestAPairingNobodyUsedGoesAway(t *testing.T) {
	p := newCodePair(t)
	p.r.use, p.m.proof = 600*time.Millisecond, 1500*time.Millisecond
	v := p.show()
	p.swap(func(step int, m *pairMessage) {
		if step == 3 {
			// The answer arrives, but sync on the Mac cannot be reached.
			p.mac.endSync()
		}
	})
	if got := p.typed(v.Codes[0].Digits); got.Reason != "unfinished" {
		t.Fatal(got)
	}
	soon(t, "the Mac giving up", func() bool { return p.state(v.ID).Reason == "unfinished" })
	p.nothing()
}

func TestAnInterruptedPairingIsRemovedAtTheNextStart(t *testing.T) {
	files := []string{unprovenMark, "identity.key", "public.pem", "peer.pem", "addresses"}
	for kept := 1; kept <= len(files); kept++ {
		for _, copies := range []bool{false, true} {
			home := filepath.Join(privateRoot(t), "Sync")
			os.Mkdir(home, 0700)
			for _, name := range files[:kept] {
				os.WriteFile(filepath.Join(home, name), []byte("x"), 0600)
			}
			if copies {
				os.WriteFile(filepath.Join(home, "before-1.json"), []byte("{}"), 0600)
			}
			a := &app{}
			if got := a.offerPairing(filepath.Join(filepath.Dir(home), "control.sock"), home, ""); got != "" || a.pairing.home != home {
				t.Error("sync would start with half a pairing", got)
			}
			if occupied(home) || present(filepath.Join(home, "before-1.json")) != copies {
				t.Error(kept, "files were left, or a copy of a desk was lost")
			}
		}
	}
	// A finished pairing is left alone, and so is one made over SSH.
	macPeer, _ := pairFixture(t)
	a := &app{}
	if a.offerPairing("/x/control.sock", macPeer.home, "") != macPeer.home || !macPeer.active() {
		t.Error("a good pairing was removed")
	}
	if b := (&app{}); b.offerPairing("", "", "") != "" || b.pairing != nil || b.dialing != nil {
		t.Error("a plain desk offers pairing")
	}
}

func TestAFailedStoreLeavesNothing(t *testing.T) {
	mac, _ := newIdentity(macName)
	reader, _ := newIdentity(readerName)
	card := func(id identity) (string, string) { return string(id.public), id.fingerprint }
	home := filepath.Join(privateRoot(t), "home")
	public, print := card(mac)
	good := []string{"127.0.0.1:9444"}
	for name, fails := range map[string]func() error{
		"wrong fingerprint": func() error { return storePairing(home, readerName, reader, public, reader.fingerprint, good) },
		"no address":        func() error { return storePairing(home, readerName, reader, public, print, nil) },
		"public address":    func() error { return storePairing(home, readerName, reader, public, print, []string{"8.8.8.8:9444"}) },
		"same role":         func() error { return storePairing(home, macName, mac, public, print, nil) },
	} {
		if fails() == nil || present(home) {
			t.Error(name)
		}
	}
	if storePairing(home, readerName, reader, public, print, good) != nil {
		t.Fatal("could not store")
	}
	before, _ := os.ReadFile(filepath.Join(home, "identity.key"))
	if storePairing(home, readerName, reader, public, print, good) != errPaired {
		t.Fatal("stored twice")
	}
	if after, _ := os.ReadFile(filepath.Join(home, "identity.key")); !bytes.Equal(before, after) {
		t.Fatal("the first pairing was damaged")
	}
	if usePairing(ctxFor(t, 200*time.Millisecond), home) {
		t.Fatal("proved by nobody")
	}
}

// The first Mac's address list must hold at most what a reader accepts.
func TestTheAddressListFits(t *testing.T) {
	p := newMacPairing(&app{}, "/x", "")
	p.name = func() string { return "some-mac.local" }
	at := netip.MustParseAddr("192.168.1.7")
	got := p.addresses(at)
	if len(got) < 2 || len(got) > maxAddresses || got[0] != "192.168.1.7:9444" || got[len(got)-1] != "some-mac.local:9444" || len(cleanAddresses(got)) != len(got) {
		t.Fatal(got)
	}
	if runtime.GOOS == "darwin" && p.port == hubPort {
		t.Fatal("pairing shares the sync port")
	}
}

func ctxFor(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// ready carries out the reader's part by hand up to the stored pairing, so a
// test can stop anywhere after that.
func (p *codePair) ready(v pairView) {
	p.t.Helper()
	conn := p.dial()
	own, _ := newIdentity(readerName)
	key, _ := newSpake(true, readerName, macName, codeNumber(v.Codes[0].Digits[3:]))
	_ = sendPair(conn, pairMessage{Card: string(own.public), Share: key.share})
	hello, err := receivePair(conn)
	if err != nil {
		p.t.Fatal(err)
	}
	card, _ := readCard(hello.Card, macName)
	theirs := fingerprint(card.Raw)
	if key.finish(hello.Share, boundCards(own.fingerprint, theirs)) != nil {
		p.t.Fatal("no key")
	}
	_ = sendPair(conn, pairMessage{Confirm: key.confirmation()})
	last, err := receivePair(conn)
	if err != nil || storePairing(p.r.home, readerName, own, hello.Card, theirs, unseal(key, last.Box)) != nil {
		p.t.Fatal(last, err)
	}
}

// The reader got its answer and lost power before it removed its mark.
func TestAnAnswerAloneDoesNotFinishTheMac(t *testing.T) {
	p := newCodePair(t)
	p.m.proof = 2 * time.Second
	v := p.show()
	p.ready(v)
	if !usePairing(ctxFor(t, 5*time.Second), p.r.home) {
		t.Fatal("no answer")
	}
	if p.state(v.ID).State != "finishing" || !present(filepath.Join(p.m.home, unprovenMark)) {
		t.Fatal("the Mac finished alone", p.state(v.ID))
	}
	soon(t, "the Mac giving up", func() bool { return p.state(v.ID).Reason == "unfinished" })
	if !settlePairing(p.r.home) {
		t.Fatal("the reader kept its half")
	}
	p.nothing()
}

// between puts a device between the reader and sync on the Mac. For each
// connection, counted from 1, plan says what gets through: "all", nothing after
// the handshake began ("no request") or everything but the answer ("no answer").
// Each request of pairing has a connection of its own.
func (p *codePair) between(plan func(n int) string) (count, lost *atomic.Int64) {
	p.t.Helper()
	count, lost = new(atomic.Int64), new(atomic.Int64)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { ln.Close() })
	p.m.reach = func(netip.Addr) []string { return []string{ln.Addr().String()} }
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			what := plan(int(count.Add(1)))
			to, err := net.Dial("tcp4", p.m.listen)
			if err != nil {
				from.Close()
				continue
			}
			// The reader's second flight ends the handshake and carries the request.
			var flights atomic.Int32
			pass := func(a, b net.Conn, each func(n int) bool) {
				defer a.Close()
				defer b.Close()
				buffer := make([]byte, 16384)
				for {
					n, err := a.Read(buffer)
					if err != nil {
						return
					}
					if each(n) {
						b.Write(buffer[:n])
					}
				}
			}
			go pass(from, to, func(n int) bool {
				if flights.Add(1) > 1 && what == "no request" {
					lost.Add(int64(n))
					from.Close()
					return false
				}
				return true
			})
			go pass(to, from, func(n int) bool {
				if flights.Load() > 1 && what == "no answer" {
					lost.Add(int64(n))
					return false
				}
				return true
			})
		}
	}()
	return count, lost
}

// Everything reaches the Mac, but its answers to the probe get lost.
func TestALostAnswerPairsNeither(t *testing.T) {
	p := newCodePair(t)
	p.r.use, p.m.proof = 2*time.Second, 4*time.Second
	_, lost := p.between(func(int) string { return "no answer" })
	v := p.show()
	got := p.typed(v.Codes[0].Digits)
	if got.Reason != "unfinished" || !strings.Contains(got.Message, "If your Mac says it is paired, unpair it there.") || lost.Load() == 0 {
		t.Fatal(got, lost.Load())
	}
	soon(t, "the Mac giving up", func() bool { return p.state(v.ID).Reason == "unfinished" })
	p.nothing()
}

// The connection is cut at each step around the finishing request. The first
// connection carries the probe. Wherever it is cut, the Mac is never paired
// alone, and the reader says "paired" only when the Mac is.
func TestCutsAroundTheFinishingRequest(t *testing.T) {
	for _, c := range []struct {
		name        string
		plan        func(n int) string
		reason      string // on the reader
		reader, mac bool   // paired in the end
	}{
		{"probe never arrives", func(int) string { return "no request" }, "unfinished", false, false},
		{"probe unanswered once", func(n int) string { return cutIf(n == 1, "no answer") }, "", true, true},
		{"finish cut once", func(n int) string { return cutIf(n == 2, "no request") }, "", true, true},
		{"finish unanswered once", func(n int) string { return cutIf(n == 2, "no answer") }, "", true, true},
		{"finish never arrives", func(n int) string { return cutIf(n > 1, "no request") }, "unconfirmed", true, false},
		{"finish never answered", func(n int) string { return cutIf(n > 1, "no answer") }, "unconfirmed", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newCodePair(t)
			p.r.use, p.r.last, p.m.proof = 1500*time.Millisecond, 2*time.Second, 5*time.Second
			p.between(c.plan)
			v := p.show()
			got := p.typed(v.Codes[0].Digits)
			if got.Reason != c.reason || (got.State == "paired") != (c.reason == "") || got.Paired != c.reader {
				t.Fatal(got)
			}
			if got.State == "paired" && p.state(v.ID).State != "paired" {
				t.Fatal("the reader said so before the Mac was")
			}
			soon(t, "an end on the Mac", func() bool { s := p.state(v.ID).State; return s == "paired" || s == "ended" })
			if s := p.state(v.ID); (s.State == "paired") != c.mac || occupied(p.m.home) != c.mac || occupied(p.r.home) != c.reader {
				t.Fatal(s, occupied(p.m.home), occupied(p.r.home))
			} else if !c.mac && !strings.Contains(s.Message, "If your Kindle shows a Mac, unpair it there first.") {
				t.Fatal(s.Message)
			}
		})
	}
}

func cutIf(cut bool, what string) string {
	if cut {
		return what
	}
	return "all"
}

// Power or the Mac went away right after the reader removed its mark.
func TestOnlyTheReaderCanBeLeftPaired(t *testing.T) {
	for _, back := range []bool{false, true} {
		p := newCodePair(t)
		p.m.proof = 2 * time.Second
		v := p.show()
		p.ready(v)
		if !usePairing(ctxFor(t, 5*time.Second), p.r.home) || provePairing(p.r.home) != nil {
			t.Fatal("no answer")
		}
		if back {
			// It opened again within the Mac's minute.
			p.reader.beginSync(p.r.home, "")
			p.settled(v.ID)
			continue
		}
		p.m.stop(v.ID)
		if got := p.state(v.ID); got.Reason != "unfinished" || occupied(p.m.home) || !occupied(p.r.home) {
			t.Fatal(got)
		}
	}
}

// Sync asks nothing of the Mac while the reader's own day is in doubt. Pairing
// must not depend on it.
func TestPairingFinishesWhileSyncWaits(t *testing.T) {
	p := newCodePair(t)
	p.reader = openDesk(t, filepath.Join(privateRoot(t), "ahead"), newDesk(time.Now().AddDate(0, 0, 3)))
	p.r.a, p.reader.dialing = p.reader, p.r
	v := p.show()
	if got := p.typed(v.Codes[0].Digits); got.State != "paired" || p.state(v.ID).State != "paired" {
		t.Fatal(got, p.state(v.ID))
	}
	if r, err := p.reader.current(); err != nil || ready(r.State) != errClock {
		t.Fatal("this desk could sync, so the test shows nothing")
	}
}

// Without the paired certificate the finishing request changes nothing.
func TestAStrangerCannotFinish(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	p.ready(v)
	_, stranger := pairFixture(t)
	request := func(certs []tls.Certificate) {
		conn, err := tls.Dial("tcp4", p.m.listen, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, Certificates: certs})
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		io.WriteString(conn, "HEAD "+pairFinal+" HTTP/1.1\r\nHost: "+macName+"\r\n\r\n")
		if data, _ := io.ReadAll(conn); bytes.Contains(data, []byte(" 204")) {
			t.Error("a stranger was answered")
		}
	}
	request(nil)
	request(stranger.config.Certificates)
	if p.state(v.ID).State != "finishing" {
		t.Fatal(p.state(v.ID))
	}
	if !finishPairing(ctxFor(t, 5*time.Second), p.r.home) || p.state(v.ID).State != "paired" {
		t.Fatal("the reader cannot finish")
	}
}

func TestACutConnectionIsNotAnEndedCode(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// One is cut before the Mac heard anything and one after it did.
	go func() {
		for whole := false; ; whole = true {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			hello, _ := receivePair(conn)
			if whole {
				to, _ := net.Dial("tcp4", "127.0.0.1:"+p.m.port)
				sendPair(to, hello)
				receivePair(to)
				to.Close()
			}
			conn.Close()
		}
	}()
	real := p.r.port
	p.r.port = portOf(ln.Addr().String())
	for range 2 {
		if got := p.typed(v.Codes[0].Digits); got.Reason != "cut" || !strings.Contains(got.Message, "same code again") {
			t.Fatal(got)
		}
	}
	p.r.port = real
	if got := p.typed(v.Codes[0].Digits); got.State != "paired" {
		t.Fatal("the same code no longer works", got)
	}
}

// A connection that was open while the code ended is told so.
func TestAnEndedCodeSaysSo(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	p.m.mu.Lock()
	s := p.m.last
	p.m.mu.Unlock()
	p.m.stop(v.ID)
	here, there := net.Pipe()
	defer here.Close()
	go func() { p.m.serve(s, there, netip.MustParseAddr("127.0.0.1")); there.Close() }()
	own, _ := newIdentity(readerName)
	key, _ := newSpake(true, readerName, macName, codeNumber("1"))
	_ = sendPair(here, pairMessage{Card: string(own.public), Share: key.share})
	if m, err := receivePair(here); err != nil || m.Error != "ended" {
		t.Fatal(m, err)
	}
}

func TestAFolderBehindALinkShowsNoCode(t *testing.T) {
	p := newCodePair(t)
	root := privateRoot(t)
	link := filepath.Join(privateRoot(t), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	p.m.home, p.r.home = filepath.Join(link, "Sync"), filepath.Join(link, "client")
	for range 2 {
		if _, err := p.m.start(false); err != pairRefusal("folder") {
			t.Fatal(err)
		}
		if got := p.typed("001123456"); got.Reason != "folder" || got.Paired {
			t.Fatal(got)
		}
	}
	p.deaf()
	if emptyHome(p.m.home) == nil || createdAnything(root) {
		t.Fatal("an empty folder was left behind")
	}
}

func createdAnything(dir string) bool { entries, _ := os.ReadDir(dir); return len(entries) != 0 }

func TestReplacingWaitsForACode(t *testing.T) {
	p := newCodePair(t)
	first := p.show()
	if got := p.typed(first.Codes[0].Digits); got.State != "paired" {
		t.Fatal(got)
	}
	p.settled(first.ID)
	before, _ := os.ReadFile(filepath.Join(p.m.home, "identity.key"))
	kept := func(why string) {
		t.Helper()
		after, _ := os.ReadFile(filepath.Join(p.m.home, "identity.key"))
		if len(before) == 0 || !bytes.Equal(before, after) || p.mac.peerNews() == "" {
			t.Fatal("unpaired for nothing:", why)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+p.m.port)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.m.start(true); err != pairRefusal("port") {
		t.Fatal(err)
	}
	kept("no port")
	ln.Close()
	links := p.m.links
	p.m.links = func() []netip.Prefix { return nil }
	if _, err := p.m.start(true); err != pairRefusal("offline") {
		t.Fatal(err)
	}
	kept("no network")
	p.m.links = links
	if _, err := p.m.start(false); err != pairRefusal("paired") {
		t.Fatal(err)
	}
	kept("not asked to")
	v, err := p.m.start(true)
	if err != nil || !v.Unpaired || len(v.Codes) != 1 || occupied(p.m.home) || p.mac.peerNews() != "" {
		t.Fatal(v, err)
	}
	p.r.unpair()
	if got := p.typed(v.Codes[0].Digits); got.State != "paired" {
		t.Fatal(got)
	}
}

// Each clock alone ends a code. The steady one stands still in sleep, and the
// other can be set back.
func TestEitherClockEndsACode(t *testing.T) {
	for _, name := range []string{"steady", "wall"} {
		p := newCodePair(t)
		var ahead atomic.Int64
		moved := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
		p.m.lease = time.Hour
		if name == "steady" {
			p.m.now = moved
		} else {
			p.m.wall = func() time.Time { return moved().Round(0) }
		}
		v := p.show()
		ahead.Store(int64(codeLife - 5*time.Second))
		time.Sleep(600 * time.Millisecond)
		if got := p.state(v.ID); got.State != "waiting" {
			t.Fatal(name, "ended early", got)
		}
		ahead.Store(int64(codeLife))
		soon(t, name+" expiry", func() bool { return p.state(v.ID).Reason == "expired" })
		p.deaf()
	}
}

type fakeConn struct {
	net.Conn
	from   string
	closed atomic.Bool
}

func (c *fakeConn) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.from + ":5000"))
}
func (c *fakeConn) Close() error { c.closed.Store(true); return c.Conn.Close() }

func fakeFrom(t *testing.T, from string) (*fakeConn, net.Conn) {
	here, there := net.Pipe()
	t.Cleanup(func() { here.Close(); there.Close() })
	return &fakeConn{Conn: there, from: from}, here
}

type fakeListener chan net.Conn

func (l fakeListener) Accept() (net.Conn, error) {
	if conn, ok := <-l; ok {
		return conn, nil
	}
	return nil, io.EOF
}
func (fakeListener) Close() error   { return nil }
func (fakeListener) Addr() net.Addr { return nil }

func TestOnlyTheSameNetworkMayTry(t *testing.T) {
	p := newCodePair(t)
	p.show()
	ln := make(fakeListener)
	defer close(ln)
	go p.m.accept(p.m.last, ln, netip.MustParsePrefix("192.168.1.7/24"))
	for from, near := range map[string]bool{"192.168.1.20": true, "192.168.2.20": false, "8.8.8.8": false} {
		conn, here := fakeFrom(t, from)
		ln <- conn
		_ = here.SetDeadline(time.Now().Add(3 * time.Second))
		own, _ := newIdentity(readerName)
		key, _ := newSpake(true, readerName, macName, codeNumber("1"))
		_ = sendPair(here, pairMessage{Card: string(own.public), Share: key.share})
		if m, err := receivePair(here); (err == nil && m.Share != nil) != near {
			t.Error(from, m, err)
		}
		here.Close()
	}
}

func TestSilentDevicesMakeRoom(t *testing.T) {
	p := newCodePair(t)
	p.show()
	s := p.m.last
	var all []*fakeConn
	for i := range maxPairConns + 1 {
		conn, _ := fakeFrom(t, netip.AddrFrom4([4]byte{192, 168, 1, byte(10 + i)}).String())
		if !p.m.admit(s, conn) {
			t.Fatal("shut out", i)
		}
		all = append(all, conn)
	}
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	if len(s.conns) != maxPairConns || !all[0].closed.Load() || all[1].closed.Load() {
		t.Fatal(len(s.conns))
	}
}

func TestAnotherVersionIsNamed(t *testing.T) {
	raw := func(conn net.Conn, m pairMessage) {
		m.V = pairVersion + 1
		data := encoded(m)
		conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...))
	}
	p := newCodePair(t)
	p.show()
	own, _ := newIdentity(readerName)
	key, _ := newSpake(true, readerName, macName, codeNumber("1"))
	conn := p.dial()
	raw(conn, pairMessage{Card: string(own.public), Share: key.share})
	if m, err := receivePair(conn); err != nil || m.Error != "version" {
		t.Error("the Mac", m, err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		mac, _ := newIdentity(macName)
		receivePair(conn)
		raw(conn, pairMessage{Card: string(mac.public), Share: key.share})
		receivePair(conn)
	}()
	p.r.port = portOf(ln.Addr().String())
	if got := p.typed("001123456"); got.Reason != "version" {
		t.Error("the reader", got)
	}
}

func TestAWrongClockIsToldApart(t *testing.T) {
	dated := func(from, to time.Time) string {
		pub, key, _ := ed25519.GenerateKey(rand.Reader)
		c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: readerName}, DNSNames: []string{readerName},
			NotBefore: from, NotAfter: to, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
		der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	now, day := time.Now(), 24*time.Hour
	early, late, good := dated(now.Add(day), now.Add(2*day)), dated(now.Add(-2*day), now.Add(-day)), dated(now.Add(-day), now.Add(day))
	for _, c := range []struct{ card, role, want string }{{early, readerName, "clock"}, {late, readerName, "clock"}, {good, readerName, ""}, {good, macName, "bad"}, {"x", readerName, "bad"}} {
		if _, got := readCard(c.card, c.role); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	p := newCodePair(t)
	p.show()
	key, _ := newSpake(true, readerName, macName, codeNumber("1"))
	conn := p.dial()
	_ = sendPair(conn, pairMessage{Card: late, Share: key.share})
	if m, err := receivePair(conn); err != nil || m.Error != "clock" {
		t.Fatal(m, err)
	}
}

func TestAnUnfinishedPairingIsNotUnpairedAndGoesWithTheApp(t *testing.T) {
	p := newCodePair(t)
	v := p.show()
	if p.m.unpair() != pairRefusal("busy") {
		t.Fatal("unpaired while a code is shown")
	}
	p.ready(v)
	if p.m.unpair() != pairRefusal("busy") || p.state(v.ID).State != "finishing" || !occupied(p.m.home) {
		t.Fatal("unpaired while the pairing finishes")
	}
	p.m.close()
	if present(p.m.home) || p.state(v.ID).State != "ended" || p.mac.peerNews() != "" {
		t.Fatal("the app closed and kept half a pairing")
	}
	if _, err := p.m.start(false); err == nil {
		t.Fatal("a code after the end")
	}
}

func TestCancelEndsARunningAttempt(t *testing.T) {
	p := newCodePair(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0") // accepts and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	p.r.port = portOf(ln.Addr().String())
	p.r.start("001123456")
	if p.r.view().State != "working" {
		t.Fatal(p.r.view())
	}
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	p.r.stop()
	if got := p.r.view(); time.Since(began) > 3*time.Second || got.State != "failed" || got.Reason != "stopped" {
		t.Fatal(time.Since(began), got)
	}
	p.nothing()
}
