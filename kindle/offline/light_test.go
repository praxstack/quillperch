package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestLight(t *testing.T) {
	level, broken := 4, false
	calls := 0
	a := &app{}
	ask := func(value string) (int, string) {
		w := httptest.NewRecorder()
		a.serveLight(w, httptest.NewRequest("POST", "/v2/light", nil), value)
		return w.Code, w.Body.String()
	}
	if code, _ := ask(""); code != 404 {
		t.Fatal("a Mac has no such light", code)
	}
	a.light = func(_ context.Context, value string) (int, error) {
		calls++
		if broken {
			return 0, errors.New("no answer")
		}
		if value != "" {
			level, _ = strconv.Atoi(value)
		}
		return level, nil
	}
	for _, x := range [][2]string{{"", "4"}, {"0", "0"}, {"24", "24"}, {"", "24"}} {
		if code, body := ask(x[0]); code != 200 || body != `{"light":`+x[1]+"}\n" {
			t.Fatal(x, code, body)
		}
	}
	done := calls
	for _, bad := range []string{"25", "-1", "+3", "07", "4; reboot", "1.5", " 3"} {
		if code, _ := ask(bad); code != 400 || calls != done {
			t.Fatal(bad, code)
		}
	}
	broken = true
	if code, _ := ask("3"); code != 503 {
		t.Fatal(code)
	}
}
