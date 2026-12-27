package main

import (
	"net"
	"testing"
	"time"
)

// Opening the app again at once after a forced stop used to say that another
// copy was running, and quit.
func TestThePortOfACopyThatJustStoppedIsWaitedFor(t *testing.T) {
	held, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := held.Addr().String()
	if ln, err := listenSoon(addr, 0); err == nil {
		ln.Close()
		t.Fatal("the port is taken")
	}
	time.AfterFunc(600*time.Millisecond, func() { held.Close() })
	ln, err := listenSoon(addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
