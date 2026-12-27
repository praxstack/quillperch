package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestNativeFeedPipe(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	in, parent := io.Pipe()
	requests, out := io.Pipe()
	defer requests.Close()
	defer out.Close()
	defer in.Close()
	defer parent.Close()
	feed := nativeFeeds(ctx, stop, in, out)
	read := bufio.NewReader(requests)
	request := func(c context.Context, path string) (string, chan bool) {
		t.Helper()
		result := make(chan bool, 1)
		go func() { _, err := feed(c, path); result <- err == nil }()
		line, err := read.ReadString('\n')
		parts := strings.Fields(line)
		if err != nil || len(parts) != 2 || "/v2/"+parts[0] != path {
			t.Fatal("unexpected source", err)
		}
		return parts[1], result
	}
	timer := fmt.Sprintf(`{"kind":"focus","remaining":60,"status":"running","asof":%d}`, time.Now().Unix())
	canceled, cancel := context.WithCancel(ctx)
	old, r1 := request(canceled, "/v2/timer")
	cancel()
	if <-r1 {
		t.Fatal("canceled read")
	}
	id, r2 := request(ctx, "/v2/timer")
	if id == old {
		t.Fatal("reused ID")
	}
	busy, r3 := request(ctx, "/v2/busy")
	fmt.Fprintln(parent, old, timer)
	fmt.Fprintln(parent, busy, timer)
	if <-r3 {
		t.Fatal("timer in calendar response")
	}
	fmt.Fprintln(parent, id, "{}")
	if <-r2 {
		t.Fatal("stale response")
	}
	id, r4 := request(ctx, "/v2/timer")
	fmt.Fprintln(parent, id, timer)
	if !<-r4 {
		t.Fatal("fresh response lost")
	}
	_, r5 := request(ctx, "/v2/busy")
	parent.Close()
	if <-r5 || ctx.Err() != context.Canceled {
		t.Fatal("reader survived parent exit")
	}
}

func TestNativeScopedReceiver(t *testing.T) {
	mac, client := pairFixture(t)
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	in, parent := io.Pipe()
	requests, out := io.Pipe()
	defer requests.Close()
	defer out.Close()
	defer in.Close()
	defer parent.Close()
	s := &receiver{peer: mac, busy: true, feed: nativeFeeds(ctx, stop, in, out)}
	endpoint, closeServer := serveFixture(t, s.server(), "127.0.0.1:0")
	defer closeServer()
	if _, err := client.request(ctx, endpoint, "/v2/timer", nil); err == nil {
		t.Fatal("unapproved timer")
	}
	if _, err := client.upload(ctx, endpoint, freshRevision(t)); err == nil {
		t.Fatal("unapproved backup")
	}
	go func() {
		var scope, id string
		if _, err := fmt.Fscanln(requests, &scope, &id); err != nil || scope != "busy" || len(id) != 48 {
			return
		}
		stamp := time.Now().Unix()
		fmt.Fprintf(parent, "%s "+`{"status":"ok","source":"Mac Calendar","asof":%d,"checked":%d,"intervals":[[%d,%d]]}`+"\n", id, stamp, stamp, stamp+60, stamp+120)
	}()
	raw, err := client.request(ctx, endpoint, "/v2/busy", nil)
	if err != nil || !validFeed("/v2/busy", raw, time.Now().Unix()) {
		t.Fatal("no scoped calendar response", err)
	}
}
