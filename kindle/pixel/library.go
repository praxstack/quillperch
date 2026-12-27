package main

import (
	_ "embed"
	"encoding/json"
	"regexp"
)

// The built-in quotes and wallpapers live in the page. build.py fills this file
// from quotes.js and wallpapers.js, so the tool and the desk agree. The copy in
// the source tree stays empty. docs/CLI.md describes the format.
//
//go:embed library.json
var libraryFile []byte

type library struct {
	Quotes     []quote     `json:"quotes"`
	Wallpapers []wallpaper `json:"wallpapers"`
}

var libraryQuoteID = regexp.MustCompile("^[a-z]{2,12}-[0-9]{1,3}$")
var libraryWallpaperID = regexp.MustCompile("^builtin:[a-z][a-z0-9-]{0,31}$")

func parseLibrary(data []byte) (library, bool) {
	var l library
	if json.Unmarshal(data, &l) != nil {
		return library{}, false
	}
	seen := map[string]bool{}
	for _, q := range l.Quotes {
		if !libraryQuoteID.MatchString(q.ID) || q.Text == "" || seen[q.ID] {
			return library{}, false
		}
		seen[q.ID] = true
	}
	for _, w := range l.Wallpapers {
		if !libraryWallpaperID.MatchString(w.ID) || seen[w.ID] {
			return library{}, false
		}
		seen[w.ID] = true
	}
	return l, true
}

var builtin, _ = parseLibrary(libraryFile)
