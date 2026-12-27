package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testScreen(t *testing.T) []byte {
	dir := t.TempDir()
	write := func(key, value string) {
		if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	settings := map[string]string{"virtual_size": "608,1600", "bits_per_pixel": "8", "stride": "608", "mode": "", "modes": "U:600x800p-0\n", "pan": "0,0"}
	for k, v := range settings {
		write(k, v)
	}
	settings["fb"] = strings.Repeat(strings.Repeat("x", 600)+"padding!", 800)
	write("fb", settings["fb"])
	read := func() ([]byte, error) { return screenPNG(dir, filepath.Join(dir, "fb")) }
	data, err := read()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"virtual_size": "608,799", "bits_per_pixel": "16", "stride": "600", "mode": "U:800x600p-0", "modes": "U:600x8000p-0", "pan": "0,800", "fb": "short"} {
		write(k, v)
		if _, err := read(); err == nil {
			t.Fatal("accepted", k, v)
		}
		write(k, settings[k])
	}
	return data
}

func TestSendDeskPicture(t *testing.T) {
	home := privateRoot(t)
	t.Setenv("HOME", home)
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	data := testScreen(t)
	p.twin.capture = func(context.Context) ([]byte, error) { return data, nil }
	p.reader.sendScreen = p.twin.sendScreen
	askPicture := func(a *app, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", origin+"/v2/peer", strings.NewReader("picture"))
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Pixel", key)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	if askPicture(p.mac, p.mac.write).Code != 403 || askPicture(p.reader, "bad").Code != 403 || askPicture(p.reader, p.reader.write).Code != 503 {
		t.Fatal("picture without authority or connection")
	}
	p.meet()
	p.twin.status.set("connected")
	upload := func(raw []byte, kind string) int {
		req, _ := http.NewRequest("POST", "https://"+macName+"/v2/sync/screen", bytes.NewReader(raw))
		req.Header.Set("Content-Type", kind)
		resp, err := p.twin.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	var small, rgb bytes.Buffer
	png.Encode(&small, image.NewGray(image.Rect(0, 0, 600, 799)))
	png.Encode(&rgb, image.NewRGBA(image.Rect(0, 0, 600, 800)))
	for _, bad := range [][]byte{small.Bytes(), rgb.Bytes(), data[:len(data)-2], append(bytes.Clone(data), 1), make([]byte, maxAsset+1)} {
		if upload(bad, "image/png") != 422 {
			t.Fatal("bad picture accepted")
		}
	}
	if upload(data, "text/plain") != 422 {
		t.Fatal("wrong format")
	}
	if w := askPicture(p.reader, p.reader.write); w.Code != 200 || !strings.Contains(w.Body.String(), `"sent":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := askPicture(p.reader, p.reader.write); w.Code != 503 || strings.Contains(w.Body.String(), "sent") {
		t.Fatal("early repeat confirmed")
	}
	dir := filepath.Join(home, "Pictures", "Quillperch")
	files, _ := filepath.Glob(filepath.Join(dir, "Kindle *.png"))
	if len(files) != 1 || !privateHome(dir) {
		t.Fatal(files)
	}
	info, err := os.Stat(files[0])
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	pic, err := png.Decode(bytes.NewReader(raw))
	if err != nil || !bytes.Equal(pic.(*image.Gray).Pix, bytes.Repeat([]byte("x"), 600*800)) {
		t.Fatal("visible pixels changed or padding leaked", err)
	}
	if forgetPeer(p.readerPeer.home) != nil || p.twin.sendScreen(context.Background()) {
		t.Fatal("sent after unpair")
	}
}

func TestPictureLimitsAndPrivateFolder(t *testing.T) {
	home := privateRoot(t)
	t.Setenv("HOME", home)
	h := &hub{a: &app{dir: privateRoot(t)}}
	pic := image.NewGray(image.Rect(0, 0, 600, 800))
	start := time.Now()
	dir := filepath.Join(home, "Pictures", "Quillperch")
	if os.MkdirAll(dir, 0700) != nil || os.Chmod(dir, 0755) != nil || h.saveScreen(pic, start) != 503 {
		t.Fatal("public directory")
	}
	if os.Remove(dir) != nil || os.Symlink(home, dir) != nil || h.saveScreen(pic, start) != 503 {
		t.Fatal("linked directory")
	}
	if os.Remove(dir) != nil {
		t.Fatal("fixture")
	}
	for i := 0; i < 30; i++ {
		at := start.Add(time.Duration(i) * 2 * time.Second)
		if h.saveScreen(pic, at) != 204 || h.saveScreen(pic, at.Add(1999*time.Millisecond)) != 429 {
			t.Fatal("two second limit", i)
		}
	}
	h = &hub{a: h.a}
	if h.saveScreen(pic, start.Add(time.Hour-time.Millisecond)) != 429 || h.saveScreen(pic, start.Add(time.Hour)) != 204 {
		t.Fatal("rolling hour")
	}
}
