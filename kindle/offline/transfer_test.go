package main

import (
	"bytes"
	"encoding/json"
	"kindle-desk/panel/internal/store"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPortableBackup(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "original")
	instant := time.Date(2026, 1, 4, 10, 0, 0, 0, time.UTC)
	raw := newDesk(instant)
	var obj map[string]any
	json.Unmarshal(raw, &obj)
	obj["history"] = map[string]int{"2026-01-03": 50}
	obj["journal"] = map[string]string{"2026-01-04": "private example"}
	obj["end"] = instant.UnixMilli() + 83001
	obj["tasks"] = []string{"first", "", "", ""}
	raw, _ = json.Marshal(obj)
	db, err := store.Create(dir, raw)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "backup.json")
	if err = exportDesk(dir, file, instant); err != nil {
		t.Fatal(err)
	}
	if exportDesk(dir, file, instant) == nil {
		t.Fatal("overwrote export")
	}
	summary, data, err := inspectDesk(file)
	if err != nil || summary.Priorities != 1 || summary.Entries != 1 || summary.Minutes != 50 || summary.Seconds != 84 {
		t.Fatal(summary, err)
	}
	view, _ := json.Marshal(summary)
	var metadata struct{ SavedMs int64 }
	if json.Unmarshal(view, &metadata) != nil || metadata.SavedMs != instant.UnixMilli() {
		t.Fatal("missing or inaccurate backup timestamp")
	}
	if bytes.Contains(view, []byte("private example")) {
		t.Fatal("private preview")
	}
	if restoreDesk(file, dir, summary.Digest) == nil {
		t.Fatal("overwrote original")
	}
	restored := filepath.Join(root, "restored")
	if err = restoreDesk(file, restored, summary.Digest); err != nil {
		t.Fatal(err)
	}
	check, err := store.Open(restored)
	if err != nil || !bytes.Equal(check.View().Payload, data) {
		t.Fatal(err)
	}
	if !bytes.Equal(db.View().Payload, raw) {
		t.Fatal("source changed")
	}
	if bytes.Contains(data, []byte(`"end":1`)) || !bytes.Contains(data, []byte(`"left":84`)) {
		t.Fatal("timer not paused")
	}
	orig, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, bytes.Replace(orig, []byte("first"), []byte("other"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = inspectDesk(file); err == nil {
		t.Fatal("corrupt backup")
	}
	if err = os.WriteFile(file, newDesk(instant), 0600); err != nil {
		t.Fatal(err)
	}
	if restoreDesk(file, filepath.Join(root, "changed"), summary.Digest) == nil {
		t.Fatal("changed after preview")
	}
}

func TestLegacyImport(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "legacy.json")
	data := newDesk(time.Now())
	data = append(data[:len(data)-1], []byte(`,"disconnectPending":true,"end":12345,"sun":{"time":["2026-02-01"],"sunrise":["2026-02-01T07:00"],"sunset":["2026-02-01T18:30"]}}`)...)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, v, err := inspectDesk(src)
	if err != nil || !p.Legacy || p.Seconds != 1500 || !p.Interrupted || bytes.Contains(v, []byte("disconnectPending")) || !bytes.Contains(v, []byte("sunrise")) {
		t.Fatal(p, err)
	}
	for _, bad := range []string{`,"cookie":"test"}`, `,"day":"2025-01-01"}`, `,"future":1}`, `,"format":"24"}`} {
		if err := os.WriteFile(src, append(bytes.Clone(data[:len(data)-1]), bad...), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := inspectDesk(src); err == nil {
			t.Fatal("invalid import")
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := inspectDesk(link); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestRestoreDoesNotCreateCredit(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		saved, end, left, want int64
	}{
		{"paused", 1000, 0, 83, 83},
		{"rounded", 1000, 84001, 1500, 84},
		{"expired", 1000, 999, 1500, 0},
		{"skew", 1000, 9999999, 1500, 1500},
		{"unknown", 0, 123456, 1500, 1500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, _ := json.Marshal(map[string]any{"duration": 25, "left": tc.left, "end": tc.end, "history": map[string]int{"2026-01-01": 50}, "count": 2})
			output, err := pausedCopy(input, tc.saved)
			var result struct {
				End, Left, Count int64
				History          map[string]int
			}
			if err != nil || json.Unmarshal(output, &result) != nil || result.End != 0 || result.Left != tc.want || result.Count != 2 || len(result.History) != 1 || result.History["2026-01-01"] != 50 {
				t.Fatal("changed credit or bad remainder", err)
			}
		})
	}
}

func TestCorrectFutureDateOnSeparateCopy(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "future.json")
	target := filepath.Join(root, "separate")
	today := time.Now()
	later := today.AddDate(0, 0, 3)
	var data map[string]any
	json.Unmarshal(newDesk(later), &data)
	data["history"] = map[string]int{later.Format("2006-01-02"): 25}
	data["done"] = []bool{true}
	data["count"] = 1
	data["lastTrustedMs"] = later.UnixMilli()
	data["clockHold"] = true
	original, _ := json.Marshal(data)
	if err := os.WriteFile(src, original, 0600); err != nil {
		t.Fatal(err)
	}
	p, _, err := inspectDesk(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := transfer("restore-current", target, src, p.Digest+":1900-01-01"); err == nil {
		t.Fatal("accepted stale target date")
	}
	if err := transfer("restore-current", target, src, p.Digest+":"+today.Format("2006-01-02")); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	var current map[string]any
	json.Unmarshal(db.View().Payload, &current)
	if current["day"] != today.Format("2006-01-02") || current["count"] != float64(0) || len(current["done"].([]any)) != 0 ||
		current["clockHold"] != nil || current["lastTrustedMs"] != nil || current["history"].(map[string]any)[later.Format("2006-01-02")] != float64(25) {
		t.Fatal("incorrect restored projection")
	}
	if unchanged, err := os.ReadFile(src); err != nil || !bytes.Equal(original, unchanged) {
		t.Fatal("source changed")
	}
}

func TestFolderExportBoundaries(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "desk")
	at := time.Now()
	if _, err := store.Create(dir, newDesk(at)); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	for _, inout := range [][2]string{{dir, dir}, {dir, alias}, {alias, root}} {
		file := filepath.Join(inout[1], "unsafe.json")
		if exportDesk(inout[0], file, at) == nil {
			t.Fatal("accepted ambiguous source or wrote inside the desk")
		}
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			t.Fatal("unexpected output")
		}
	}
}

func TestEmptyReaderCopy(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Reader Copy fixture")
	at := time.Date(2026, 12, 31, 23, 55, 0, 0, time.FixedZone("local", 19800))
	if err := emptyReaderCopy(target, at); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(target)
	if err != nil || !bytes.Equal(db.View().Payload, newDesk(at)) ||
		!validDesk(db.View().Payload) || !bytes.Contains(db.View().Payload, []byte("2026-12-31")) {
		t.Fatal("expected a verified, independent new desk", err)
	}
	sub := filepath.Join(target, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target, filepath.Join(root, "desk"), filepath.Join(sub, "Reader Copy nested"), filepath.Join(alias, "Reader Copy link")} {
		if emptyReaderCopy(path, at.Add(24*time.Hour)) == nil {
			t.Fatal("unsafe reader copy accepted")
		}
	}
	again, err := store.Open(target)
	if err != nil || !bytes.Equal(again.View().Payload, newDesk(at)) {
		t.Fatal("changed original")
	}
}
