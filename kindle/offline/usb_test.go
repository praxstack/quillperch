package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kindle-desk/panel/internal/store"
)

func TestUSBStart(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pixel-data", "desk")
	first := func() (*app, string) {
		a := newApp(nil)
		a.grant, a.dir, a.usb = "", dir, root
		a.recovery = usbNotice(root, dir)
		return a, a.display.rotate()
	}
	a, key := first()
	if a.recovery.Reason != "first" || call(a, "POST", "/v2/start", "bad", nil).Code != 403 || call(a, "POST", "/v2/exit", key, nil).Code != 204 {
		t.Fatal("first choice")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("created without a tap")
	}
	a, key = first()
	if call(a, "POST", "/v2/start", key, nil).Code != 204 {
		t.Fatal("tap refused")
	}
	if !a.exiting.Load() {
		t.Fatal("welcome still open during restart")
	}
	if _, err := store.Open(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".keep"); err != nil {
		t.Fatal(err)
	}
	a, key = first()
	if a.recovery.Reason != "lost" || call(a, "POST", "/v2/start", key, nil).Code != 403 {
		t.Fatal("missing previous desk")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("replaced previous desk")
	}
}

func TestUSBStartRace(t *testing.T) {
	root := t.TempDir()
	a := newApp(nil)
	a.usb, a.dir, a.grant = root, filepath.Join(root, "pixel-data", "desk"), ""
	a.recovery = usbNotice(root, a.dir)
	key := a.display.rotate()
	os.MkdirAll(a.dir, 0700)
	path := filepath.Join(a.dir, "state.A")
	os.WriteFile(path, []byte("private text"), 0600)
	if call(a, "POST", "/v2/start", key, nil).Code < 400 {
		t.Fatal("overwrote existing folder")
	}
	if got, _ := os.ReadFile(path); string(got) != "private text" {
		t.Fatal("lost text")
	}
}

func TestUSBReportAndBack(t *testing.T) {
	a := liveApp(t)
	if call(a, "POST", "/v2/peer", a.write, []byte("report")).Code != 403 {
		t.Fatal("desktop report")
	}
	a.usb = t.TempDir()
	os.Mkdir(filepath.Join(a.usb, "pixel-versions"), 0700)
	t.Setenv("PIXEL_PREVIOUS", strings.Repeat("a", 64))
	a.peerStatus = func() (string, int64) { return "clock", 12345 }
	for _, action := range []string{"report", "back"} {
		if call(a, "POST", "/v2/peer", "bad", []byte(action)).Code != 403 || call(a, "POST", "/v2/peer", a.write, []byte(action)).Code != 204 {
			t.Fatal(action)
		}
	}
	saved, _ := os.ReadFile(filepath.Join(a.usb, "Pixel-report.txt"))
	for _, item := range []string{"12345", "clock", buildVersion, "battery", "free", "paired"} {
		if !bytes.Contains(saved, []byte(item)) {
			t.Fatal(item, string(saved))
		}
	}
	if bytes.Contains(saved, []byte(a.usb)) || bytes.Contains(saved, []byte(a.write)) {
		t.Fatal("private report")
	}
	back, _ := os.ReadFile(filepath.Join(a.usb, "pixel-versions/back"))
	if string(back) != strings.Repeat("a", 64) {
		t.Fatal("no rollback")
	}
	path := filepath.Join(a.usb, "Pixel-report.txt")
	os.WriteFile(path, []byte("saved text"), 0600)
	call(a, "POST", "/v2/peer", a.write, []byte("report"))
	if data, _ := os.ReadFile(path); string(data) != "saved text" {
		t.Fatal("overwrote a file")
	}
}

func TestReportKeepsOnlyDeviceFacts(t *testing.T) {
	a := liveApp(t)
	a.usb = t.TempDir()
	os.Mkdir(filepath.Join(a.usb, "pixel-versions"), 0700)
	a.recordStatus("clock", 345)
	a.recordStatus("connected", 350)
	a.recordStatus("private name and 192.168.1.10", 0)
	r := a.report()
	if r.Last != 350 || r.Error != "clock" || r.Free < 0 {
		t.Fatal(r)
	}
	if firmware([]byte("Kindle 5.18.1.1.1 (1234)")) != "5.18.1.1.1" || firmware([]byte("home 192.168.1.10")) != "" {
		t.Fatal("unexpected firmware version")
	}
}

