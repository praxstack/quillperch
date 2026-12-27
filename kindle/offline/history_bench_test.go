package main

import (
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// Only today's four tasks survive rollover. Completed blocks accumulate as
// minutes by date and a session count for today.
func studyDesk(years, length int) []byte {
	end := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	var s fields
	deskDecode(newDesk(end), &s)
	notes, minutes := map[string]string{}, map[string]int{}
	line := strings.Repeat("Review probability and practise recall. ", 40)
	for d := end.AddDate(-years, 0, 1); !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		notes[key] = line[:length]
		minutes[key] = 6 * 25
	}
	s["journal"], s["history"], s["count"] = encoded(notes), encoded(minutes), encoded(6)
	s["tasks"] = encoded([]string{"Read chapter six", "Work through examples", "Review missed questions", "Practise recall"})
	s["done"] = encoded([]bool{true, true, true, true})
	return encoded(s)
}

func TestFullDecadeExceedsEditLimit(t *testing.T) {
	raw := studyDesk(10, 1500)
	t.Logf("%d bytes, standalone validation %v", len(raw), validDesk(raw))
	if len(raw) <= 4<<20 {
		t.Fatal("expected more than 4 MiB")
	}
	if _, ok := applyEdits(raw, []fields{set("pet", "owl")}); ok {
		t.Fatal("oversized edit accepted")
	}
}

func BenchmarkStudyDesk(b *testing.B) {
	for _, years := range []int{1, 5, 10} {
		raw := studyDesk(years, 400)
		for _, job := range []string{"FirstView", "Save", "Checkpoint"} {
			b.Run(fmt.Sprintf("%dyr/%s", years, job), func(b *testing.B) {
				dir := filepath.Join(b.TempDir(), "desk")
				db, err := store.Create(dir, raw)
				if err != nil {
					b.Fatal(err)
				}
				a := newApp(db)
				a.dir = dir
				if _, err := a.drafts.open(a.dir, a.write); err != nil {
					b.Fatal(err)
				}
				// Measure an existing desk with a command receipt on disk.
				if w := submit(a, example(1, 1, "owl")); w.Code != 200 {
					b.Fatal(w.Code)
				}
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if job == "Checkpoint" {
						w := httptest.NewRecorder()
						data := fmt.Sprintf(`{"task0":{"day":"2026-12-23","value":"Review chapter %d"}}`, i)
						a.drafts.save(w, a.write, decimal(uint64(i+1)), []byte(data))
						if w.Code != 204 {
							b.Fatal(w.Code)
						}
					} else if job == "FirstView" {
						w := httptest.NewRecorder()
						a.view(w)
						if w.Code != 200 {
							b.Fatal(w.Code)
						}
					} else {
						body := fmt.Sprintf(`{"id":"0123456789abcdef0123456789abcdef:%d","seq":"%d","baseRevision":"%d","kind":"Commit","args":[{"kind":"SaveDraft","name":"task0","value":{"day":"2026-12-23","value":"Review chapter %d"}}]}`, i+2, i+2, i+2, i)
						if w := submit(a, body); w.Code != 200 {
							b.Fatal(w.Code)
						}
					}
				}
				b.ReportMetric(float64(len(raw)), "bytes/desk")
			})
		}
	}
}
