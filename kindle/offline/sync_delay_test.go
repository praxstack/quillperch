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
