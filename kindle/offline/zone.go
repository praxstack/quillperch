package main

import (
	"os"
	"strings"
	"sync"
	"time"
)

// Go reads the device's time zone once. A Mac travels while the desk stays
// open, so follow the link macOS changes. Where there is no such link the zone
// found at the start stands.
var zones = struct {
	sync.Mutex
	link string
	loc  *time.Location
}{link: zoneLink("/etc/localtime"), loc: time.Local}

func zoneLink(path string) string {
	link, _ := os.Readlink(path)
	return link
}

func deskZone() *time.Location { return zoneNow("/etc/localtime") }

func zoneNow(path string) *time.Location {
	zones.Lock()
	defer zones.Unlock()
	if link := zoneLink(path); link != zones.link {
		if _, name, ok := strings.Cut(link, "zoneinfo/"); ok {
			if loc, err := time.LoadLocation(name); err == nil {
				zones.link, zones.loc = link, loc
			}
		}
	}
	return zones.loc
}
