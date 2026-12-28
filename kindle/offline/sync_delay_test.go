package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// slowConn delivers the first part of a message, then calls stall before the
// rest, like a large desk on a weak network.
type slowConn struct {
	net.Conn
	stall func()
	posts bool // only what this side sends in a POST, otherwise what it reads
	begun bool
}

func (c *slowConn) Write(data []byte) (int, error) {
	if c.posts && c.stall != nil {
		if c.begun {
			stall := c.stall
			c.stall = nil
			stall()
		} else {
			c.begun = bytes.HasPrefix(data, []byte("POST /v2/sync"))
		}
	}
	return c.Conn.Write(data)
}

func (c *slowConn) Read(data []byte) (int, error) {
	n, err := c.Conn.Read(data)
	if !c.posts && c.stall != nil && bytes.Contains(data[:n], []byte(`"now":`)) {
		stall := c.stall
		c.stall = nil
		stall()
	}
	return n, err
}

// How long a large desk takes to cross a weak network is not a clock
// difference. Read as one, it made an older edit look newer than one made
// meanwhile on the other device, which was then lost.
func TestASlowTransferIsNotAClockDifference(t *testing.T) {
	for _, sends := range []bool{true, false} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		for day := 1; day <= 28; day++ {
			p.put(p.mac, fields{"kind": encoded("SaveNote"), "name": encoded(fmt.Sprintf("2024-01-%02d", day)), "value": encoded(strings.Repeat("Long note. ", 120))})
		}
		p.meet()
		older, newer := p.reader, p.mac
		if !sends {
			older, newer = p.mac, p.reader
		}
		p.twin.link.CloseIdleConnections()
		dial, stalled := p.twin.link.DialTLSContext, false
		p.twin.link.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dial(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return &slowConn{Conn: conn, posts: sends, stall: func() {
				stalled = true
				time.Sleep(1200 * time.Millisecond)
				p.put(newer, set("quoteStep", 2))
				time.Sleep(1200 * time.Millisecond)
			}}, nil
		}
		p.put(older, set("quoteStep", 1))
		if err := p.twin.round(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !stalled {
			t.Fatal("nothing was slowed down")
		}
		expect(t, p.meet().State, map[string]string{"quoteStep": "2"})
		p.stopHub()
	}
}

// lateConn holds back a whole message, or the connection itself, like a radio
// that is still waking up.
type lateConn struct {
	net.Conn
	stall func()
	posts bool
}

func (c *lateConn) hold(data []byte, start string) {
	if c.stall != nil && bytes.HasPrefix(data, []byte(start)) {
		stall := c.stall
		c.stall = nil
		stall()
	}
}

func (c *lateConn) Write(data []byte) (int, error) {
	if c.posts {
		c.hold(data, "POST /v2/sync")
	}
	return c.Conn.Write(data)
}

func (c *lateConn) Read(data []byte) (int, error) {
	n, err := c.Conn.Read(data)
	if !c.posts {
		c.hold(data[:n], "HTTP/1.1 200")
	}
	return n, err
}

