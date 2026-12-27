package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The real helper on loopback. Nothing here touches the network.
func TestPairShowsACodeAndWaits(t *testing.T) {
	f := open(t, nil, "-sync-listen", "127.0.0.1:9444")
	listening := func() bool {
		conn, err := net.Dial("tcp4", "127.0.0.1:9445")
		if err == nil {
			conn.Close()
		}
		return err == nil
	}
	if listening() {
		t.Skip("another pairing uses this port")
	}
	f.fails(exitUsage, "pair")
	r, w := io.Pipe()
	var bad bytes.Buffer
	ended := make(chan int, 1)
	go func() {
		x := &tool{now: time.Now, in: strings.NewReader(""), out: w}
		ended <- x.main([]string{"--socket", f.socket, "pair", "--code"}, &bad)
		w.Close()
	}()
	lines := bufio.NewReader(r)
	lines.ReadString('\n')
	line, _ := lines.ReadString('\n')
	if !regexp.MustCompile(`^  001 \d{3} \d{3}\n$`).MatchString(line) || !listening() {
		t.Fatalf("%q", line)
	}
	go io.Copy(io.Discard, lines)
	if got := f.fails(exitRefused, "pair", "--code")["error"].(map[string]any)["message"].(string); !strings.Contains(got, "already on the screen") {
		t.Fatal(got)
	}
	// The app closes: the command ends and so does the listener.
	f.quit()
	select {
	case code := <-ended:
		if code == exitOK || bad.Len() == 0 {
			t.Fatal(code, bad.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting")
	}
	if listening() {
		t.Fatal("still listening")
	}
	if entries, _ := filepath.Glob(filepath.Join(f.dir, "Sync")); entries != nil {
		t.Fatal("a key was stored before anyone paired")
	}
}

func TestPairAsksBeforeItReplaces(t *testing.T) {
	f := open(t, nil, "-sync-listen", "127.0.0.1:9444")
	old := filepath.Join(f.dir, "Sync", "peer.pem")
	os.Mkdir(filepath.Dir(old), 0700)
	os.WriteFile(old, []byte("synthetic"), 0600)
	got := f.fails(exitRefused, "pair", "--code")["error"].(map[string]any)
	if !strings.Contains(got["message"].(string), "already paired") {
		t.Fatal(got)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("the old pairing was touched")
	}
	x := &tool{client: newClient(f.socket)}
	if r, err := x.askPair("unpair", "", false); err != nil || r.State != "unpaired" {
		t.Fatal(r, err)
	}
	if _, err := os.Stat(filepath.Dir(old)); err == nil {
		t.Fatal("not unpaired")
	}
	var v map[string]any
	if json.Unmarshal(encode(map[string]string{"a": grouped("00515123456")}), &v) != nil || v["a"] != "005 151 234 56" {
		t.Fatal(v)
	}
}

// --replace gives up a pairing only for a code that can be shown, and says so.
func TestPairReplaceTellsTheTruth(t *testing.T) {
	f := open(t, nil, "-sync-listen", "127.0.0.1:9444")
	old := filepath.Join(f.dir, "Sync", "peer.pem")
	os.Mkdir(filepath.Dir(old), 0700)
	os.WriteFile(old, []byte("synthetic"), 0600)
	taken, err := net.Listen("tcp4", "127.0.0.1:9445")
	if err != nil {
		t.Skip("another pairing uses this port")
	}
	got := f.fails(exitRefused, "pair", "--code", "--replace")["error"].(map[string]any)["message"].(string)
	taken.Close()
	if _, err := os.Stat(old); err != nil || !strings.Contains(got, "port") {
		t.Fatal("unpaired without a code", got)
	}
	// interrupted shows a code, stops it with Control-C and returns all words.
	interrupted := func(args ...string) string {
		r, w := io.Pipe()
		var bad, seen bytes.Buffer
		ended := make(chan int, 1)
		go func() {
			x := &tool{now: time.Now, in: strings.NewReader(""), out: w}
			ended <- x.main(append([]string{"--socket", f.socket, "pair", "--code"}, args...), &bad)
			w.Close()
		}()
		lines := bufio.NewReader(io.TeeReader(r, &seen))
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				t.Fatal(seen.String(), bad.String())
			}
			if strings.Contains(line, "Control-C") {
				break
			}
		}
		go io.Copy(io.Discard, lines)
		syscall.Kill(os.Getpid(), syscall.SIGINT)
		select {
		case code := <-ended:
			if code != exitRefused {
				t.Fatal(code)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("still waiting")
		}
		if v, err := (&tool{client: newClient(f.socket)}).askPair("start", "", false); err != nil {
			t.Fatal("the code stayed", err)
		} else if _, err = (&tool{client: newClient(f.socket)}).askPair("stop", v.ID, false); err != nil {
			t.Fatal(err)
		}
		return seen.String() + "|" + bad.String()
	}
	said := strings.Split(interrupted("--replace"), "|")
	if !strings.Contains(said[0], "now unpaired") || !strings.Contains(said[1], "now unpaired") || strings.Contains(said[1], "Nothing was changed") {
		t.Fatal(said)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("still paired")
	}
	if said := interrupted(); !strings.Contains(said, "Nothing was changed") || strings.Contains(said, "unpaired") {
		t.Fatal(said)
	}
}

// The computer slept, so the app ended the code by itself.
func TestPairStoppedMeanwhileTellsTheTruth(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		dir, err := os.MkdirTemp("", "px")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		os.Chmod(dir, 0700)
		socket := filepath.Join(dir, "control.sock")
		ln, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		os.Chmod(socket, 0600)
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var q struct{ Action string }
			json.NewDecoder(r.Body).Decode(&q)
			reply := map[string]any{"id": "a", "state": "ended", "reason": "stopped", "message": "Pairing was stopped. Nothing was changed."}
			if q.Action == "start" {
				reply = map[string]any{"id": "a", "state": "waiting", "message": "Type this code.", "unpaired": replaced}
			}
			json.NewEncoder(w).Encode(reply)
		}))
		var out, bad bytes.Buffer
		x := &tool{now: time.Now, in: strings.NewReader(""), out: &out}
		code := x.main([]string{"--socket", socket, "pair", "--code", "--replace"}, &bad)
		if said := bad.String(); code != exitRefused || !strings.Contains(said, "Pairing was stopped.") ||
			strings.Contains(said, "Nothing was changed") == replaced || strings.Contains(said, "now unpaired") != replaced {
			t.Fatal(replaced, code, said)
		}
	}
}
