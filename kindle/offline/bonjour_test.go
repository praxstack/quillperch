package main

import (
	"context"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

func TestScopedHint(t *testing.T) {
	prefix := netip.MustParsePrefix("10.20.30.9/24")
	for _, ip := range []string{"10.20.31.4", "10.20.30.255", "10.20.30.0", "127.0.0.1", "::1", "10.20.30.4:22", "10.20.30.4\x00junk", "8.8.8.8"} {
		if hint(prefix, ip) != "" {
			t.Fatal("accepted out of scope address")
		}
	}
	if hint(prefix, "10.20.30.4") != "10.20.30.4:9443" {
		t.Fatal("same subnet")
	}
}
func TestBonjourLocalOnly(t *testing.T) {
	if !bonjourAvailable {
		t.Skip("requires Apple DNS-SD")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	const localOnly = ^uint32(0)
	name := "desk-" + secret()[:16]
	stop, _, e := publishService(localOnly, name, "10.11.12.13")
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	got := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		browseServices(ctx, localOnly, func(n, ip string) {
			if n == name && ip != "" {
				select {
				case got <- ip:
				default:
				}
			}
		})
	}()
	select {
	case ip := <-got:
		if ip != "10.11.12.13" {
			t.Fatal("resolution")
		}
	case <-ctx.Done():
		t.Fatal("local service undiscovered")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("browse leaked")
	}
}

func TestBrowseConsentAndPause(t *testing.T) {
	if !bonjourAvailable {
		t.Skip("requires Apple DNS-SD")
	}
	_, client := pairFixture(t)
	file := filepath.Join(privateRoot(t), "candidate")
	if os.WriteFile(file, []byte("bonjour:test"), 0600) != nil {
		t.Fatal("candidate")
	}
	d := newDelivery(client, file, nil)
	d.lookup = func(string) scope { return scope{^uint32(0), netip.MustParsePrefix("10.0.0.2/24")} }
	defer d.stop()
	for _, action := range []string{"status", "manual", "status"} {
		if deliveryCall(t, d, action).Running || d.browse.cancel != nil {
			t.Fatal("unsolicited discovery")
		}
	}
	if !deliveryCall(t, d, "sync").Running {
		t.Fatal("manual request appears idle")
	}
	d.mu.Lock()
	lease := d.browse.lease
	d.mu.Unlock()
	if deliveryCall(t, d, "paused").Running || lease.Err() == nil {
		t.Fatal("manual search not cancelled")
	}
	deliveryCall(t, d, "automatic")
	d.mu.Lock()
	lease = d.browse.lease
	d.mu.Unlock()
	if lease == nil || lease.Err() != nil {
		t.Fatal("no subscription")
	}
	deliveryCall(t, d, "paused")
	if lease.Err() == nil {
		t.Fatal("still subscribed")
	}
}

func TestWrongPeerThenNewEndpoint(t *testing.T) {
	mac, client := pairFixture(t)
	other, _ := pairFixture(t)
	wrong, _ := serveFixture(t, (&receiver{peer: other}).server(), "127.0.0.1:0")
	right, _ := serveFixture(t, (&receiver{peer: mac}).server(), "127.0.0.1:0")
	d := newDelivery(client, "", nil)
	defer d.stop()
	d.state.Mode = "automatic"
	d.browse = discovery{candidates: map[string]string{"first": wrong}, attempts: map[string]time.Time{}, rejected: d.blocked}
	d.mu.Lock()
	d.launch(false, d.browse.choose())
	d.mu.Unlock()
	if !waitPass(t, d).Unavailable || !d.blocked[wrong] {
		t.Fatal("wrong peer accepted")
	}
	d.mu.Lock()
	d.browse.candidates["second"] = right
	d.transportRetry.after = time.Now().Add(time.Minute)
	chosen := d.browse.choose()
	d.launch(false, chosen)
	d.mu.Unlock()
	if chosen != right || waitPass(t, d).Unavailable {
		t.Fatal("new endpoint failed to bypass stale backoff")
	}
}

func TestSubscriptionRediscovery(t *testing.T) {
	if !bonjourAvailable {
		t.Skip("requires Apple DNS-SD")
	}
	_, client := pairFixture(t)
	file := filepath.Join(privateRoot(t), "candidate")
	if os.WriteFile(file, []byte("bonjour:test"), 0600) != nil {
		t.Fatal("candidate")
	}
	d := newDelivery(client, file, nil)
	const localOnly = ^uint32(0)
	d.lookup = func(string) scope { return scope{localOnly, netip.MustParsePrefix("10.0.0.2/24")} }
	defer d.stop()
	d.lastEndpoint = "10.0.0.3:9443"
	if !deliveryCall(t, d, "automatic").Searching {
		t.Fatal("search not visible")
	}
	d.mu.Lock()
	d.lastEndpoint = "10.0.0.3:9443"
	d.transportRetry.after = time.Now().Add(time.Minute)
	d.mu.Unlock()
	// No further status calls until paused, so no connection leaves this process.
	stop, _, e := publishService(localOnly, "desk-"+secret()[:16], "10.0.0.3")
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		found := d.browse.choose() == "10.0.0.3:9443" && d.lastEndpoint == ""
		d.mu.Unlock()
		if found {
			deliveryCall(t, d, "paused")
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.browse.choose() != "" || d.state.Running {
				t.Fatal("pause retained candidate")
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("new announcement did not clear prior backoff")
}

func TestReceiverFollowsInterface(t *testing.T) {
	if !bonjourAvailable {
		t.Skip("requires Apple DNS-SD")
	}
	mac, client := pairFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var step atomic.Int32
	lookup := func() scope {
		switch step.Load() {
		case 1:
			return scope{^uint32(0), netip.MustParsePrefix("10.11.12.3/24")}
		case 3:
			return scope{^uint32(0), netip.MustParsePrefix("10.11.12.4/24")}
		}
		return scope{}
	}
	type binding struct{ wanted, actual string }
	bound := make(chan binding, 4)
	listen := func(network, address string) (net.Listener, error) {
		ln, e := net.Listen(network, "127.0.0.1:0")
		if e == nil {
			select {
			case bound <- binding{address, ln.Addr().String()}:
			case <-ctx.Done():
				ln.Close()
				return nil, ctx.Err()
			}
		}
		return ln, e
	}
	done := make(chan error, 1)
	statuses := make(chan bool, 8)
	service := &receiver{peer: mac, onAvailability: func(ready bool) { statuses <- ready }}
	go func() { done <- service.followAddress(ctx, lookup, listen, 25*time.Millisecond) }()
	expectStatus := func(want bool) {
		t.Helper()
		select {
		case got := <-statuses:
			if want != got {
				t.Fatal("wrong receiver status")
			}
		case <-ctx.Done():
			t.Fatal("missing receiver status")
		}
	}
	check := func(n int32, address string) string {
		t.Helper()
		step.Store(n)
		select {
		case b := <-bound:
			if b.wanted != address || client.clock(ctx, b.actual) != nil {
				t.Fatal("wrong binding or clock")
			}
			return b.actual
		case <-ctx.Done():
			t.Fatal("no listener")
		}
		return ""
	}
	old := check(1, "10.11.12.3:9443")
	expectStatus(true)
	step.Store(2)
	for client.clock(ctx, old) == nil {
		time.Sleep(25 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal("old service persisted")
	}
	expectStatus(false)
	fresh := check(3, "10.11.12.4:9443")
	expectStatus(true)
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal("shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("listener leaked")
	}
	if client.clock(context.Background(), fresh) == nil {
		t.Fatal("still accepting")
	}
}

func TestSenderNetworkChange(t *testing.T) {
	_, client := pairFixture(t)
	file := filepath.Join(client.home, "candidate")
	const old = "bonjour:en1\n"
	if exclusive(file, []byte(old)) != nil {
		t.Fatal("seed")
	}
	inspect := func() error { return linkTool([]string{"network", "-home", client.home, "-role", "reader"}) }
	if inspect() != nil {
		t.Fatal("paired sender cannot inspect adapter while paused")
	}
	lease, err := networkLease(client.home, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	d := newDelivery(client, file, nil)
	defer d.stop()
	w := httptest.NewRecorder()
	d.control(w, "automatic")
	if w.Code != 409 || d.state.Mode != "paused" || d.browse.cancel != nil {
		t.Fatal("resumed during network change")
	}
	lease.Close()
	if deliveryCall(t, d, "manual").Mode != "manual" {
		t.Fatal("cannot resume after edit")
	}
}

func TestNetworkLeaseAndIdentity(t *testing.T) {
	_, client := pairFixture(t)
	file := filepath.Join(client.home, "candidate")
	if exclusive(file, []byte("bonjour:en1\n")) != nil {
		t.Fatal("seed")
	}
	lookup := func(name string) scope {
		if name == "en2" {
			return scope{index: 2}
		}
		return scope{}
	}
	change := func(prev, next string) error { _, err := senderNetwork(client.home, prev, next, lookup); return err }
	db, err := store.Create(filepath.Join(privateRoot(t), "desk"), newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	d := newDelivery(client, file, db)
	d.lookup = func(string) scope { return scope{} }
	defer d.stop()
	for _, mode := range []string{"manual", "automatic"} {
		deliveryCall(t, d, mode)
		deliveryCall(t, d, "enable-backups")
		if change("en1", "en2") == nil {
			t.Fatal("edited active sender")
		}
	}
	deliveryCall(t, d, "paused")
	if change("en1", "en3") == nil || change("en0", "en2") == nil || change("en1", "en2") != nil {
		t.Fatal("incorrect adapter check")
	}
	if got, err := savedNetwork(file); err != nil || got != "en2" || !client.active() {
		t.Fatal("pairing or network lost")
	}
	if s := deliveryCall(t, d, "status"); s.Mode != "paused" || s.Running || !s.Backup {
		t.Fatal("changed permissions or resumed")
	}
	var observed string
	d.lookup = func(name string) scope { observed = name; return scope{} }
	deliveryCall(t, d, "automatic")
	if observed != "en2" {
		t.Fatal("new adapter not used")
	}
	deliveryCall(t, d, "paused")
	if exclusive(filepath.Join(client.home, "revoked"), []byte("revoked")) != nil || change("en2", "en2") == nil {
		t.Fatal("revoked sender")
	}
}

func TestNetworkRejectsNonBonjour(t *testing.T) {
	_, client := pairFixture(t)
	file := filepath.Join(client.home, "candidate")
	for _, bad := range []string{"127.0.0.1:9443", "bonjour:en1\nextra", "bonjour:en1\n\n", "bonjour:../file\n"} {
		if os.WriteFile(file, []byte(bad), 0600) != nil {
			t.Fatal("seed")
		}
		if _, err := senderNetwork(client.home, "en1", "en2", func(string) scope { return scope{index: 2} }); err == nil {
			t.Fatal("replaced invalid configuration")
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != bad {
			t.Fatal("changed original")
		}
	}
	target := file + ".original"
	if os.Rename(file, target) != nil || os.WriteFile(target, []byte("bonjour:en1\n"), 0600) != nil || os.Symlink(target, file) != nil {
		t.Fatal("symlink fixture")
	}
	if _, err := senderNetwork(client.home, "en1", "en2", func(string) scope { return scope{index: 2} }); err == nil {
		t.Fatal("accepted symlink")
	}
}
