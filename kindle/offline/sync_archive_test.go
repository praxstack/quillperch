package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A device that joins later, or lost a file, gets the years the other one has.
func TestOldYearsReachTheOtherDevice(t *testing.T) {
	raw := agedDesk(t)
	for name, first := range map[string]func(*syncPair) (*app, *app){
		"from the computer": func(p *syncPair) (*app, *app) { return p.mac, p.reader },
		"from the Kindle":   func(p *syncPair) (*app, *app) { return p.reader, p.mac },
	} {
		t.Run(name, func(t *testing.T) {
			old, blank := raw, newDesk(time.Now())
			if name == "from the Kindle" {
				old, blank = blank, old
			}
			p := newSyncPair(t, old, blank)
			defer func() { p.stopHub() }()
			has, lacks := first(p)
			if err := has.archiveOld(); err != nil || boundary(t, has) == "" {
				t.Fatal(err)
			}
			p.meet()
			wantDays(t, has, pastDays(raw))
			wantDays(t, lacks, pastDays(raw))

			years, err := archivedYears(lacks.dir)
			if err != nil || len(years) < 2 {
				t.Fatal(years, err)
			}
			if os.Remove(yearPath(lacks.dir, years[0])) != nil || os.WriteFile(yearPath(lacks.dir, years[1]), []byte("{"), 0600) != nil {
				t.Fatal("no damage")
			}
			p.twin.yearsAfter = time.Time{}
			p.nudge()
			wantDays(t, lacks, pastDays(raw))
			if aside, _ := filepath.Glob(filepath.Join(lacks.dir, "archive", "damaged-*")); len(aside) != 1 {
				t.Fatal("the damaged file was not kept", aside)
			}
		})
	}
}

// nudge runs one round that has something to say.
func (p *syncPair) nudge() {
	p.t.Helper()
	edit(p.t, p.reader, set("pet", "rabbit"))
	if err := p.twin.round(context.Background()); err != nil {
		p.t.Fatal(err)
	}
}

// Words that only one device has for the same old day are kept on both, and
// equal archives send nothing again.
func TestOldYearsThatDifferAreJoined(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	defer func() { p.stopHub() }()
	day := func(words string) oldYears {
		y := oldYears{}
		y.year("2019-03-04").Journal["2019-03-04"] = words
		return y
	}
	if storeYears(p.mac.dir, day("Computer")) != nil || storeYears(p.reader.dir, day("Kindle")) != nil {
		t.Fatal("no archive")
	}
	p.meet()
	var held [2]oldYear
	for i, a := range []*app{p.mac, p.reader} {
		held[i], _ = loadYear(a.dir, "2019")
		words := held[i].Journal["2019-03-04"]
		if strings.Count(words, "Computer") != 1 || strings.Count(words, "Kindle") != 1 {
			t.Fatal(words)
		}
	}
	if !bytes.Equal(encoded(held[0]), encoded(held[1])) {
		t.Fatal("the devices keep different years", held)
	}
	before, _ := os.Stat(yearPath(p.reader.dir, "2019"))
	p.nudge()
	after, _ := os.Stat(yearPath(p.reader.dir, "2019"))
	if !os.SameFile(before, after) {
		t.Fatal("written again")
	}
}

// A list of years that cannot be read must stop a backup, not shorten it.
func TestAnUnreadableArchiveStopsABackup(t *testing.T) {
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), newDesk(time.Now()))
	if err := os.WriteFile(filepath.Join(a.dir, "archive"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(privateRoot(t), "a.json")
	if err := a.backUp(file); err == nil {
		t.Fatal("a backup without the old years was called good")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("left a short backup")
	}
}
