package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTheDeskFollowsTheTimeZone(t *testing.T) {
	link, loc := zones.link, zones.loc
	defer func() { zones.link, zones.loc = link, loc }()
	path := filepath.Join(t.TempDir(), "localtime")
	at := time.Unix(1767225600, 0)
	for _, c := range [][2]string{{"Europe/Lisbon", "00:00"}, {"Asia/Tokyo", "09:00"}, {"Nowhere/Real", "09:00"}, {"America/New_York", "19:00"}} {
		os.Remove(path)
		if err := os.Symlink("/var/db/timezone/zoneinfo/"+c[0], path); err != nil {
			t.Fatal(err)
		}
		if got := at.In(zoneNow(path)).Format("15:04"); got != c[1] {
			t.Error(c[0], got)
		}
	}
	// A link that goes away for a moment changes nothing.
	os.Remove(path)
	if got := at.In(zoneNow(path)).Format("15:04"); got != "19:00" {
		t.Error("lost the zone", got)
	}
}
