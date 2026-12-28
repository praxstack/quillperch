package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"
)

// The desk that syncs holds no archived days, so the year files travel beside
// it, as pictures do. The reader compares both sides after a round and joins
// each year that differs, on the Mac first and then here. Joining only adds, so
// a round that is cut off loses nothing and the next one goes on.
const yearWait = 2 * time.Minute

// yearSums names the content of each year that can be read.
type yearSums map[string]string

// digest is empty for a desk without old years.
func (y yearSums) digest() string {
	if len(y) == 0 {
		return ""
	}
	return fingerprint(encoded(y))
}

// yearCache saves reading megabytes again for every round.
type yearCache struct {
	sync.Mutex
	known map[string]knownYear
}

type knownYear struct {
	file os.FileInfo
	sum  string
}

func (a *app) yearSums() yearSums {
	a.years.Lock()
	defer a.years.Unlock()
	years, _ := archivedYears(a.dir)
	sums, known := yearSums{}, map[string]knownYear{}
	for _, year := range years {
		info, err := os.Stat(yearPath(a.dir, year))
		if err != nil {
			continue
		}
		old, ok := a.years.known[year]
		if !ok || !os.SameFile(old.file, info) || old.file.Size() != info.Size() || !old.file.ModTime().Equal(info.ModTime()) {
			old = knownYear{file: info}
			// A damaged year has no sum, so the other device sends its copy.
			if days, err := loadYear(a.dir, year); err == nil {
				old.sum = fingerprint(encoded(days))
			}
		}
		known[year] = old
		if old.sum != "" {
			sums[year] = old.sum
		}
	}
	a.years.known = known
	return sums
}

// addYear joins days to a year file, in turn with edits, archiving and backups,
// and returns what the file holds then.
func (a *app) addYear(year string, days oldYear) (oldYear, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil || a.recovery != nil {
		return oldYear{}, errSave
	}
	if len(days.Journal)+len(days.History) > 0 {
		if err := storeYears(a.dir, oldYears{year: days}); err != nil {
			return oldYear{}, err
		}
	}
	return loadYear(a.dir, year)
}

func (h *hub) listYears(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Write(encoded(h.a.yearSums()))
}

// joinYear takes the reader's days of one year and answers with those of both.
// A reader without that year sends an empty one.
func (h *hub) joinYear(w http.ResponseWriter, r *http.Request, year string) {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(yearWait))
	_ = controller.SetWriteDeadline(time.Now().Add(yearWait))
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxYear))
	if err != nil {
		w.WriteHeader(422)
		return
	}
	days, err := parseYear(year, raw)
	if err != nil {
		w.WriteHeader(422)
		return
	}
	both, err := h.a.addYear(year, days)
	if err != nil {
		w.WriteHeader(http.StatusInsufficientStorage)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(yearBytes(year, both))
}

// years makes the archives of both devices the same. A failure does not hold up
// the desk itself. It is tried again a minute later.
func (c *twin) years(ctx context.Context, theirs string) {
	own := c.a.yearSums()
	if own.digest() == theirs || !understands(c.knows, archiveFeature) || time.Now().Before(c.yearsAfter) {
		return
	}
	c.yearsAfter = time.Now().Add(time.Minute)
	raw, code, err := c.fetch(ctx, "GET", "/v2/sync/archive", nil, 1<<20)
	other := yearSums{}
	if err != nil || code != 200 || !deskDecode(raw, &other) {
		return
	}
	all := maps.Clone(own)
	maps.Copy(all, other)
	edited := c.a.changed()
	// The newest years come first.
	for _, year := range slices.Backward(slices.Sorted(maps.Keys(all))) {
		if own[year] == other[year] {
			continue
		}
		if !yearName.MatchString(year) || c.joinYear(ctx, year) != nil {
			return
		}
		select {
		case <-edited:
			c.yearsAfter = time.Time{}
			return // an edit goes first
		default:
		}
	}
}

func (c *twin) joinYear(ctx context.Context, year string) error {
	days, err := loadYear(c.a.dir, year)
	if err != nil {
		// Missing or damaged here. What the Mac has goes into a new file.
		days = oldYear{map[string]string{}, map[string]int64{}}
	}
	ctx, cancel := context.WithTimeout(ctx, yearWait)
	defer cancel()
	raw, code, err := c.fetch(ctx, "PUT", "/v2/sync/archive/"+year, yearBytes(year, days), maxYear)
	if err != nil {
		return err
	}
	if code != 200 {
		return errPeer
	}
	if days, err = parseYear(year, raw); err != nil {
		return err
	}
	_, err = c.a.addYear(year, days)
	return err
}
