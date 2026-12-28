package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenTimeoutIncludesHomeAndRestart(t *testing.T) {
	// The existing helper can die just before its readiness deadline.
	for _, script := range []string{openReader, homeReader} {
		if limit := kindleTimeout(script); limit < (6+30+15+30+9)*time.Second {
			t.Fatalf("too little time for the Kindle to finish opening: %v", limit)
		}
	}
}

// Keep the connection, socket and pictures inside a private temporary home.
func fakeKindle(t *testing.T) *fixture {
	t.Helper()
	dir, err := os.MkdirTemp("", "px")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	const ssh = `#!/bin/sh
case "$*" in *StrictHostKeyChecking=yes*BatchMode=yes*"-- root@reader "*) ;; *) exit 255;; esac
case "$FAIL" in
changed) echo "WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!" >&2; exit 255;;
down) exit 255;;
esac
for command do :; done
case "$command" in
*'/dev/fb0'*)
  [ "$FAIL" != private ] || exit 11
  printf '600,800 %s 8\n' "${STRIDE:-608}"
  [ "$FAIL" = short ] && exit 0
  dd if=/dev/zero bs=600 count=1 2>/dev/null
  printf 'padding!'
  dd if=/dev/zero bs=608 count=799 2>/dev/null;;
*OfflineDesk.sh*)
  [ "$FAIL" != asleep ] || exit 10
  [ "$FAIL" != book ] || exit 11
  echo open >>"$HOME/log";;
*'kill -TERM'*)
  [ "$FAIL" != stuck ] || exit 12
  echo close >>"$HOME/log";;
*'wakeUp 1'*) echo wake >>"$HOME/log";;
*'powerButton 1'*) [ "$FAIL" != stuck ] || exit 16; echo sleep >>"$HOME/log";;
*'battLevel'*) printf 'active\ncom.lab126.KPPMainApp\n1\n72\n1\n{"build":"0.24.0"}\n';;
true) ;;
*) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(ssh), 0700); err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, dir: dir, socket: filepath.Join(dir, "control.sock")}
}

type macStatusReply string

func (reply macStatusReply) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "GET" || r.URL.Path != "/status" {
		return nil, fmt.Errorf("unexpected request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(reply)))}, nil
}

func TestKindleStatus(t *testing.T) {
	f := fakeKindle(t)
	x := &tool{client: newClient(f.socket)}
	if err := x.saveConnection(kindle{Host: "root@reader"}); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(f.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("ssh", `#!/bin/sh
for script do :; done
cd "$HOME" || exit 1
printf '%s\n' "$script" | sed 's|/proc/|proc/|g;s|/mnt/us|us|g;s|/var/local/pixel-companion|pair|g' | /bin/sh
`)
	write("lipc-get-prop", `#!/bin/sh
case "$2" in state) echo active;; activeApp) echo Home;; battLevel) echo 72;; esac
`)
	write("wget", "#!/bin/sh\necho \"$HEALTH\"\n")
	write("pair/peer.pem", "private")
	write("proc/31/status", "Name: reader\n")
	if err := os.Symlink("us/pixel-offline/reader", filepath.Join(f.dir, "proc/31/exe")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HEALTH", `{"build":"0.28.2","ready":true,"extra":"private"}`)
	check := func(pairing, mac, saved string, words ...string) {
		t.Helper()
		a, err := x.run([]string{"kindle", "status"})
		if err != nil {
			t.Fatal(err)
		}
		if a.data["paired"] != (pairing != "none") || a.data["pairing"] != pairing || a.data["macSync"] != mac ||
			a.data["savedError"] != saved || strings.Contains(a.text, ", paired.") || strings.Contains(a.text+string(encode(a.data)), "private") {
			t.Errorf("unexpected status %s %s", a.text, encode(a.data))
		}
		own := saved == "storage" || saved == "display" || saved == "lost"
		if strings.Contains(a.text, "previously reported") != (own || saved != "" && mac != "connected" && a.data["kindleSync"] == "unknown") {
			t.Errorf("unexpected saved error visibility for %s: %q", mac, a.text)
		}
		for _, word := range words {
			if !strings.Contains(a.text, word) {
				t.Errorf("missing %q in %q", word, a.text)
			}
		}
	}
	check("onFile", "unknown", "", "pairing on file", "version 0.28.2")
	write("us/pixel-versions/status", `{"error":"clock","paired":false,"address":"private"}`)
	check("onFile", "unknown", "clock", "Mac sync status unknown", "clocks")
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"pair","held":["private"]}}`)
	check("onFile", "pair", "clock", "Mac cannot use its pairing", "Kindle previously reported", "clocks")
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"connected"}}`)
	check("onFile", "connected", "clock", "Mac reports a connection")
	write("us/pixel-versions/status", `{"error":"pair"}`)
	t.Setenv("HEALTH", `{"build":"0.28.2","first":true,"ready":false}`)
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"away"}}`)
	check("onFile", "away", "pair", "Start a new desk", "Mac reports the Kindle is away")
	// The Kindle's own live word is newer than its saved error.
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"away"}}`)
	for state, words := range map[string]string{
		"pair":      "The Kindle refuses the pairing. Check that the date is right on both. If it is, unpair and pair them again.",
		"connected": "The Kindle reports a connection.",
		"off":       "Sync is off on the Kindle.",
		"private":   "",
	} {
		t.Setenv("HEALTH", `{"build":"0.28.2","ready":true,"syncState":"`+state+`"}`)
		if words == "" {
			check("onFile", "away", "pair", "Mac reports the Kindle is away", "Kindle previously reported")
			continue
		}
		check("onFile", "away", "pair", words)
		a, err := x.run([]string{"kindle", "status"})
		if err != nil || a.data["kindleSync"] != state || strings.Contains(a.text, "previously") {
			t.Errorf("live state %s gave %v %v", state, a, err)
		}
	}
	// Sync working says nothing about these.
	for saved, words := range map[string]string{"storage": "a storage issue", "display": "a display issue", "lost": "a missing desk"} {
		write("us/pixel-versions/status", `{"error":"`+saved+`"}`)
		for mac, kindle := range map[string]string{"connected": "", "away": "connected"} {
			x.client.http.Transport = macStatusReply(`{"peer":{"state":"` + mac + `"}}`)
			t.Setenv("HEALTH", `{"build":"0.28.2","syncState":"`+kindle+`"}`)
			check("onFile", mac, saved, "Kindle previously reported "+words)
		}
	}
	write("pair/.new-pairing", "")
	write("us/pixel-versions/status", `{"error":"private"}`)
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"private"}}`)
	t.Setenv("HEALTH", `{"build":"private"}`)
	check("pending", "unknown", "", "pairing unfinished", "version unknown")
	write("us/pixel-versions/status", strings.Repeat("x", 20000))
	t.Setenv("HEALTH", "")
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"deaf"}}`)
	check("pending", "deaf", "", "Mac cannot listen", "version unknown")
	if err := os.Remove(filepath.Join(f.dir, "proc/31/exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(f.dir, "pair")); err != nil {
		t.Fatal(err)
	}
	write("us/pixel-versions/status", `{"error":"copy"}`)
	x.client.http.Transport = macStatusReply(`{"peer":{"state":"off"}}`)
	check("none", "off", "copy", "desk closed", "no pairing on file", "could not save")
}

func TestKindle(t *testing.T) {
	f := fakeKindle(t)
	f.fails(exitRefused, "kindle", "status")
	for _, bad := range []string{"StrictHostKeyChecking=no", "stricthostkeychecking off", "StrictHostKeyChecking=accept-new", "ProxyCommand=touch bad", "Password=secret", "Include=/tmp/file"} {
		f.fails(exitUsage, "kindle", "connect", "root@reader", "-o", bad)
	}
	f.fails(exitUsage, "kindle", "connect", "root:pass@reader")
	f.ok("kindle", "connect", "root@reader", "-o", "HostKeyAlgorithms=+ssh-rsa", "-o", "Port=22", "-i", "/key file")
	if s := f.ok("kindle", "status"); s["reachable"] != true || s["awake"] != true || s["deskOpen"] != true || s["battery"] != 72.0 || s["paired"] != true || s["version"] != "0.24.0" {
		t.Fatal(s)
	}
	f.ok("kindle", "wake")
	f.ok("kindle", "open")
	f.ok("kindle", "close")
	f.ok("kindle", "sleep")
	path := f.ok("kindle", "screenshot")["path"].(string)
	checkPNG(t, path, image.Rect(0, 0, 600, 800))
	data, _ := os.ReadFile(path)
	pic, _ := png.Decode(bytes.NewReader(data))
	if bytes.Contains(pic.(*image.Gray).Pix, []byte("padding!")) {
		t.Fatal("row padding leaked into picture")
	}
	f.fails(exitUnsaved, "kindle", "screenshot", path)
	for _, c := range []struct {
		why, action string
		code        int
	}{
		{"asleep", "open", exitRefused}, {"book", "open", exitRefused}, {"private", "screenshot", exitRefused},
		{"stuck", "close", exitRefused}, {"stuck", "sleep", exitRefused}, {"down", "status", exitDown}, {"changed", "connect", exitRefused}, {"short", "screenshot", exitUnsaved},
	} {
		t.Setenv("FAIL", c.why)
		args := []string{"kindle", c.action}
		if c.action == "connect" {
			args = append(args, "root@reader")
		}
		r := f.fails(c.code, args...)
		if c.why == "changed" && !strings.Contains(fmt.Sprint(r), "host key") {
			t.Fatal(r)
		}
	}
	t.Setenv("FAIL", "")
	t.Setenv("STRIDE", "609")
	f.fails(exitRefused, "kindle", "screenshot")
}

func checkPNG(t *testing.T, path string, bounds image.Rectangle) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := png.Decode(bytes.NewReader(data))
	if err != nil || m.Bounds() != bounds {
		t.Fatal("bad picture", err)
	}
	for name, mode := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		if s, e := os.Stat(name); e != nil || s.Mode().Perm() != mode {
			t.Fatal(name, s, e)
		}
	}
}

func TestDeskScreenshot(t *testing.T) {
	f := fakeKindle(t)
	f.fails(exitDown, "screenshot")
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /screenshot", func(w http.ResponseWriter, r *http.Request) { png.Encode(w, photo(120, 90)) })
	s := &http.Server{Handler: mux}
	go s.Serve(ln)
	defer s.Close()
	path := f.ok("screenshot")["path"].(string)
	checkPNG(t, path, image.Rect(0, 0, 120, 90))
	f.fails(exitUsage, "screenshot", "a", "b")
}

func TestKindlePairingRestartsBothDesks(t *testing.T) {
	f := fakeKindle(t)
	f.ok("kindle", "connect", "root@reader", "-o", "Port=2222")
	original := pairScript
	t.Cleanup(func() { pairScript = original })
	// A stand-in requires that the Mac socket has disappeared before it runs.
	pairScript = `
