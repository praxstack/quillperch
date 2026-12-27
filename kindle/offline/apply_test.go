package main

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

func liveApp(t *testing.T) *app {
	dir := filepath.Join(t.TempDir(), "desk")
	db, err := store.Create(dir, newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	a.dir, a.grant = dir, ""
	return a
}

func call(a *app, method, path, key string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+a.listenHost+path, bytes.NewReader(body))
	r.Header.Set("Origin", "http://"+a.listenHost)
	r.Header.Set("X-Pixel", key)
	r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

func TestCalendarChangeReachesTheOpenPage(t *testing.T) {
	a := liveApp(t)
	got := make(chan string)
	go func() { got <- call(a, "POST", "/v2/changes", a.write, []byte("1  0")).Body.String() }()
	select {
	case body := <-got:
		t.Fatal("answered without news", body)
	case <-time.After(100 * time.Millisecond):
	}
	a.calendars.Add(1)
	a.announce()
	select {
	case body := <-got:
		if !strings.Contains(body, `"agenda":"1"`) {
			t.Fatal(body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("page was not told")
	}
}

func TestOutsideEditReachesTheOpenPage(t *testing.T) {
	a := liveApp(t)
	got := make(chan string)
	go func() { got <- call(a, "POST", "/v2/changes", a.write, []byte("1")).Body.String() }()
	rev, err := a.apply([]fields{{"kind": encoded("SetPreference"), "name": encoded("pet"), "value": encoded("owl")}})
	if err != nil || rev != 2 {
		t.Fatal(rev, err)
	}
	select {
	case body := <-got:
		if !strings.Contains(body, `"2"`) {
			t.Fatal(body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("page was not told")
	}
	if w := call(a, "POST", "/v2/refresh", a.write, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"sequence":"1"`) || !strings.Contains(w.Body.String(), `"owl"`) {
		t.Fatal(w.Code, w.Body)
	}
	// The record must stay readable, and the page continues from the next number.
	if w := submit(a, example(1, 1, "cat")); w.Code != 409 {
		t.Fatal("stale edit accepted", w.Code)
	}
	if w := submit(a, example(2, 2, "cat")); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err = store.Open(a.dir); err != nil {
		t.Fatal(err)
	}
	if call(a, "POST", "/v2/changes", "wrong", []byte("1")).Code != 403 {
		t.Fatal("listener without the write token")
	}
}

func TestPictures(t *testing.T) {
	a := liveApp(t)
	var good, colour bytes.Buffer
	png.Encode(&good, image.NewGray(image.Rect(0, 0, 600, 800)))
	png.Encode(&colour, image.NewRGBA(image.Rect(0, 0, 60, 80)))
	w := call(a, "POST", "/v2/asset", a.write, good.Bytes())
	id := fingerprint(good.Bytes())
	if w.Code != 200 || !strings.Contains(w.Body.String(), id) || len(listAssets(a.dir)) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call(a, "GET", "/v2/asset/"+id, "", nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), good.Bytes()) {
		t.Fatal(w.Code)
	}
	for _, bad := range [][]byte{nil, []byte("<svg/>"), colour.Bytes(), good.Bytes()[:200]} {
		if call(a, "POST", "/v2/asset", a.write, bad).Code != 422 {
			t.Error("bad picture accepted")
		}
	}
	os.WriteFile(assetPath(a.dir, id), []byte("damaged"), 0600)
	for _, name := range []string{id, "../state.A", strings.Repeat("f", 64)} {
		if call(a, "GET", "/v2/asset/"+name, "", nil).Code == 200 {
			t.Error("served", name)
		}
	}
}

func TestUnusedPictures(t *testing.T) {
	a := liveApp(t)
	put := func(width int) string {
		var b bytes.Buffer
		png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 8)))
		id, err := putAsset(a.dir, b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	row := func(id string) fields {
		return fields{"kind": encoded("AddWallpaper"), "value": encoded(map[string]string{"id": id, "name": "Picture"})}
	}
	edit := func(op fields) {
		if _, err := a.apply([]fields{op}); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(id string) bool { _, err := getAsset(a.dir, id); return err == nil }
	now := time.Now()
	later := func(days int) time.Time { return now.AddDate(0, 0, days) }
	used, removed, refused, noted := put(1), put(2), put(3), put(4)
	edit(row(used))
	edit(row(removed))
	os.WriteFile(filepath.Join(a.dir, "kept-a-b.json"), []byte(`["`+noted+`"]`), 0600)
	a.tidyAssets(later(40)) // no pass ran for a while, so nothing vouched for refused
	if !kept(used) || !kept(removed) || !kept(noted) || kept(refused) {
		t.Fatal("first pass")
	}
	// The other saved generation still names the picture after one edit.
	edit(fields{"kind": encoded("RemoveWallpaper"), "name": encoded(removed)})
	a.tidyAssets(later(80))
	if !kept(removed) {
		t.Fatal("removed a picture an older generation names")
	}
	for _, pet := range []string{"owl", "rabbit"} {
		edit(fields{"kind": encoded("SetPreference"), "name": encoded("pet"), "value": encoded(pet)})
	}
	a.tidyAssets(later(109))
	if !kept(removed) {
		t.Fatal("no grace period")
	}
	// Adding the same picture again restarts its grace period.
	os.Chtimes(assetPath(a.dir, removed), now, now.AddDate(0, 0, -31))
	put(2)
	a.tidyAssets(now)
	if !kept(removed) {
		t.Fatal("lost a picture that was just added again")
	}
	os.Chtimes(assetPath(a.dir, removed), now, now.AddDate(0, 0, -31))
	os.Chmod(filepath.Join(a.dir, "kept-a-b.json"), 0)
	a.tidyAssets(now)
	if !kept(removed) {
		t.Fatal("removed a picture without reading every record")
	}
	os.Chmod(filepath.Join(a.dir, "kept-a-b.json"), 0600)
	a.tidyAssets(now)
	if kept(removed) || !kept(used) || !kept(noted) {
		t.Fatal("last pass")
	}
}
