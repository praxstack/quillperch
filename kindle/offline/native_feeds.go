package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// The native app owns source permission. Only one query per scope can be
// outstanding. A late reply cannot be reused by the next request or peer.
func nativeFeeds(parent context.Context, stop context.CancelFunc, input io.Reader, output io.Writer) func(context.Context, string) ([]byte, error) {
	var mu sync.Mutex
	pending := make(map[string]chan []byte)
	active := make(map[string]bool)
	go func() {
		defer stop()
		scan := bufio.NewScanner(input)
		scan.Buffer(make([]byte, 4096), (256<<10)+128)
		for scan.Scan() {
			id, data, ok := bytes.Cut(scan.Bytes(), []byte(" "))
			if !ok {
				return
			}
			mu.Lock()
			if reply := pending[string(id)]; reply != nil {
				delete(pending, string(id))
				reply <- bytes.Clone(data)
			}
			mu.Unlock()
		}
	}()
	return func(ctx context.Context, path string) ([]byte, error) {
		if (path != "/v2/busy" && path != "/v2/timer") || parent.Err() != nil || ctx.Err() != nil {
			return nil, errPeer
		}
		mu.Lock()
		if active[path] {
			mu.Unlock()
			return nil, errPeer
		}
		id := secret()
		reply := make(chan []byte, 1)
		active[path] = true
		pending[id] = reply
		mu.Unlock()
		defer func() { mu.Lock(); delete(pending, id); delete(active, path); mu.Unlock() }()
		if _, err := fmt.Fprintln(output, strings.TrimPrefix(path, "/v2/"), id); err != nil {
			return nil, errPeer
		}
		select {
		case <-parent.Done():
		case <-ctx.Done():
		case raw := <-reply:
			if parent.Err() == nil && ctx.Err() == nil && validFeed(path, raw, time.Now().Unix()) {
				return raw, nil
			}
		}
		return nil, errPeer
	}
}