// A message that sets out late is not a clock difference either. That holds
// when the clocks really differ, and when the Kindle first has to connect.
func TestALateStartIsNotAClockDifference(t *testing.T) {
	for _, off := range []int64{0, 20000, -20000} {
		for _, late := range []string{"request", "answer", "connection"} {
			t.Run(fmt.Sprint(late, off), func(t *testing.T) {
				t.Parallel()
				p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
				defer func() { p.stopHub() }()
				p.twin.now = func() int64 { return time.Now().UnixMilli() + off }
				p.meet()
				older, newer := p.reader, p.mac
				if late == "answer" {
					older, newer = p.mac, p.reader
				}
				change := func(a *app, step int) {
					p.put(a, set("quoteStep", step))
					if a == p.reader {
						stamp(p.twin.s, "quoteStep", p.twin.now())
					}
				}
				stalled := false
				stall := func() {
					stalled = true
					time.Sleep(1200 * time.Millisecond)
					change(newer, 2)
					time.Sleep(1200 * time.Millisecond)
				}
				p.twin.link.CloseIdleConnections()
				dial := p.twin.link.DialTLSContext
				p.twin.link.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					if late == "connection" && !stalled {
						stall()
					}
					conn, err := dial(ctx, network, address)
					if err != nil {
						return nil, err
					}
					c := &lateConn{Conn: conn, posts: late == "request"}
					if late != "connection" && !stalled {
						c.stall = stall
					}
					return c, nil
				}
				change(older, 1)
				if err := p.twin.round(context.Background()); err != nil {
					t.Fatal(err)
				}
				if !stalled {
					t.Fatal("nothing was late")
				}
				expect(t, p.meet().State, map[string]string{"quoteStep": "2"})
			})
		}
	}
}

// A clock can be set while a request waits for news, minutes after the clocks
// were compared.
func TestAClockSetDuringAWaitIsNoticed(t *testing.T) {
	for _, off := range []int64{20000, -20000} {
		t.Run(fmt.Sprint(off), func(t *testing.T) {
			t.Parallel()
			p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
			defer func() { p.stopHub() }()
			var clock atomic.Int64
			p.twin.now = func() int64 { return time.Now().UnixMilli() + clock.Load() }
			p.meet()
			p.twin.status.set("connected")
			done := make(chan error, 1)
			go func() { done <- p.twin.round(context.Background()) }()
			p.waiting()
			clock.Store(off)
			made := time.Now().UnixMilli()
			p.put(p.mac, set("theme", "press"))
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			_, times, err := p.twin.s.observe()
			if err != nil {
				t.Fatal(err)
			}
			if d := times.at("theme") - off - made; d < -500 || d > 500 {
				t.Fatal("the Mac's edit is timed wrong here by", d)
			}
		})
	}
}

// slowHeads delays the Mac's answers about its time, before and after it reads
// its clock. A negative delay refuses one instead.
func (p *syncPair) slowHeads(before, after []int) {
	inner := http.Handler(p.hub)
	p.stopHub()
	server := p.hub.server()
	n := 0
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "HEAD" || n >= len(before) {
			inner.ServeHTTP(w, r)
			return
		}
		first, last := before[n], after[n]
		n++
		if first < 0 {
			w.WriteHeader(503)
			return
		}
		time.Sleep(time.Duration(first) * time.Millisecond)
		inner.ServeHTTP(w, r)
		time.Sleep(time.Duration(last) * time.Millisecond)
	})
	p.address, p.stopHub = serveFixture(p.t, server, p.address)
}

// The clocks really differ and every answer is slow. All of them together
// still tell which edit is newer.
func TestSlowAnswersStillShowAClockDifference(t *testing.T) {
	for _, c := range []struct {
		name          string
		off           int64
		gap           int64 // the reader's edit is this much newer
		before, after []int
	}{
		{"just over a second", -1400, 1200, []int{0}, []int{500}},
		{"just over a second ahead", 1400, 1200, []int{500}, []int{0}},
		{"a wide range before a quick answer", -1400, 500, []int{0, 600, 5}, []int{1500, 700, 5}},
		{"a wide range before a quick answer ahead", 1400, 500, []int{1500, 700, 5}, []int{0, 600, 5}},
		{"three slow answers", -20000, 1500, []int{0, 2300, 2400}, []int{2200, 0, 0}},
		{"three slow answers ahead", 20000, 1500, []int{0, 2300, 2400}, []int{2200, 0, 0}},
	} {
		for _, newer := range []string{"reader", "mac"} {
			t.Run(c.name+" "+newer, func(t *testing.T) {
				t.Parallel()
				p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
				defer func() { p.stopHub() }()
				p.twin.now = func() int64 { return time.Now().UnixMilli() + c.off }
				p.meet()
				p.slowHeads(c.before, c.after)
				p.put(p.mac, set("quoteStep", 1))
				p.put(p.reader, set("quoteStep", 2))
				at, want := time.Now().UnixMilli()-5000, "2"
				gap := c.gap
				if newer == "mac" {
					gap, want = -gap, "1"
				}
				stamp(p.hub.s, "quoteStep", at)
				stamp(p.twin.s, "quoteStep", at+gap+c.off)
				expect(t, p.meet().State, map[string]string{"quoteStep": want})
			})
		}
	}
}

