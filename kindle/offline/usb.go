package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"kindle-desk/panel/internal/store"
)

var readerPeer = "/var/local/pixel-companion/peer.pem"
var restartDesk = errors.New("open the new desk")

const deskMarker = "Pixel Companion\n"

func freshDesk(root string) bool {
	path := filepath.Join(root, "pixel-desk.fresh")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(deskMarker)) {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && string(data) == deskMarker
}

func rememberDesk(root string) error {
	path := filepath.Join(root, "pixel-desk.used")
	if _, err := os.Lstat(path); err != nil {
		if err := exclusive(path, []byte(deskMarker)); err != nil {
			return err
		}
	}
	if freshDesk(root) {
		return os.Remove(filepath.Join(root, "pixel-desk.fresh"))
	}
	return nil
}

// A failed lookup is never evidence of an empty reader.
func present(path string) bool {
	_, err := os.Lstat(path)
	return !os.IsNotExist(err)
}

func bothDesks(root string) bool {
	return present(filepath.Join(root, "pixel-data", "desk")) && present(filepath.Join(root, "pixel-offline", "desk"))
}

func usbNotice(root, dir string) *recoveryNotice {
	if bothDesks(root) {
		return &recoveryNotice{Reason: "both"}
	}
	for _, path := range []string{dir, filepath.Join(root, "pixel-desk.used"), filepath.Join(root, "pixel-offline", "desk"), filepath.Join(root, "pixel-data", "desk")} {
		if present(path) {
			return &recoveryNotice{Reason: "lost"}
		}
	}
	// Unpairing keeps the copies saved before the first sync.
	copies, _ := filepath.Glob(filepath.Join(filepath.Dir(readerPeer), "before-*.json"))
	if (len(copies) > 0 || present(filepath.Join(root, "pixel-backups")) || present(readerPeer)) && !freshDesk(root) {
		return &recoveryNotice{Reason: "lost"}
	}
	return &recoveryNotice{Reason: "first"}
}

// Both the tile and the directly executable USB pilot can enroll a reader.
func markFirstPair() error {
	root := os.Getenv("PIXEL_USB")
	if readerTarget() {
		root = "/mnt/us"
	}
	if root == "" || freshDesk(root) || usbNotice(root, filepath.Join(root, "pixel-data", "desk")).Reason != "first" {
		return nil
	}
	path := filepath.Join(root, "pixel-desk.fresh")
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return exclusive(path, []byte(deskMarker))
}

func (a *app) hasPrevious() bool {
	return a.usb != "" && versionID.MatchString(os.Getenv("PIXEL_PREVIOUS"))
}

func (a *app) canUseNewer() bool {
	if a.recovery == nil || !a.hasPrevious() {
		return false
	}
	info, err := os.Lstat(filepath.Join(a.usb, "pixel-versions", "back"))
	return err == nil && info.Mode().IsRegular()
}

