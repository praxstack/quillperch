package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kindle-desk/panel/internal/store"
)

// A restore without the Mac app gives a checked copy the place of the desk. Two
// folders change their names for that, and the power can go in between. So a
// note is written first, and the next helper finishes from it. Helpers share a
// lock on the folder, and a restore needs it alone, so none can start on a
// missing desk and make a blank one.
const adoptNote = ".restoring.json" // no backup of a person has such a name

type adoption struct{ Copy, Before string }

func (a adoption) valid() bool {
	plain := func(name, start string) bool {
		return strings.HasPrefix(name, start) && filepath.Base(name) == name && !strings.ContainsAny(name, `/\:`)
	}
	return plain(a.Copy, "Restored ") && plain(a.Before, "Desk before ")
}

// holdData locks the data folder. Closing the result, or the end of the
// process, releases it.
func holdData(root string, alone bool, patience time.Duration) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(root, "desk.lock"), os.O_RDWR|os.O_CREATE|noFollow|noWait, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errSave
	}
	for stop := time.Now().Add(patience); err == nil; time.Sleep(50 * time.Millisecond) {
		if err = lockFile(f, alone); err == nil {
			return f, nil
		}
		if errors.Is(err, errBusy) && time.Now().Before(stop) {
			err = nil
		}
	}
	return nil, errors.Join(err, f.Close())
}

// adopt puts the copy in the desk's place. The desk keeps the name before.
func adopt(root string, names adoption) error {
	if !headlessTarget() || !names.valid() {
		return store.ErrInvalid
	}
	lock, err := holdData(root, true, 10*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = finishAdoption(root); err != nil {
		return err
	}
	if _, err = store.Open(filepath.Join(root, names.Copy)); err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(root, names.Before)); !os.IsNotExist(err) {
		return store.ErrInvalid
	}
	if err = replaceFile(filepath.Join(root, adoptNote), encoded(names)); err != nil {
		return err
	}
	desk := filepath.Join(root, "desk")
	if err = store.Rename(desk, filepath.Join(root, names.Before)); err != nil && !os.IsNotExist(err) {
		return errors.Join(err, finishAdoption(root))
	}
	if err = finishAdoption(root); err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(root, names.Copy)); err == nil {
		return errSave // the desk from before came back
	}
	return nil
}

// holdFinished takes the lock that a helper keeps while it runs, with no restore
// left half done. Two helpers can start at once, so it looks again after each.
func holdFinished(root string, patience time.Duration) (*os.File, error) {
	for stop := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		lock, err := holdData(root, true, 0)
		if err == nil {
			if err = errors.Join(finishAdoption(root), lock.Close()); err != nil {
				return nil, err
			}
		}
		if lock, err = holdData(root, false, 0); err == nil {
			if _, err = os.Lstat(filepath.Join(root, adoptNote)); os.IsNotExist(err) {
				return lock, nil
			}
			lock.Close()
			err = errBusy
		}
		if !errors.Is(err, errBusy) || time.Now().After(stop) {
			return nil, err
		}
	}
}

// finishAdoption goes on where a restore stopped. The caller holds the lock
// alone. Without a desk the copy takes its place, or else the desk from before
// comes back. Where a desk is in place, there is nothing left to do.
func finishAdoption(root string) error {
	note := filepath.Join(root, adoptNote)
	raw, err := readBounded(note, 4096)
	if os.IsNotExist(err) {
		return nil
	}
	desk := filepath.Join(root, "desk")
	_, missing := os.Lstat(desk)
	var names adoption
	if err != nil || json.Unmarshal(raw, &names) != nil || !names.valid() {
		if missing == nil { // nothing is left to finish
			return store.Rename(note, filepath.Join(root, "damaged-restoring-"+secret()[:12]+".json"))
		}
		return errSave
	}
	if err = missing; os.IsNotExist(err) {
		if err = store.Rename(filepath.Join(root, names.Copy), desk); err != nil {
			err = store.Rename(filepath.Join(root, names.Before), desk)
		}
	}
	if err != nil {
		return err
	}
	if err = syncPath(root); err != nil {
		return err
	}
	if err = os.Remove(note); err != nil {
		return err
	}
	return syncPath(root)
}

func syncPath(folder string) error {
	d, err := os.Open(folder)
	if err != nil {
		return err
	}
	return errors.Join(syncFolder(d), d.Close())
}