// The Mac's desk has arrived. Failing to ask about the clock once more is no
// reason to drop it.
func TestAnAnswerIsKeptWhenTheClockCheckFails(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer func() { p.stopHub() }()
	p.meet()
	p.slowHeads([]int{0, -1}, []int{0, 0})
	p.put(p.mac, set("quoteStep", 2))
	p.twin.link.CloseIdleConnections()
	dial, stalled := p.twin.link.DialTLSContext, false
	p.twin.link.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &slowAnswer{Conn: conn, stalled: &stalled}, nil
	}
	if err := p.twin.round(context.Background()); err != nil || !stalled {
		t.Fatal(stalled, err)
	}
	r, err := p.reader.current()
	if err != nil {
		t.Fatal(err)
	}
	expect(t, r.State, map[string]string{"quoteStep": "2"})
}

// slowAnswer holds back the answer that carries the desk, not the one before it.
type slowAnswer struct {
	net.Conn
	stalled *bool
}

func (c *slowAnswer) Read(data []byte) (int, error) {
	n, err := c.Conn.Read(data)
	if !*c.stalled && bytes.HasPrefix(data[:n], []byte("HTTP/1.1 200")) {
		*c.stalled = true
		time.Sleep(1200 * time.Millisecond)
	}
	return n, err
}

// A late message does not make a difference that is still allowed too large.
func TestALateMessageNearTheLimit(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer func() { p.stopHub() }()
	p.twin.now = func() int64 { return time.Now().UnixMilli() - 44000 }
	p.meet()
	p.twin.link.CloseIdleConnections()
	dial, stalled := p.twin.link.DialTLSContext, false
	p.twin.link.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &lateConn{Conn: conn, posts: true, stall: func() { stalled = true; time.Sleep(1500 * time.Millisecond) }}, nil
	}
	p.put(p.reader, set("quoteStep", 2))
	if err := p.twin.round(context.Background()); err != nil || !stalled {
		t.Fatal(stalled, err)
	}
	expect(t, p.meet().State, map[string]string{"quoteStep": "2"})
}

// Neither device can compare clocks with a build from before clockHeader, so
// each goes by the one message, as that build does.
func TestClocksWithAnOlderBuild(t *testing.T) {
	for _, off := range []int64{20000, -20000} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.twin.now = func() int64 { return time.Now().UnixMilli() + off }
		p.meet()
		inner := http.Handler(p.hub)
		p.stopHub()
		server := p.hub.server()
		server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(clockHeader) != "" {
				t.Error("told an older Mac about its clock")
			}
			inner.ServeHTTP(withoutClock{w}, r)
		})
		p.address, p.stopHub = serveFixture(t, server, p.address)
		now := time.Now().UnixMilli()
		p.put(p.mac, set("quoteStep", 2))
		p.put(p.reader, set("quoteStep", 1))
		stamp(p.hub.s, "quoteStep", now-3000)
		stamp(p.twin.s, "quoteStep", now-5000+off)
		expect(t, p.meet().State, map[string]string{"quoteStep": "2"})
		p.stopHub()
	}
}

type withoutClock struct{ http.ResponseWriter }

func (w withoutClock) WriteHeader(code int) {
	w.Header().Del(clockHeader)
	w.ResponseWriter.WriteHeader(code)
}

func (w withoutClock) Unwrap() http.ResponseWriter { return w.ResponseWriter }