func (a *app) useNewer(w http.ResponseWriter, key string, body []byte) {
	if !a.canUseNewer() || len(body) != 0 || !a.display.accepts(key, false, time.Now()) {
		w.WriteHeader(403)
		return
	}
	if err := os.Remove(filepath.Join(a.usb, "pixel-versions", "back")); err != nil && !os.IsNotExist(err) {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(204)
}

// The original session stays read only. Restart the supervised helper so the
// ordinary display watchdog and sync start exactly as on any later launch.
func (a *app) startDesk(w http.ResponseWriter, key string, body []byte) {
	if a.usb == "" || a.recovery == nil || a.recovery.Reason != "first" || len(body) != 0 || !a.display.accepts(key, false, time.Now()) {
		w.WriteHeader(403)
		return
	}
	if usbNotice(a.usb, a.dir).Reason != "first" || os.MkdirAll(filepath.Dir(a.dir), 0700) != nil {
		w.WriteHeader(409)
		return
	}
	if _, err := store.Create(a.dir, newDesk(deskNow())); err != nil || rememberDesk(a.usb) != nil {
		w.WriteHeader(503)
		return
	}
	a.exiting.Store(true)
	a.restart = true
	w.WriteHeader(204)
	_ = http.NewResponseController(w).Flush()
	close(a.done)
}

type readerReport struct {
	Version  string `json:"version"`
	Firmware string `json:"firmware"`
	Paired   bool   `json:"paired"`
	Last     int64  `json:"lastSync"`
	Battery  int    `json:"battery"`
	Free     int64  `json:"free"`
	Error    string `json:"error"`
}

func reportError(state string) string {
	switch state {
	case "away", "pair", "clock", "copy", "update", "timer", "storage", "display", "lost":
		return state
	}
	return ""
}

// Keep only a time and a known category between launches. Never copy a log,
// a peer name, a system error or a desk field into the report.
func (a *app) recordStatus(state string, last int64) {
	if a.usb == "" {
		return
	}
	path := filepath.Join(a.usb, "pixel-versions", "status")
	r := readStatus(a.usb)
	if last > 0 {
		r.Last = last
	}
	if code := reportError(state); code != "" {
		r.Error = code
	} else if state == "connected" && r.Error == "away" {
		// Every sleep and restart leaves one of these. Once the two have met
		// again it explains nothing.
		r.Error = ""
	}
	_ = replaceFile(path, encoded(r))
}

func readStatus(root string) readerReport {
	var r readerReport
	if data, err := os.ReadFile(filepath.Join(root, "pixel-versions", "status")); err == nil {
		json.Unmarshal(data, &r)
	}
	return readerReport{Last: r.Last, Error: reportError(r.Error)}
}

func firmware(data []byte) string {
	match := regexp.MustCompile(`^Kindle ([0-9]+(?:\.[0-9]+){1,5})(?: |$|\n)`).FindSubmatch(data)
	if match == nil {
		return ""
	}
	return string(match[1])
}

func (a *app) report() readerReport {
	r := readStatus(a.usb)
	r.Version, r.Battery, r.Free = buildVersion, -1, -1
	if data, err := os.ReadFile("/etc/prettyversion.txt"); err == nil {
		r.Firmware = firmware(data)
	}
	_, err := os.Stat(readerPeer)
	r.Paired = err == nil
	if status := a.link().status; status != nil {
		state, last := status()
		r.Paired = true
		if last > 0 {
			r.Last = last
		}
		if code := reportError(state); code != "" {
			r.Error = code
		}
	}
	var stat syscall.Statfs_t
	if syscall.Statfs(a.usb, &stat) == nil {
		r.Free = int64(stat.Bavail) * int64(stat.Bsize)
	}
	if level, err := (reader{}).read(context.Background(), "battLevel"); err == nil {
		if n, err := strconv.Atoi(level); err == nil && n >= 0 && n <= 100 {
			r.Battery = n
		}
	}
	return r
}

var versionID = regexp.MustCompile("^[0-9a-f]{64}$")

func (a *app) usbAction(w http.ResponseWriter, action string) {
	if a.usb == "" {
		w.WriteHeader(403)
		return
	}
	if action == "back" {
		id := os.Getenv("PIXEL_PREVIOUS")
		if !versionID.MatchString(id) {
			w.WriteHeader(403)
			return
		}
		if replaceFile(filepath.Join(a.usb, "pixel-versions", "back"), []byte(id)) != nil {
			w.WriteHeader(503)
			return
		}
	} else {
		path := filepath.Join(a.usb, "Pixel-report.txt")
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			path = filepath.Join(a.usb, "Pixel-report-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".txt")
		}
		data, _ := json.MarshalIndent(a.report(), "", "  ")
		if exclusive(path, append(data, '\n')) != nil {
			w.WriteHeader(503)
			return
		}
	}
	w.WriteHeader(204)
}
