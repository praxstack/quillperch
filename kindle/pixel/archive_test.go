package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArchive(t *testing.T) {
	f := open(t, map[string]any{"archived": "2020-12-31"})
	if years := f.ok("archive", "list")["years"].([]any); len(years) != 0 {
		t.Fatal(years)
	}
	record := `{"journal":{"2020-03-04":"Read chapter six"},"history":{"2020-03-04":50,"2020-03-05":25}}`
	sum := sha256.Sum256([]byte(record))
	folder := filepath.Join(f.dir, "desk", "archive")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "2020.json")
	if err := os.WriteFile(file, []byte(`{"year":"2020","record":`+record+`,"checksum":"`+hex.EncodeToString(sum[:])+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"archive list":         "2020",
		"archive show 2020":    "2020-03-04  50 min\n      Read chapter six\n2020-03-05  25 min",
		"note show 2020-03-04": "Read chapter six",
		"note show 2020-03-05": "No note for 2020-03-05.",
		"note show 2019-03-05": "No note for 2019-03-05.",
	} {
		var out, bad bytes.Buffer
		x := &tool{now: time.Now, out: &out}
		if code := x.main(append([]string{"--socket", f.socket}, strings.Fields(args)...), &bad); code != 0 || strings.TrimSpace(out.String()) != want {
			t.Errorf("%s: %d %q %s", args, code, out.String(), bad.String())
		}
	}
	f.fails(exitRefused, "archive", "show", "2019")
	f.fails(exitUsage, "archive", "show", "20")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	f.fails(exitRefused, "archive", "show", "2020")
	f.fails(exitRefused, "note", "show", "2020-03-04")
}
