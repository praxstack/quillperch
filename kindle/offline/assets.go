package main

import (
	"bytes"
	"errors"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"kindle-desk/panel/internal/panel"
	"kindle-desk/panel/internal/store"
)

const maxAsset = panel.MaxPicture
const maxAssetSide = panel.MaxHeight

// How long an unused picture stays. Long enough for a new upload to reach the
// desk and for a desk that was put away to come back.
const assetGrace = 30 * 24 * time.Hour

// assetMu keeps a pass from removing a picture that is being added again.
var assetMu sync.Mutex
var mentionedAsset = regexp.MustCompile("[0-9a-f]{64}")

var errAsset = errors.New("picture unavailable")

// A picture must be a small grayscale PNG. Decode it fully before storing, so
// neither device is ever asked to draw a file nobody has parsed.
func validAsset(data []byte) bool {
	if len(data) == 0 || len(data) > maxAsset {
		return false
	}
	c, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width < 1 || c.Height < 1 || c.Width > maxAssetSide || c.Height > maxAssetSide || c.ColorModel != color.GrayModel {
		return false
	}
	_, err = png.Decode(bytes.NewReader(data))
	return err == nil
}

func assetPath(dir, id string) string { return filepath.Join(dir, "assets", id+".png") }

func putAsset(dir string, data []byte) (string, error) {
	if dir == "" || !validAsset(data) {
		return "", errAsset
	}
	assetMu.Lock()
	defer assetMu.Unlock()
	id := fingerprint(data)
	if _, err := getAsset(dir, id); err == nil {
		// The desk may be about to name this picture again. Restart its grace
		// period, or save it afresh when that fails.
		now := time.Now()
		if os.Chtimes(assetPath(dir, id), now, now) == nil {
			return id, nil
		}
	}
	folder := filepath.Join(dir, "assets")
	if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
		return "", errAsset
	}
	f, err := os.CreateTemp(folder, ".new-")
	if err != nil {
		return "", errAsset
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", errAsset
	}
	if store.Rename(f.Name(), assetPath(dir, id)) != nil {
		return "", errAsset
	}
	return id, nil
}

func getAsset(dir, id string) ([]byte, error) {
	if dir == "" || !assetID.MatchString(id) {
		return nil, errAsset
	}
	f, err := os.OpenFile(assetPath(dir, id), os.O_RDONLY|noFollow|noWait, 0)
	if err != nil {
		return nil, errAsset
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errAsset
	}
	data, err := io.ReadAll(io.LimitReader(f, maxAsset+1))
	if err != nil || fingerprint(data) != id {
		return nil, errAsset
	}
	return data, nil
}

func listAssets(dir string) []string {
	entries, _ := os.ReadDir(filepath.Join(dir, "assets"))
	var ids []string
	for _, e := range entries {
		if id := strings.TrimSuffix(e.Name(), ".png"); id != e.Name() && assetID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// tidyAssets removes pictures that nothing has named for the grace period. A
// used picture gets a new file time on every pass, so the time of an unused one
// says when it was last needed.
//
// Any mention keeps a picture: both saved generations, an unfinished save, the
// sync records and the kept originals all lie in this folder. If one of them
// cannot be read, nothing is removed. No save can land during the pass, because
// saves need the same lock. A backup file holds its own copy of each picture.
func (a *app) tidyAssets(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil || a.recovery != nil || !a.recheck() {
		return
	}
	r, ok := readRecord(a.db.View())
	if !ok {
		return
	}
	used := map[string]bool{}
	for _, id := range pictures(r.State) {
		used[id] = true
	}
	files, err := os.ReadDir(a.dir)
	if err != nil {
		return
	}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		if !f.Type().IsRegular() {
			return
		}
		data, err := os.ReadFile(filepath.Join(a.dir, f.Name()))
		if err != nil {
			return
		}
		for _, id := range mentionedAsset.FindAllString(string(data), -1) {
			used[id] = true
		}
	}
	assetMu.Lock()
	defer assetMu.Unlock()
	for _, id := range listAssets(a.dir) {
		path := assetPath(a.dir, id)
		if used[id] {
			if os.Chtimes(path, now, now) != nil {
				return
			}
		} else if info, err := os.Lstat(path); err == nil && now.Sub(info.ModTime()) > assetGrace {
			os.Remove(path)
		}
	}
}

// keepTidy looks for pictures to remove now and once a day, and for old years
// to move every hour, and as soon as the other device is known to read them.
func (a *app) keepTidy() {
	var tidied time.Time
	for {
		if time.Since(tidied) >= 24*time.Hour {
			tidied = time.Now()
			a.tidyAssets(tidied)
		}
		_ = a.archiveOld()
		select {
		case <-a.done:
			return
		case <-a.leaving:
			return
		case <-a.tidyNow:
		case <-time.After(time.Hour):
		}
	}
}
