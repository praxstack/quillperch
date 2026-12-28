package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T) (*app, string) {
	path := filepath.Join(controlFolder(t), "c.sock")
	a := liveApp(t)
	stop, err := a.serveControl(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return a, path
}

func pet(name string) []fields {
	return []fields{{"kind": encoded("SetPreference"), "name": encoded("pet"), "value": encoded(name)}}
}

func TestControlEditAgainstAnOlderDesk(t *testing.T) {
	a, path := serve(t)
	c := dialControl(path)
	owl, cat := encoded(pet("owl")), encoded(pet("cat"))
	if code, body := ask(t, c, "POST", "/ops?base=1", owl); code != 200 || !strings.Contains(body, `"2"`) {
		t.Fatal(code, body)
	}
	if code, body := ask(t, c, "POST", "/ops?base=1", cat); code != 409 || !strings.Contains(body, "moved") || a.revision() != 2 {
		t.Fatal(code, body)
	}
	for _, base := range []string{"", "0", "-1", "x", "2&base=2"} {
		if code, _ := ask(t, c, "POST", "/ops?base="+base, cat); code != 422 {
			t.Error("base", base, code)
		}
	}
	// Without a base the newest desk takes the edit, as other clients expect.
	if code, _ := ask(t, c, "POST", "/ops", cat); code != 200 || a.revision() != 3 {
		t.Fatal(code)
	}
}

func TestApplyChecksTheClock(t *testing.T) {
	a := liveApp(t)
	now := time.Now().UnixMilli()
	for name, op := range map[string]string{
		"late start":  fmt.Sprintf(`{"kind":"Start","end":%d,"left":1500,"duration":25,"localSelected":true,"rest":false,"day":""}`, now-3600000+1500000),
		"future time": fmt.Sprintf(`{"kind":"SampleClock","value":%d}`, now+3600000),
		"wrong day":   `{"kind":"NextDay","value":"2999-01-01"}`,
	} {
		var f fields
		deskDecode([]byte(op), &f)
		if _, err := a.apply([]fields{f}); !errors.Is(err, errEdit) {
			t.Error(name, err)
		}
	}
	if a.revision() != 1 {
		t.Fatal("desk changed")
	}
}

func TestApplyConfirmingTheClockAllowsAStart(t *testing.T) {
	a := liveApp(t)
	// The Mac slept: the wall clock is an hour ahead of the running clock.
	a.anchorClock(time.Now())
	a.wallBase -= 3600000
	op := func(kind string, value any) fields { return fields{"kind": encoded(kind), "value": encoded(value)} }
	start := func() error {
		now := time.Now().UnixMilli()
		_, err := a.apply([]fields{op("SampleClock", now), {"kind": encoded("Start"), "end": encoded(now + 1500000), "left": encoded(1500), "duration": encoded(25), "localSelected": encoded(true), "rest": encoded(false), "day": encoded("")}})
		return err
	}
	if start() == nil {
		t.Fatal("started on a clock in doubt")
	}
	for _, hold := range []bool{true, false} {
		if _, err := a.apply([]fields{op("HoldClock", hold)}); err != nil {
			t.Fatal(hold, err)
		}
	}
	if err := start(); err != nil {
		t.Fatal("confirmed clock still in doubt", err)
	}
}

func TestPageSaveWakesListeners(t *testing.T) {
	a := liveApp(t)
	next := a.changed()
	if w := submit(a, example(1, 1, "owl")); w.Code != 200 {
		t.Fatal(w.Code)
	}
	select {
	case <-next:
	default:
		t.Fatal("listeners were not told")
	}
}

// A client that stops halfway through a body must not keep its connection.
func TestControlDropsAStalledBody(t *testing.T) {
	t.Parallel()
	_, path := serve(t)
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	start := time.Now()
	fmt.Fprint(conn, "POST /ops HTTP/1.1\r\nHost: pixel\r\nContent-Length: 100\r\n\r\n[")
	conn.SetReadDeadline(start.Add(12 * time.Second))
	reply := make([]byte, 64)
	if n, err := conn.Read(reply); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("still waiting after", time.Since(start), string(reply[:n]))
	}
}

func TestControlLimitsWaiters(t *testing.T) {
	a, path := serve(t)
	done := make(chan int, maxControlWaits)
	for i := 0; i < maxControlWaits; i++ {
		go func() {
			// The probe below can briefly hold a place, so try again if refused.
			for code := 503; ; time.Sleep(10 * time.Millisecond) {
				if w, err := dialControl(path).Get("http://pixel/changes?after=1"); err != nil {
					code = 0
				} else {
					w.Body.Close()
					code = w.StatusCode
				}
				if code != 503 {
					done <- code
					return
				}
			}
		}()
	}
	// Waiters arrive in their own time. One more is refused once all have.
	c := dialControl(path)
	c.Timeout = 300 * time.Millisecond
	busy := false
	for i := 0; i < 50 && !busy; i++ {
		if w, err := c.Get("http://pixel/changes?after=1"); err == nil {
			busy = w.StatusCode == 503
			w.Body.Close()
		}
	}
	if !busy {
		t.Error("no limit on waiters")
	}
	if code, _ := ask(t, dialControl(path), "GET", "/status", nil); code != 200 {
		t.Error("waiters block other requests", code)
	}
	a.apply(pet("owl"))
	for i := 0; i < maxControlWaits; i++ {
		if code := <-done; code != 200 {
			t.Error("waiter", code)
		}
	}
}

