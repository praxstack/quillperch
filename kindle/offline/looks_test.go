package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLooksEdits(t *testing.T) {
	id, q := strings.Repeat("a", 64), strings.Repeat("b", 32)
	run := func(raw []byte, ops ...string) ([]byte, bool) {
		var list []fields
		if !deskDecode([]byte("["+strings.Join(ops, ",")+"]"), &list) {
			t.Fatal("bad fixture")
		}
		return applyEdits(raw, list)
	}
	pref := func(name, value string) string {
		return fmt.Sprintf(`{"kind":"SetPreference","name":%q,"value":%q}`, name, value)
	}
	add := `{"kind":"AddWallpaper","value":{"id":"` + id + `","name":"Fuji"}}`
	quote := `{"kind":"AddQuote","value":{"id":"` + q + `","text":"Begin.","by":""}}`
	good, ok := run(newDesk(time.Now()), add, add, quote, pref("view", "photo"), pref("wallpaper", id), pref("quotePick", q))
	if !ok {
		t.Fatal("valid looks rejected")
	}
	if _, ok = run(good, `{"kind":"RemoveWallpaper","name":"`+id+`"}`, `{"kind":"RemoveQuote","name":"`+q+`"}`); !ok {
		t.Fatal("removal rejected")
	}
	for _, bad := range []string{
		pref("view", "neon"), pref("wallpaper", "../desk"), pref("wallpaper", "builtin:../x"), pref("quotePick", "x"),
		strings.Replace(add, "Fuji", "Other", 1),
		`{"kind":"RemoveWallpaper","name":"missing"}`,
		`{"kind":"AddQuote","value":{"id":"` + strings.Repeat("c", 32) + `","text":" ","by":""}}`,
	} {
		if _, ok := run(good, bad); ok {
			t.Error("accepted", bad)
		}
	}
}
