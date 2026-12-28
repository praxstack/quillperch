//go:build !darwin

package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// A restore can stop at any point between its two renames. The next helper
// finds one whole desk, and the other one stays under its own name.
func TestACutOffRestoreIsFinished(t *testing.T) {
	names := adoption{"Restored now", "Desk before now"}
	made := func(root, name, pet string) {
		t.Helper()
		if name == "" {
			return
		}
		raw := bytes.Replace(newDesk(time.Now()), []byte(`"pet":"cat"`), []byte(`"pet":"`+pet+`"`), 1)
		if _, err := store.Create(filepath.Join(root, name), raw); err != nil {
			t.Fatal(err)
		}
	}
	pet := func(root, name string) string {
		db, err := store.Open(filepath.Join(root, name))
		if err != nil {
			return "none"
		}
		_, after, _ := strings.Cut(string(db.View().Payload), `"pet":"`)
		pet, _, _ := strings.Cut(after, `"`)
		return pet
	}
	for _, c := range []struct{ name, old, copied, desk, before, left string }{
		{"before the first rename", "desk", names.Copy, "cat", "none", "owl"},
		{"between the two", names.Before, names.Copy, "owl", "cat", "none"},
		{"after both", names.Before, "desk", "owl", "cat", "none"},
		{"without the copy", names.Before, "", "cat", "none", "none"},
	} {
		root := privateRoot(t)
		made(root, c.old, "cat")
		made(root, c.copied, "owl")
		if err := replaceFile(filepath.Join(root, adoptNote), encoded(names)); err != nil {
			t.Fatal(err)
		}
		if err := finishAdoption(root); err != nil {
			t.Fatal(c.name, err)
		}
		if desk, before, left := pet(root, "desk"), pet(root, names.Before), pet(root, names.Copy); desk != c.desk || before != c.before || left != c.left {
			t.Error(c.name, desk, before, left)
		}
		if _, err := os.Lstat(filepath.Join(root, adoptNote)); !os.IsNotExist(err) {
			t.Error(c.name, "would run again")
		}
	}

	root := privateRoot(t)
	made(root, "desk", "cat")
	made(root, names.Copy, "owl")
	helper, err := holdData(root, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if alone, err := holdData(root, true, 100*time.Millisecond); err == nil {
		alone.Close()
		t.Fatal("changed the desk under a running helper")
	}
	helper.Close()
	if err := adopt(root, names); err != nil || pet(root, "desk") != "owl" || pet(root, names.Before) != "cat" {
		t.Fatal(err)
	}
	for _, bad := range []adoption{{"desk", names.Before}, {names.Copy, "../Desk before"}, {"Restored /x", names.Before}, {"Restored gone", "Desk before gone"}} {
		if adopt(root, bad) == nil || pet(root, "desk") != "owl" {
			t.Error("accepted", bad)
		}
	}
}

// slowBody stops in the middle, as a slow request does.
type slowBody struct {
	io.Reader
	at func()
}

func (s *slowBody) Read(p []byte) (int, error) {
	if s.at != nil {
		s.at()
		s.at = nil
	}
	return s.Reader.Read(p)
}

func TestAnEarlierPageCannotTakeTheDeskBack(t *testing.T) {
	a := liveApp(t)
	a.headless = true
	r := httptest.NewRequest("POST", "http://"+a.listenHost+"/v2/view", &slowBody{strings.NewReader(""), func() {
		a.mu.Lock()
		a.newCookie() // a newer page opened
		a.mu.Unlock()
	}})
	r.Header.Set("Origin", "http://"+a.listenHost)
	r.Header.Set("X-Pixel", "view")
	r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
	writer, w := a.write, httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 403 || a.write != writer {
		t.Fatal(w.Code, w.Body.String())
	}
}

// The one-time address of a page is no use to another account.
func TestThePageKnowsWhoAsks(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if user, ok := pageUser(conn.LocalAddr().String(), ln.Addr().String()); !ok || user != uint32(os.Getuid()) {
		t.Fatal(user, ok)
	}
	if notesHere { // Windows does not need to ask
		if _, ok := pageUser("127.0.0.1:1", ln.Addr().String()); ok {
			t.Fatal("knew a program that is not there")
		}
		a := liveApp(t)
		a.headless, a.grant, a.expires = true, "once", time.Now().Add(time.Minute)
		if w := call(a, "POST", "/v2/session", "open", []byte("once")); w.Code != 403 || a.grant != "once" {
			t.Fatal("let a stranger in", w.Code)
		}
	}
}

func TestManyHelpersFinishOneRestore(t *testing.T) {
	root, names := privateRoot(t), adoption{"Restored now", "Desk before now"}
	for _, name := range []string{names.Copy, names.Before} {
		if _, err := store.Create(filepath.Join(root, name), newDesk(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	if err := replaceFile(filepath.Join(root, adoptNote), encoded(names)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 8)
	for range cap(done) {
		go func() {
			lock, err := holdFinished(root, 10*time.Second)
			if err == nil {
				_, err = os.Lstat(filepath.Join(root, "desk"))
				defer lock.Close()
			}
			done <- err
		}()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

// A file that only has the name of the note must not keep a whole desk closed.
func TestAStrangeRestoreNoteIsSetAside(t *testing.T) {
	root := privateRoot(t)
	note := filepath.Join(root, adoptNote)
	if os.WriteFile(note, []byte("{}"), 0600) != nil || finishAdoption(root) == nil {
		t.Fatal("went on without a desk")
	}
	if err := os.Mkdir(filepath.Join(root, "desk"), 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := holdFinished(root, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
	if left, _ := filepath.Glob(filepath.Join(root, "damaged-restoring-*")); len(left) != 1 {
		t.Fatal("the file is gone")
	}
}

func TestLiveRequestsOfAnEarlierPageFail(t *testing.T) {
	for _, exit := range []bool{false, true} {
		a := liveApp(t)
		a.headless = true
		cookie, write := a.cookie, a.write
		r := httptest.NewRequest("POST", "http://"+a.listenHost+"/v2/connect", &slowBody{strings.NewReader(`{"action":"list"}`), func() {
			if exit {
				if w := call(a, "POST", "/v2/exit", a.display.rotate(), nil); w.Code != 204 {
					t.Error("exit", w.Code)
				}
			} else {
				a.newCookie()
			}
		}})
		r.Header.Set("Origin", "http://"+a.listenHost)
		r.Header.Set("X-Pixel", write)
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: cookie})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Error("exit", exit, w.Code)
		}
		if exit && (a.write == write || a.drafts.writer != "") {
			t.Error("the page that left can still write")
		}
	}
}
