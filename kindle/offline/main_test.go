package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

func TestAccessAndReplay(t *testing.T) {
	initial := newDesk(time.Now())
	if !validDesk(initial) {
		t.Fatal("invalid defaults")
	}
	db, err := store.Create(filepath.Join(t.TempDir(), "desk"), initial)
	if err != nil {
		t.Fatal(err)
	}
	app := newApp(db)
	var session *http.Cookie
	request := func(path, body, token, host, source string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", origin+path, bytes.NewBufferString(body))
		r.Host = host
		r.Header.Set("Origin", source)
		r.Header.Set("X-Pixel", token)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w
	}
	for _, p := range []string{"/v2/view", "/v2/save", "/v2/commands", "/v2/exit"} {
		if request(p, "", "view", host, origin).Code != 403 {
			t.Fatal(p)
		}
	}
	if request("/v2/session", app.grant, "open", host, "").Code != 403 {
		t.Fatal("missing origin")
	}
	if request("/v2/session", app.grant, "open", "other.invalid", origin).Code != 403 {
		t.Fatal("host")
	}
	grant := app.grant
	w := request("/v2/session", grant, "open", host, origin)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	session = w.Result().Cookies()[0]
	if !session.HttpOnly {
		t.Fatal("script visible cookie")
	}
	if request("/v2/session", grant, "open", host, origin).Code != 403 {
		t.Fatal("grant reused")
	}
	if request("/v2/view", "", "view", host, origin).Code != 200 {
		t.Fatal("reload")
	}
	save := func(body, token string) int { return request("/v2/commands", body, token, host, origin).Code }
	if save("{}", "view") != 403 {
		t.Fatal("no token")
	}
	if save("1\n{}", app.write) != 422 {
		t.Fatal("accepted invalid state")
	}
	changed := bytes.Replace(initial, []byte(`"cat"`), []byte(`"owl"`), 1)
	if bytes.Equal(initial, changed) {
		t.Fatal("fixture")
	}
	for i := 0; i < 2; i++ {
		if save(example(1, 1, "owl"), app.write) != 200 {
			t.Fatal("commit or replay")
		}
	}
	if db.View().Generation != 2 || save(example(1, 1, "cat"), app.write) != 409 {
		t.Fatal("lost update")
	}
	if request("/v2/save", "1\n"+string(changed), app.write, host, origin).Code != 413 || request("/v2/save", "1\n{}", app.write, host, origin).Code != 404 {
		t.Fatal("legacy writer still active")
	}
	var obj map[string]any
	if err := json.Unmarshal(changed, &obj); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"token", "history", "reviews", "tasks", "done", "journal", "day", "events", "duration", "extra", "theme"} {
		orig := obj[k]
		obj[k] = nil
		bad, _ := json.Marshal(obj)
		if validDesk(bad) {
			t.Fatal("invalid", k)
		}
		if orig == nil {
			delete(obj, k)
		} else {
			obj[k] = orig
		}
	}
}