func TestUSBRecoveryNewer(t *testing.T) {
	a := newApp(nil)
	a.usb, a.grant = t.TempDir(), ""
	a.recovery = &recoveryNotice{Reason: "storage"}
	path := filepath.Join(a.usb, "pixel-versions", "back")
	os.Mkdir(filepath.Dir(path), 0700)
	os.WriteFile(path, []byte(strings.Repeat("b", 64)), 0600)
	for _, id := range []string{"invalid", strings.Repeat("a", 64)} {
		t.Setenv("PIXEL_PREVIOUS", id)
		view := call(a, "POST", "/v2/view", "view", nil)
		var v struct {
			Display, Token string
			Previous       bool
		}
		if json.Unmarshal(view.Body.Bytes(), &v) != nil || v.Display == "" || v.Token != "" || v.Previous != (id != "invalid") {
			t.Fatal(view.Body.String())
		}
		for _, path := range []string{"/v2/commands", "/v2/start", "/v2/peer"} {
			if call(a, "POST", path, v.Display, nil).Code != 403 {
				t.Fatal(path)
			}
		}
		if call(a, "POST", "/v2/newer", "bad", nil).Code != 403 || call(a, "POST", "/v2/newer", v.Display, []byte("other")).Code != 403 {
			t.Fatal("accepted invalid choice")
		}
		got := call(a, "POST", "/v2/newer", v.Display, nil).Code
		if id == "invalid" {
			if got != 403 {
				t.Fatal(got)
			}
		} else if got != 204 {
			t.Fatal(got)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("rollback remains")
	}
	view := call(a, "POST", "/v2/view", "view", nil)
	var newest struct {
		Display  string
		Previous bool
	}
	if json.Unmarshal(view.Body.Bytes(), &newest) != nil || newest.Display == "" || newest.Previous ||
		call(a, "POST", "/v2/newer", newest.Display, nil).Code != 403 {
		t.Fatal("offered a newer version while already running it", view.Body.String())
	}
}

func TestUSBHistory(t *testing.T) {
	for _, evidence := range []string{"pixel-backups", "pair/peer.pem"} {
		t.Run(evidence, func(t *testing.T) {
			root := t.TempDir()
			old := readerPeer
			readerPeer = filepath.Join(root, "pair", "peer.pem")
			defer func() { readerPeer = old }()
			a := newApp(nil)
			a.usb, a.dir, a.grant = root, filepath.Join(root, "pixel-data", "desk"), ""
			a.recovery = usbNotice(root, a.dir)
			if evidence == "pixel-backups" {
				os.Mkdir(filepath.Join(root, evidence), 0700)
			} else {
				os.Mkdir(filepath.Dir(readerPeer), 0700)
				os.WriteFile(readerPeer, []byte("pair"), 0600)
			}
			if usbNotice(root, a.dir).Reason != "lost" || call(a, "POST", "/v2/start", a.display.rotate(), nil).Code != 409 {
				t.Fatal("ignored earlier desk")
			}
			marker := filepath.Join(root, "pixel-desk.fresh")
			os.WriteFile(marker, []byte("Pixel Companion\n"), 0600)
			a.recovery = usbNotice(root, a.dir)
			if a.recovery.Reason != "first" || call(a, "POST", "/v2/start", a.display.rotate(), nil).Code != 204 {
				t.Fatal("fresh start refused")
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("fresh marker remains")
			}
		})
	}
}

func TestUSBTwoDesks(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"pixel-data", "pixel-offline"} {
		dir := filepath.Join(root, name, "desk")
		os.MkdirAll(dir, 0700)
		os.WriteFile(filepath.Join(dir, "state.A"), []byte(name), 0600)
	}
	a := newApp(nil)
	a.usb, a.dir, a.grant = root, filepath.Join(root, "pixel-data", "desk"), ""
	a.recovery = usbNotice(root, a.dir)
	if a.recovery.Reason != "both" || call(a, "POST", "/v2/start", a.display.rotate(), nil).Code != 403 {
		t.Fatal("ambiguous desk", a.recovery)
	}
}

