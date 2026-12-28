package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kindle-desk/panel/internal/panel"
)

// screenImage returns the visible size in Rect and the row length in bytes
// in Stride. Read only the first page, including its row padding.
func screenImage(sys, fb, usid string) (*image.Gray, error) {
	layout, err := panel.Read(sys, usid)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(fb)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pixels := make([]byte, layout.Stride*layout.Height)
	if _, err = io.ReadFull(f, pixels); err != nil {
		return nil, err
	}
	return &image.Gray{Pix: pixels, Stride: layout.Stride, Rect: image.Rect(0, 0, layout.Width, layout.Height)}, nil
}

func screenPNG(sys, fb string) ([]byte, error) {
	picture, err := screenImage(sys, fb, "/proc/usid")
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	err = png.Encode(&data, picture)
	return data.Bytes(), err
}

func (a *app) captureScreen(ctx context.Context) ([]byte, error) {
	allowed := func() bool {
		a.display.mu.Lock()
		visible := a.display.pipe != nil && time.Now().Before(a.display.until)
		a.display.mu.Unlock()
		if !visible {
			return false
		}
		d := reader{}
		power, err := d.read(ctx, "state")
		if err != nil || power != "active" {
			return false
		}
		app, err := d.read(ctx, "activeApp")
		return err == nil && app == "com.lab126.KPPMainApp"
	}
	if !readerTarget() || !allowed() {
		return nil, unsafeDisplay
	}
	data, err := screenPNG("/sys/class/graphics/fb0", "/dev/fb0")
	if err != nil || !allowed() {
		return nil, unsafeDisplay
	}
	return data, nil
}

// The sync poll may still be waiting. Use its pinned client without changing
// the round's timer negotiation or retrying an unconfirmed POST.
func (c *twin) sendScreen(ctx context.Context) bool {
	if !currentPolicy().Screenshots || c.status.apart() || !c.peer.usable() || !c.sending.CompareAndSwap(false, true) {
		return false
	}
	defer c.sending.Store(false)
	data, err := c.capture(ctx)
	if err != nil || c.status.apart() || !c.peer.usable() {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+macName+"/v2/sync/screen", bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "image/png")
	resp, err := c.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 204
}

func (h *hub) receiveScreen(w http.ResponseWriter, r *http.Request) {
	if !currentPolicy().Screenshots || h.status.apart() {
		w.WriteHeader(403)
		return
	}
	if !h.screenMu.TryLock() {
		w.WriteHeader(429)
		return
	}
	defer h.screenMu.Unlock()
	if r.Header.Get("Content-Type") != "image/png" || r.ContentLength > maxAsset {
		w.WriteHeader(422)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAsset))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || !panel.Supported(config.Width, config.Height) || config.ColorModel != color.GrayModel || data[24] != 8 {
		w.WriteHeader(422)
		return
	}
	src := bytes.NewReader(data)
	picture, err := png.Decode(src)
	if err != nil || src.Len() != 0 {
		w.WriteHeader(422)
		return
	}
	if !h.peer.usable() || h.status.apart() {
		w.WriteHeader(403)
		return
	}
	w.WriteHeader(h.saveScreen(picture, time.Now()))
}

// Reserve a slot before writing. Restarting the helper must not reset the
// rolling limit. Only these timestamps, never paths or pixels, live by the desk.
func (h *hub) saveScreen(picture image.Image, now time.Time) int {
	if !currentPolicy().Screenshots {
		return http.StatusForbidden
	}
	log := filepath.Join(h.a.dir, "screen-times.json")
	var times []time.Time
	data, err := readBounded(log, 4096)
	if !os.IsNotExist(err) && (err != nil || json.Unmarshal(data, &times) != nil) {
		return 503
	}
	recent := times[:0]
	for _, at := range times {
		if now.Sub(at) < 2*time.Second {
			return 429
		}
		if now.Sub(at) < time.Hour {
			recent = append(recent, at)
		}
	}
	if len(recent) >= 30 {
		return 429
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 503
	}
	dir := filepath.Join(home, "Pictures", "Quillperch")
	if os.MkdirAll(dir, 0700) != nil || !privateHome(dir) {
		return 503
	}
	path := filepath.Join(dir, now.Format("Kindle 2006-01-02 15.04.05.000000")+".png")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 503
	}
	if err = replaceFile(log, encoded(append(recent, now))); err == nil {
		if err = png.Encode(f, picture); err == nil {
			err = f.Sync()
		}
	}
	if f.Close() != nil || err != nil {
		os.Remove(path)
		return 503
	}
	return 204
}