import os, sys
assert not os.path.exists(os.path.join(os.environ["HOME"], "control.sock"))
assert "Port=2222" in sys.argv and "StrictHostKeyChecking=yes" in sys.argv
with open(os.path.join(os.environ["HOME"], "log"), "a") as f:
    print(sys.argv[1],file=f)
if os.getenv("FAIL"):
    sys.exit("Pairing was refused.")
`
	var s *http.Server
	launch := func() error {
		ln, err := net.Listen("unix", f.socket)
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("POST /close", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(204)
			ln.Close()
		})
		mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"1"}`) })
		s = &http.Server{Handler: mux}
		go s.Serve(ln)
		return nil
	}
	if err := launch(); err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	for _, action := range []string{"pair", "unpair"} {
		for _, fail := range []string{"", "fail"} {
			t.Setenv("FAIL", fail)
			var output bytes.Buffer
			x := &tool{launch: launch, out: &output}
			code := x.main([]string{"--socket", f.socket, "kindle", action}, &output)
			if fail == "" && code != 0 || fail != "" && (code != exitRefused || !strings.Contains(output.String(), "Pairing was refused.")) {
				t.Fatal(action, code, output.String())
			}
			f.ok("status")
			log := filepath.Join(f.dir, "log")
			if data, _ := os.ReadFile(log); string(data) != "close\n"+action+"\nopen\n" {
				t.Fatal(string(data))
			}
			os.Remove(log)
		}
	}
}

func TestKindleMCP(t *testing.T) {
	f := fakeKindle(t)
	// The person sets up the connection. An agent uses it.
	f.ok("kindle", "connect", "root@reader", "-o", "Port=2222")
	x := tool{client: newClient(f.socket)}
	for _, c := range []struct {
		args string
		bad  bool
	}{
		{`{"action":"connect","host":"root@reader","options":["Port=2222"]}`, true},
		{`{"action":"status"}`, false},
		{`{"action":"open","path":"/tmp/x"}`, true},
		{`{"action":"screenshot","path":"relative.png"}`, true},
		{`{"action":"connect","host":"--socket","identity":"bad"}`, true},
	} {
		if r := x.callTool(mcpTools["desk_kindle"], []byte(c.args)); (r["isError"] == true) != c.bad {
			t.Error(c, r)
		}
	}
}
