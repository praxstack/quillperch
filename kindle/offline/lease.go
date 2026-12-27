package main

import (
	"io"
	"net/http"
	"sync"
	"time"
)

const lifetime = 24 * time.Second
const (
	screenAsleep byte = 101 + iota // 0..100 are battery readings
	screenAwake
)

// Independent of the storage lock. Only a visible frame may renew it.
type displayLease struct {
	mu         sync.Mutex
	key        string
	until      time.Time
	lastPulse  time.Time
	lastIntent byte
	lastUp     int64
	pipe       io.Writer
	sleeping   bool
	wakes      int
	level      *byte
	wake       chan struct{}
	onWake     func()
}

func (l *displayLease) rotate() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.key = secret()
	return l.key
}

func (l *displayLease) accepts(key string, pulse bool, now time.Time) bool {
	if pulse {
		return l.renew(key, 1, now)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return key != "" && key == l.key // Exit remains possible even after expiry.
}

func (l *displayLease) renew(key string, intent byte, now time.Time) bool {
	return l.renewAt(key, intent, now, readerUptime())
}

func (l *displayLease) renewAt(key string, intent byte, now time.Time, up int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if key == "" || key != l.key || l.pipe == nil {
		return false
	}
	// Keep Go's active-time deadline. A sleep between power polls can
	// also be detected here before the watchdog reports the wake.
	if !l.until.IsZero() && !resumed(l.lastUp, up, time.Since(l.lastPulse)) {
		if !l.sleeping && !now.Before(l.until) {
			return false
		}
		if intent == l.lastIntent && now.Before(l.until.Add(time.Second-lifetime)) {
			return true
		}
	}
	if _, err := l.pipe.Write([]byte{intent}); err != nil {
		return false
	}
	l.lastIntent = intent
	l.lastUp, l.lastPulse = up, time.Now()
	l.until = now.Add(lifetime)
	return true
}

// The watchdog reports transitions on its private stdout pipe. Do not touch
// the desk lock here: Exit may already hold it while waiting for cleanup.
func (l *displayLease) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, v := range p {
		switch v {
		case screenAsleep:
			l.sleeping = true
		case screenAwake:
			l.sleeping = false
			l.until = time.Time{}
			l.wakes++
			if l.onWake != nil {
				l.onWake()
			}
			select {
			case l.wake <- struct{}{}:
			default:
			}
		default:
			l.level = &v
		}
	}
	return len(p), nil
}

func (l *displayLease) ready() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pipe == nil || l.level != nil
}

func (l *displayLease) heartbeat(w http.ResponseWriter, key, body string) {
	intent := byte(1)
	if body == "idle" {
		intent = 2
	} else if body != "" && body != "awake" {
		w.WriteHeader(403)
		return
	}
	if !l.renew(key, intent, time.Now()) {
		w.WriteHeader(403)
		return
	}
	if body == "" {
		w.WriteHeader(204)
		return
	}
	l.mu.Lock()
	level, wakes := l.level, l.wakes
	l.mu.Unlock()
	w.Header().Set("X-Pixel-Power", string(encoded(map[string]any{"battery": level, "wake": wakes, "uptime": readerUptime(), "epoch": time.Now().UnixMilli()})))
	w.WriteHeader(204)
}