func TestUSBPreserveUnrelatedMarker(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "pixel-desk.fresh")
	if err := os.WriteFile(path, []byte("saved text"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rememberDesk(root); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "saved text" {
		t.Fatal("removed unrelated text")
	}
}

func TestUSBEnrollBeforeFirstStart(t *testing.T) {
	root := privateRoot(t)
	mac := filepath.Join(root, "mac")
	fp, err := createIdentity(mac, macName)
	if err != nil {
		t.Fatal(err)
	}
	old := readerPeer
	defer func() { readerPeer = old }()
	for _, evidence := range []string{"", "pixel-desk.used", "pixel-backups", "pixel-data/desk", "pixel-offline/desk", "before-meeting.json", "pixel-desk.fresh"} {
		t.Run("with_"+evidence, func(t *testing.T) {
			usb := privateRoot(t)
			t.Setenv("PIXEL_USB", usb)
			home := filepath.Join(privateRoot(t), "reader")
			readerPeer = filepath.Join(home, "peer.pem")
			if _, err := createIdentity(home, readerName); err != nil {
				t.Fatal(err)
			}
			if evidence == "before-meeting.json" {
				os.WriteFile(filepath.Join(home, evidence), []byte("saved"), 0600)
			} else if evidence != "" {
				os.MkdirAll(filepath.Join(usb, evidence), 0700)
			}
			err := enroll(home, readerName, filepath.Join(mac, "public.pem"), fp)
			if evidence == "pixel-desk.fresh" {
				if err == nil || present(readerPeer) {
					t.Fatal("enrolled without a usable first start marker")
				}
				return
			}
			if err != nil || !present(readerPeer) {
				t.Fatal("enrollment failed", err)
			}
			first := usbNotice(usb, filepath.Join(usb, "pixel-data", "desk")).Reason == "first"
			if first != (evidence == "") || first != freshDesk(usb) {
				t.Fatal("wrong first start after pairing", evidence)
			}
		})
	}
}

func TestUSBFirstHealthWhileClosing(t *testing.T) {
	a := newApp(nil)
	a.usb, a.grant = t.TempDir(), ""
	a.recovery = &recoveryNotice{Reason: "first"}
	first := func() bool {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", origin+"/v2/health", nil))
		return strings.Contains(w.Body.String(), `"first":true`)
	}
	if !first() {
		t.Fatal("first visit missing")
	}
	if call(a, "POST", "/v2/exit", a.display.rotate(), nil).Code != 204 || first() {
		t.Fatal("closing welcome still looks open")
	}
}

// pixel kindle status asks here. The Mac's desk and a recovery page say nothing.
func TestHealthTellsTheKindlesSyncState(t *testing.T) {
	a := liveApp(t)
	state := func() string {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "http://"+a.listenHost+"/v2/health", nil))
		var health struct{ SyncState string }
		if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
			t.Fatal(err)
		}
		return health.SyncState
	}
	if got := state(); got != "" {
		t.Fatal("told away from the Kindle", got)
	}
	a.usb = t.TempDir()
	if got := state(); got != "off" {
		t.Fatal("not paired:", got)
	}
	a.peerStatus = func() (string, int64) { return "pair", 0 }
	if got := state(); got != "pair" {
		t.Fatal("refused:", got)
	}
	// The same words as on the sync page, which knows what is not shared.
	a.peerStatus = func() (string, int64) { return "connected", 0 }
	a.timerHeld.Store(true)
	if got := state(); got != "timer" {
		t.Fatal("without the timer:", got)
	}
	a.recovery = &recoveryNotice{Reason: "both"}
	if got := state(); got != "" {
		t.Fatal("told from a recovery page", got)
	}
}
