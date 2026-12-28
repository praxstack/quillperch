package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// noise makes a grayscale picture that hardly compresses.
func noise(t *testing.T, seed uint64, width, height int) []byte {
	t.Helper()
	random := rand.New(rand.NewPCG(seed, 1))
	picture := image.NewGray(image.Rect(0, 0, width, height))
	for i := range picture.Pix {
		picture.Pix[i] = uint8(random.Uint32())
	}
	picture.SetGray(0, 0, color.Gray{Y: 1})
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func picturedDesk(t *testing.T, at time.Time, ids ...string) []byte {
	t.Helper()
	var m map[string]any
	json.Unmarshal(newDesk(at), &m)
	rows := []map[string]string{}
	for _, id := range ids {
		rows = append(rows, map[string]string{"id": id, "name": "Mine"})
	}
	m["wallpapers"], m["wallpaper"] = rows, ids[0]
	raw, _ := json.Marshal(m)
	if !validDesk(raw) {
		t.Fatal("invalid synthetic desk")
	}
	return raw
}

func TestBackupCarriesPictures(t *testing.T) {
	root, at := t.TempDir(), time.Now()
	dir, file := filepath.Join(root, "desk"), filepath.Join(root, "backup.json")
	// The limit: every slot filled with a picture close to the largest size.
	var all [][]byte
	var ids []string
	for i := range maxWallpapers {
		data := noise(t, uint64(i), 1500, 1500)
		if len(data) < maxAsset*9/10 || !validAsset(data) {
			t.Fatal("unsuitable picture", len(data))
		}
		all, ids = append(all, data), append(ids, fingerprint(data))
	}
	if _, err := store.Create(dir, picturedDesk(t, at, ids...)); err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if id, err := putAsset(dir, all[i]); err != nil || id != ids[i] {
			t.Fatal(err)
		}
	}
	if err := exportDesk(dir, file, at); err != nil {
		t.Fatal(err)
	}
	p, _, err := inspectDesk(file)
	if err != nil || p.Pictures != maxWallpapers || p.MissingPictures != 0 {
		t.Fatal(p, err)
	}
	// The original desk and its pictures are gone, as on another Mac.
	if err = os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Restored", "Reader Copy one"} {
		target := filepath.Join(root, name)
		if err = restoreDesk(file, target, p.Digest); err != nil {
			t.Fatal(err)
		}
		for i, id := range ids {
			if data, err := getAsset(target, id); err != nil || !bytes.Equal(data, all[i]) {
				t.Fatal("picture lost", name, i, err)
			}
		}
	}
	again := filepath.Join(root, "again.json")
	if err = exportDesk(filepath.Join(root, "Reader Copy one"), again, at); err != nil {
		t.Fatal(err)
	}
	if p, _, err = inspectDesk(again); err != nil || p.Pictures != maxWallpapers {
		t.Fatal(p, err)
	}
}

func TestBackupPictureChecks(t *testing.T) {
	root, at := t.TempDir(), time.Now()
	dir := filepath.Join(root, "desk")
	held, missing, stray := noise(t, 1, 60, 80), noise(t, 2, 60, 80), noise(t, 3, 60, 80)
	state := picturedDesk(t, at, fingerprint(held), fingerprint(missing))
	if _, err := store.Create(dir, state); err != nil {
		t.Fatal(err)
	}
	if _, err := putAsset(dir, held); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "partial.json")
	if err := exportDesk(dir, file, at); err != nil {
		t.Fatal(err)
	}
	p, _, err := inspectDesk(file)
	if err != nil || p.Pictures != 1 || p.MissingPictures != 1 {
		t.Fatal("a missing picture must be counted", p, err)
	}

	// Earlier files, and those from a linked Mac, hold the desk alone.
	old, err := portableBytes(state, at)
	if err != nil || !bytes.Contains(old, []byte(`"pixel-companion/1"`)) || bytes.Contains(old, []byte(`"pictures"`)) {
		t.Fatal("the plain format changed", err)
	}
	plain := filepath.Join(root, "plain.json")
	os.WriteFile(plain, old, 0600)
	if p, _, err = inspectDesk(plain); err != nil || p.Pictures != 0 || p.MissingPictures != 2 {
		t.Fatal(p, err)
	}
	if err = restoreDesk(plain, filepath.Join(root, "from plain"), p.Digest); err != nil {
		t.Fatal(err)
	}

	// A valid checksum does not excuse a wrong, unlisted or unreadable picture.
	forge := func(format string, pictures map[string][]byte) []byte {
		record := transferRecord{format, at.UnixMilli(), state, pictures, nil, nil}
		body, _ := json.Marshal(record)
		data, _ := json.Marshal(portable{record, fingerprint(body)})
		return data
	}
	id := fingerprint(held)
	if _, _, err = inspectBytes(forge("pixel-companion/2", map[string][]byte{id: held})); err != nil {
		t.Fatal(err)
	}
	junk := []byte("not a picture")
	for name, data := range map[string][]byte{
		"swapped":    forge("pixel-companion/2", map[string][]byte{id: missing}),
		"unlisted":   forge("pixel-companion/2", map[string][]byte{fingerprint(stray): stray}),
		"unreadable": forge("pixel-companion/2", map[string][]byte{fingerprint(junk): junk}),
		"old format": forge("pixel-companion/1", map[string][]byte{id: held}),
		"empty":      forge("pixel-companion/2", nil),
	} {
		if _, _, err := inspectBytes(data); err == nil {
			t.Fatal("accepted", name)
		}
	}
	whole, _ := os.ReadFile(file)
	at64 := bytes.Index(whole, []byte(`"pictures"`)) + 200
	whole[at64] ^= 1
	if _, _, err = inspectBytes(whole); err == nil {
		t.Fatal("the checksum must cover the pictures")
	}
}

func TestBackupOutlivesCleanup(t *testing.T) {
	root, at := t.TempDir(), time.Now()
	dir, file := filepath.Join(root, "desk"), filepath.Join(root, "backup.json")
	data := noise(t, 4, 60, 80)
	id := fingerprint(data)
	db, err := store.Create(dir, picturedDesk(t, at, id))
	if err != nil {
		t.Fatal(err)
	}
	putAsset(dir, data)
	if err = exportDesk(dir, file, at); err != nil {
		t.Fatal(err)
	}
	// Both generations forget the picture, and an unused file ages out.
	for range 2 {
		if err = db.Commit(db.View().Generation, newDesk(at)); err != nil {
			t.Fatal(err)
		}
	}
	old := at.Add(-2 * assetGrace)
	os.Chtimes(assetPath(dir, id), old, old)
	(&app{dir: dir, db: db}).tidyAssets(at)
	if _, err = getAsset(dir, id); err == nil {
		t.Fatal("cleanup did not run")
	}
	p, _, _ := inspectDesk(file)
	target := filepath.Join(root, "restored")
	if err = restoreDesk(file, target, p.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err = getAsset(target, id); err != nil {
		t.Fatal("the backup lost its picture")
	}
}
