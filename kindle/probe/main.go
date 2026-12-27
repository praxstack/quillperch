// Command probe measures loopback browser support without touching the desk.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"
)

const host = "127.0.0.1:8788"
const origin = "http://" + host

//go:embed probe.html
var page []byte

func serve(runID string, done chan<- struct{}, started chan<- struct{}, report func(string)) http.Handler {
	// A stale tab can share this origin with a later run. Bind its signals
	// to the document it received, without writing the ID to the report.
	document := bytes.Replace(page, []byte("__RUN_ID__"), []byte(runID), 1)
	var requested, ready, refused sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		if r.Host != host {
			w.WriteHeader(403)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/":
			requested.Do(func() {
				report("Received a request for the test page.")
			})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(document)
		case r.Method == "POST" && r.URL.Path == "/ready":
			if r.Header.Get("X-Probe-Run") != runID || r.Header.Get("Origin") != origin || r.Header.Get("X-Probe") != "ready" {
				refused.Do(func() { report("Page check rejected. Check browser origin support.") })
				w.WriteHeader(403)
				return
			}
			ready.Do(func() { close(started); report("Test page JavaScript confirmed startup.") })
			w.WriteHeader(204)
		case r.Method == "POST" && r.URL.Path == "/exit":
			if r.Header.Get("X-Probe-Run") != runID || r.Header.Get("Origin") != origin || r.Header.Get("X-Probe") != "exit" {
				w.WriteHeader(403)
				return
			}
			w.WriteHeader(204)
			select {
			case done <- struct{}{}:
			default:
			}
		default:
			w.WriteHeader(404)
		}
	})
}

func run(launch bool) error {
	report := func(message string) {
		if launch {
			fmt.Println(message)
		}
	}
	ln, err := net.Listen("tcp4", host)
	if err != nil {
		report("Local test listener could not start.")
		return err
	}
	report("Local test listener started.")
	defer ln.Close()
	done := make(chan struct{}, 1)
	started := make(chan struct{})
	// A browser can preconnect without sending a request. Bound its header
	// wait below the shutdown grace period so it cannot turn Exit into failure.
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           serve(hex.EncodeToString(id[:]), done, started, report),
		ReadHeaderTimeout: time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192,
	}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(ln) }()
	defer srv.Close()
	if launch {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "lipc-set-prop", "com.lab126.appmgrd", "start", "app://com.lab126.browser?url="+origin+"/").Run(); err != nil {
			report("Browser launch command failed.")
			return err
		}
		report("Browser launch command returned successfully.")
	} else {
		fmt.Println(origin)
	}
	startup := time.Minute
	if !launch {
		startup = 10 * time.Minute
	}
	message, err := waitForExit(done, started, stopped, startup, 10*time.Minute)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = srv.Shutdown(ctx)
	// An exit request may have been in flight when the deadline fired.
	select {
	case <-done:
		message = "Browser requested exit."
	default:
	}
	report(message)
	return err
}

// A successful app-manager call can still leave a protocol dialog on screen.
// Give manual address entry a short window, then release the launcher lock.
func timeoutReport(done <-chan struct{}, message string) (string, error) {
	select {
	case <-done:
		return "Browser requested exit.", nil
	default:
		return message, nil
	}
}

func waitForExit(done, started <-chan struct{}, stopped <-chan error, startup, maximum time.Duration) (string, error) {
	initial := time.NewTimer(startup)
	defer initial.Stop()
	total := time.NewTimer(maximum)
	defer total.Stop()
	select {
	case <-started:
	case <-initial.C:
		select {
		case <-started:
		default:
			return timeoutReport(done, "Test page did not confirm startup in time. Relaunch the check.")
		}
	case <-done:
		return "Browser requested exit.", nil
	case err := <-stopped:
		return "", err
	}
	select {
	case <-done:
		return "Browser requested exit.", nil
	case <-total.C:
		return timeoutReport(done, "Ten-minute limit reached without a confirmed exit.")
	case err := <-stopped:
		return "", err
	}
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--check-storage" {
		if err := checkStorage(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "Storage check failed. Keep the existing desk unchanged.")
			os.Exit(1)
		}
		fmt.Println("Synthetic save and reopen passed. Power-loss durability unverified.")
		return
	}
	if len(os.Args) > 2 || (len(os.Args) == 2 && os.Args[1] != "--open-reader") {
		fmt.Fprintln(os.Stderr, "usage: probe [--open-reader | --check-storage DIRECTORY]")
		os.Exit(2)
	}
	if err := run(len(os.Args) == 2); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
