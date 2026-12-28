package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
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
