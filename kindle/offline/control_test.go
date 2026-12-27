package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Socket paths are short, so t.TempDir() with its long names does not fit.
func controlFolder(t *testing.T) string {
	if runtime.GOOS != "darwin" {
		t.Skip("the control socket is for the Mac")
	}
	dir, err := os.MkdirTemp("", "px")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func dialControl(path string) *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
}

func ask(t *testing.T, c *http.Client, method, path string, body []byte) (int, string) {
	t.Helper()
	r, _ := http.NewRequest(method, "http://pixel"+path, bytes.NewReader(body))
	w, err := c.Do(r)
	if err != nil {
		t.Fatal(method, path, err)
	}
	defer w.Body.Close()
	data, _ := io.ReadAll(w.Body)
	return w.StatusCode, string(data)
}

func TestControlSocketOwnership(t *testing.T) {
	dir := controlFolder(t)
	path := filepath.Join(dir, "control.sock")
	a := liveApp(t)
	stop, err := a.serveControl(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode() != os.ModeSocket|0600 {
		t.Fatal(info, err)
	}
	if _, err = liveApp(t).serveControl(path); !errors.Is(err, errControlLive) {
		t.Fatal("replaced a live socket", err)
	}
	if code, _ := ask(t, dialControl(path), "GET", "/status", nil); code != 200 {
		t.Fatal("probe broke the live socket", code)
	}
	// Something else that took the name keeps it when this desk stops.
	os.Remove(path)
	os.WriteFile(path, nil, 0600)
	stop()
	if _, err = os.Lstat(path); err != nil {
		t.Fatal("removed a file that is not ours")
	}
	os.Remove(path)
	next, err := liveApp(t).serveControl(path)
	if err != nil {
		t.Fatal("stopping did not free the name", err)
	}
	next()
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("socket left behind", err)
	}
	// A crash leaves the file. Nobody answers, so it is safe to replace.
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	if stop, err = a.serveControl(path); err != nil {
		t.Fatal("stale socket", err)
	}
	stop()

	os.WriteFile(path, []byte("keep"), 0600)
	if _, err = a.serveControl(path); err == nil {
		t.Fatal("replaced a file")
	}
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatal("file lost")
	}
	os.Remove(path)
	link := filepath.Join(controlFolder(t), "l")
	os.Symlink(dir, link)
	for _, bad := range []string{"control.sock", dir + "/../x.sock", filepath.Join(link, "c.sock"), filepath.Join(dir, "none", "c.sock"), filepath.Join(dir, strings.Repeat("x", 104))} {
		if _, err = a.serveControl(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	os.Chmod(dir, 0755)
	if _, err = a.serveControl(path); err == nil {
		t.Fatal("accepted an open folder")
	}
}

// A desk made or restored beside a running one once waited for ever.
func TestControlLeavesRoomForAnotherDesk(t *testing.T) {
	dir := controlFolder(t)
	a := liveApp(t)
	stop, err := a.serveControl(filepath.Join(dir, "c.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	made := make(chan error, 1)
	go func() { made <- createVerified(filepath.Join(dir, "Restored"), newDesk(time.Now())) }()
	select {
	case err := <-made:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a running desk blocked a restore")
	}
}

func TestControlRefusesOtherUsers(t *testing.T) {
	path := filepath.Join(controlFolder(t), "c.sock")
	ln, folder, err := listenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	guard := &userListener{UnixListener: ln, uid: uint32(os.Getuid()) + 1, slots: make(chan struct{}, 1), closed: make(chan struct{})}
	server := &http.Server{Handler: http.NotFoundHandler()}
	go server.Serve(guard)
	defer server.Close()
	for i := 0; i < 3; i++ {
		if w, err := dialControl(path).Get("http://pixel/status"); err == nil {
			w.Body.Close()
			t.Fatal("served another user")
		}
	}
}

func TestControlRequests(t *testing.T) {
	path := filepath.Join(controlFolder(t), "c.sock")
	a := liveApp(t)
	stop, err := a.serveControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := dialControl(path)
	if code, body := ask(t, c, "GET", "/status", nil); code != 200 || body != `{"features":["follow"],"peer":{"lastSync":0,"state":"off"},"revision":"1","version":"`+buildVersion+"\"}\n" {
		t.Fatal(code, body)
	}
	a.peerStatus = func() (string, int64) { return "connected", 7 }
	if _, body := ask(t, c, "GET", "/status", nil); !strings.Contains(body, `"connected"`) {
		t.Fatal(body)
	}
	woke := make(chan string, 1)
	go func() {
		w, err := dialControl(path).Get("http://pixel/changes?after=1")
		if err != nil {
			woke <- err.Error()
			return
		}
		data, _ := io.ReadAll(w.Body)
		woke <- string(data)
	}()
	owl := `[{"kind":"SetPreference","name":"pet","value":"owl"}]`
	if code, body := ask(t, c, "POST", "/ops", []byte(owl)); code != 200 || body != "{\"revision\":\"2\"}\n" {
		t.Fatal(code, body)
	}
	if got := <-woke; got != "{\"revision\":\"2\"}\n" {
		t.Fatal(got)
	}
	if code, body := ask(t, c, "GET", "/state", nil); code != 200 || !strings.Contains(body, `"owl"`) {
		t.Fatal(code, body)
	}
	for _, bad := range []string{"", "{}", "[]", "null", "[null]", owl + "[]", owl + `,"x":1`, `[{"kind":"SetPreference","name":"pet","name":"pet","value":"cat"}]`,
		`[{"kind":"SetPreference","name":"pet","value":"horse"}]`, `[{"kind":"SetPreference","name":"history","value":{}}]`, "[" + strings.Repeat(owl[1:len(owl)-1]+",", 64) + owl[1:]} {
		if code, _ := ask(t, c, "POST", "/ops", []byte(bad)); code != 422 {
			t.Error(code, bad)
		}
	}
	if code, _ := ask(t, c, "POST", "/ops", make([]byte, maxOps+1)); code != 413 {
		t.Error("large edit", code)
	}
	for request, want := range map[string]int{"GET /changes": 422, "GET /changes?after=-1": 422, "GET /ops": 405, "DELETE /state": 405, "GET /v2/view": 404, "GET /agenda": 204} {
		method, path, _ := strings.Cut(request, " ")
		if code, _ := ask(t, c, method, path, nil); code != want {
			t.Error(request, code)
		}
	}
	feed, _ := json.Marshal(map[string]any{"asof": time.Now().Unix(), "calendars": []any{}, "events": []any{}})
	if code, _ := ask(t, c, "PUT", "/agenda", feed); code != 204 {
		t.Fatal("agenda", code)
	}
	if code, body := ask(t, c, "GET", "/agenda", nil); code != 200 || body != string(feed) {
		t.Fatal(code, body)
	}
	if code, _ := ask(t, c, "PUT", "/agenda", []byte("[")); code != 422 {
		t.Error("bad agenda", code)
	}
	var picture bytes.Buffer
	png.Encode(&picture, image.NewGray(image.Rect(0, 0, 600, 800)))
	if code, body := ask(t, c, "POST", "/asset", picture.Bytes()); code != 200 || !strings.Contains(body, fingerprint(picture.Bytes())) {
		t.Error(code, body)
	}
	if code, _ := ask(t, c, "POST", "/asset", []byte("no")); code != 422 {
		t.Error("bad picture", code)
	}
	a.recovery = &recoveryNotice{Reason: "storage"}
	for _, path := range []string{"/state", "/status"} {
		if code, body := ask(t, c, "GET", path, nil); code != 503 || !strings.Contains(body, "recovery") {
			t.Error(path, code, body)
		}
	}
	if code, _ := ask(t, c, "POST", "/ops", []byte(owl)); code != 503 {
		t.Error("edit during recovery", code)
	}
}

// The server's eight second read limit must not cut a quiet wait short.
func TestControlWaitOutlastsReadLimit(t *testing.T) {
	t.Parallel()
	path := filepath.Join(controlFolder(t), "c.sock")
	a := liveApp(t)
	stop, err := a.serveControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	go func() {
		time.Sleep(9 * time.Second)
		a.apply([]fields{{"kind": encoded("SetPreference"), "name": encoded("pet"), "value": encoded("owl")}})
	}()
	start := time.Now()
	if code, body := ask(t, dialControl(path), "GET", "/changes?after=1", nil); code != 200 || !strings.Contains(body, `"2"`) || time.Since(start) < 9*time.Second {
		t.Fatal(code, body, time.Since(start))
	}
}

func TestWindowRequests(t *testing.T) {
	dir := controlFolder(t)
	path := filepath.Join(dir, "s")
	a := liveApp(t)
	a.native = make(chan string, 1)
	stop, err := a.serveControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := dialControl(path)
	done := make(chan string, 1)
	go func() {
		r, err := c.Get("http://pixel/screenshot")
		if err != nil {
			done <- err.Error()
			return
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		done <- string(b)
	}()
	select {
	case line := <-a.native:
		id, ok := strings.CutPrefix(line, "snapshot ")
		if !ok || len(id) != 48 {
			t.Fatal(line)
		}
		if code, _ := ask(t, c, "PUT", "/snapshot/wrong", nil); code != 404 {
			t.Fatal(code)
		}
		if code, _ := ask(t, c, "PUT", "/snapshot/"+id, []byte("picture")); code != 204 {
			t.Fatal(code)
		}
		if data := <-done; data != "picture" {
			t.Fatal(data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no request")
	}
	if code, _ := ask(t, c, "POST", "/close", nil); code != 204 || <-a.native != "close" {
		t.Fatal(code)
	}
}

func TestPrivateCalendarRequest(t *testing.T) {
	a := liveApp(t)
	a.native = make(chan string, 1)
	path := filepath.Join(controlFolder(t), "s")
	stop, err := a.serveControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := dialControl(path)
	for _, body := range []string{`{"action":"share"}`, `{"action":"status","target":"x"}`, `{"action":"allow","action":"list"}`, `{"action":"share","target":"x\nclose"}`, `{"action":"other"}`} {
		if code, _ := ask(t, c, "POST", "/calendar", []byte(body)); code != 422 {
			t.Fatal(body, code)
		}
	}
	if code, _ := ask(t, c, "POST", "/calendar", make([]byte, 4097)); code != 413 {
		t.Fatal(code)
	}
	body := `{"action":"share","target":"account/Study"}`
	done := make(chan int, 1)
	go func() {
		r, err := c.Post("http://pixel/calendar", "application/json", strings.NewReader(body))
		if err != nil {
			done <- 0
			return
		}
		defer r.Body.Close()
		done <- r.StatusCode
	}()
	select {
	case line := <-a.native:
		args := strings.Split(line, " ")
		if len(args) != 3 || args[0] != "calendar" || len(args[1]) != 48 {
			t.Fatal(line)
		}
		raw, err := base64.StdEncoding.DecodeString(args[2])
		var q map[string]string
		if err != nil || json.Unmarshal(raw, &q) != nil || q["action"] != "share" || q["target"] != "account/Study" || q["until"] == "" {
			t.Fatal("bad calendar request")
		}
		if code, _ := ask(t, c, "PUT", "/snapshot/"+args[1], nil); code != 404 {
			t.Fatal(code)
		}
		if code, _ := ask(t, c, "POST", "/calendar", []byte(body)); code != 503 {
			t.Fatal(code)
		}
		if code, _ := ask(t, c, "PUT", "/calendar/"+args[1], []byte(`{"access":"refused"}`)); code != 204 || <-done != 200 {
			t.Fatal(code)
		}
		if code, _ := ask(t, c, "PUT", "/calendar/"+args[1], nil); code != 404 {
			t.Fatal(code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no native request")
	}
}