func TestIdleClientsDoNotLockOthersOut(t *testing.T) {
	_, path := serve(t)
	for i := 0; i < maxControlConns+4; i++ {
		c := dialControl(path)
		keepAlive(c)
		c.Timeout = 3 * time.Second
		w, err := c.Get("http://pixel/status")
		if err != nil {
			t.Fatal("client", i, err)
		}
		w.Body.Close()
	}
}

// macOS refuses a connection when the queue is full, exactly as it does when
// nobody listens. A desk that is only busy must keep its socket.
func TestFullBacklogIsNotAStaleSocket(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("other systems let a client wait instead")
	}
	path := filepath.Join(controlFolder(t), "c.sock")
	ln, folder, err := listenControl(path) // nobody accepts
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	defer ln.Close()
	full := false
	for i := 0; i < 2000 && !full; i++ {
		conn, err := net.DialTimeout("unix", path, time.Second)
		if full = err != nil; !full {
			defer conn.Close()
		}
	}
	if !full {
		t.Fatal("could not fill the queue")
	}
	before, _ := os.Lstat(path)
	if _, _, err = listenControl(path); !errors.Is(err, errControlLive) {
		t.Fatal(err)
	}
	if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("replaced a busy socket")
	}
}

func TestControlRefusesAWallpaperWithoutItsPicture(t *testing.T) {
	a, path := serve(t)
	c := dialControl(path)
	var data bytes.Buffer
	png.Encode(&data, image.NewGray(image.Rect(0, 0, 60, 80)))
	id := fingerprint(data.Bytes())
	add := []fields{{"kind": encoded("AddWallpaper"), "value": encoded(map[string]string{"id": id, "name": "Hills"})}}
	set := []fields{{"kind": encoded("SetPreference"), "name": encoded("wallpaper"), "value": encoded(id)}}
	for _, ops := range [][]fields{add, set} {
		if code, body := ask(t, c, "POST", "/ops", encoded(ops)); code != 422 || !strings.Contains(body, "picture") {
			t.Fatal(code, body)
		}
	}
	builtin := []fields{{"kind": encoded("SetPreference"), "name": encoded("wallpaper"), "value": encoded("builtin:hills")}}
	if code, body := ask(t, c, "POST", "/ops", encoded(builtin)); code != 200 {
		t.Fatal(code, body)
	}
	if code, _ := ask(t, c, "POST", "/asset", data.Bytes()); code != 200 {
		t.Fatal(code)
	}
	for _, ops := range [][]fields{add, set} {
		if code, body := ask(t, c, "POST", "/ops", encoded(ops)); code != 200 {
			t.Fatal(code, body)
		}
	}
	// Sync delivers the row first and the picture later.
	other := liveApp(t)
	if _, err := other.apply(add); err != nil || a.revision() == 0 {
		t.Fatal(err)
	}
}

func TestStateCarriesTheClockOffset(t *testing.T) {
	_, path := serve(t)
	_, offset := time.Now().Zone()
	if _, body := ask(t, dialControl(path), "GET", "/state", nil); !strings.Contains(body, fmt.Sprintf(`"offset":%d`, offset)) {
		t.Fatal(body)
	}
}

func TestAssetLimits(t *testing.T) {
	noise := image.NewGray(image.Rect(0, 0, maxAssetSide, maxAssetSide))
	rand.Read(noise.Pix)
	var large, small bytes.Buffer
	png.Encode(&large, noise)
	png.Encode(&small, image.NewGray(image.Rect(0, 0, 60, 80)))
	if _, err := png.Decode(bytes.NewReader(large.Bytes())); err != nil || large.Len() <= maxAsset {
		t.Fatal("fixture", large.Len(), err)
	}
	dir := t.TempDir()
	if _, err := putAsset(dir, large.Bytes()); err == nil {
		t.Fatal("stored a picture over the size limit")
	}
	id, err := putAsset(dir, small.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	// The same bytes behind a link are refused: the link could change later.
	real := filepath.Join(dir, "elsewhere.png")
	os.Rename(assetPath(dir, id), real)
	os.Symlink(real, assetPath(dir, id))
	if _, err = getAsset(dir, id); err == nil {
		t.Fatal("followed a link")
	}
	_, path := serve(t)
	if code, _ := ask(t, dialControl(path), "POST", "/asset", make([]byte, maxAsset+1)); code != 413 {
		t.Fatal(code)
	}
}
