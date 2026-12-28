package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type heldNote struct {
	Note  string
	Since time.Time
	Root  string `json:",omitempty"` // Original folder while unlinked or linked elsewhere.
	ID    string `json:",omitempty"`
}

type noteLink struct {
	Folder, Daily, Inbox, Format string
	IntoDaily                    bool
	Pins                         []string
	Base                         dailyBase
	Pending                      *dailyExport `json:",omitempty"`
	DailyWrite, InboxWrite       string
	Held                         map[string]heldNote `json:",omitempty"`
	Copies                       map[string]bool     `json:",omitempty"`
	Writes                       map[string]string   `json:",omitempty"` // own notes being replaced, with their next digest
	Weekly                       bool                `json:",omitempty"`
	WeeksFrom                    string              `json:",omitempty"` // the Monday before which weekly notes are left alone
	Days                         map[string]weekDay  `json:",omitempty"`
	Weeks                        map[string]string   `json:",omitempty"`
}

type noteRequest struct {
	Action, Folder, Daily, Inbox, Path string
	IntoDaily                          bool
}

func (l noteLink) dailyPath(now time.Time) string {
	if l.IntoDaily {
		return dailyName(l.Daily, now)
	}
	format := l.Format
	if format == "" {
		format = l.Daily
	}
	return "Pixel/" + dailyName(format, now)
}

// Check again on each visit. A link or a new date can change the target.
func (l noteLink) checkPaths(v markdownFolder, now time.Time) (string, string, error) {
	path := l.dailyPath(now)
	own, err := v.resolve(path, false)
	if err != nil {
		return "", "", err
	}
	inbox, err := v.resolve(l.Inbox, false)
	if err != nil {
		return "", "", err
	}
	if strings.EqualFold(own, inbox) {
		return "", "", errPath
	}
	if !l.IntoDaily {
		personal, err := v.resolve(dailyName(l.Daily, now), false)
		if err != nil && err != errCloud {
			return "", "", err
		}
		if !strings.HasPrefix(own, filepath.Join(string(v), "Pixel")+"/") ||
			strings.EqualFold(own, personal) || strings.EqualFold(inbox, personal) {
			return "", "", errPath
		}
	}
	return own, inbox, nil
}

func (a *app) updateNotes(f func(fields) error) error {
	_, err := a.update(func(raw json.RawMessage) (json.RawMessage, error) {
		var s fields
		if !deskDecode(raw, &s) {
			return nil, errSave
		}
		if err := f(s); err != nil {
			return nil, err
		}
		return encoded(s), nil
	})
	return err
}

func (a *app) runNotes() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		a.notes(noteRequest{Action: "status"})
		select {
		case <-a.done:
			return
		case <-ticker.C:
		}
	}
}

func (a *app) serveNotes(w http.ResponseWriter, r *http.Request) {
	body, ok := controlBody(w, r, 16<<10)
	if !ok {
		return
	}
	var q noteRequest
	if json.Unmarshal(body, &q) != nil {
		controlFail(w, 422, "Check the notes command.")
		return
	}
	status, err := a.notes(q)
	if err != nil {
		controlFail(w, 422, noteProblem(err))
		return
	}
	controlReply(w, status)
}

func noteProblem(err error) string {
	switch err {
	case errAgain, errMoved:
		return "The note changed. The desk will try again."
	case errEdit, errSave:
		return "Could not save the changes on the desk."
	}
	return err.Error()
}

// Status reads should not wait for a folder or a cloud file to respond.
func (a *app) withNotesStatus(reply map[string]any) map[string]any {
	if problem := a.notesProblem.Load(); problem != nil {
		reply["notesProblem"] = *problem
	}
	return reply
}

func noteWarning(intoDaily, swap bool) string {
	var warnings []string
	if intoDaily {
		warnings = append(warnings, "You could lose changes if another app saves your daily note at the same moment.")
	}
	if !swap {
		warnings = append(warnings, "You could lose changes if another app saves your inbox or another note of the desk at the same moment.")
	}
	return strings.Join(warnings, " ")
}

func (a *app) notes(q noteRequest) (map[string]any, error) {
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	if err := connectorAccess("notes"); err != nil {
		return nil, err
	}
	config := filepath.Join(a.dir, "notes.json")
	raw, err := readBounded(config, noteSettingsSize)
	var link noteLink
	if !os.IsNotExist(err) && (err != nil || json.Unmarshal(raw, &link) != nil) {
		return nil, errSave
	}
	switch q.Action {
	case "link":
		v, err := openFolder(q.Folder)
		if err != nil {
			return nil, err
		}
		pattern, format, err := dailyPattern(v, q.Daily)
		if err != nil {
			return nil, err
		}
		if err := checkDailyFormat(format); err != nil {
			return nil, err
		}
		if q.Inbox == "" {
			q.Inbox = "Inbox.md"
		}
		if string(v) != link.Folder {
			link = link.changeFolder(string(v))
		}
		if link.Daily != pattern || link.IntoDaily != q.IntoDaily || link.Format != format {
			link.Base = dailyBase{}
			link.Pending = nil
			link.DailyWrite = ""
		}
		if link.Inbox != q.Inbox {
			link.InboxWrite = ""
		}
		link.Daily, link.Inbox, link.Format, link.IntoDaily = pattern, q.Inbox, format, q.IntoDaily
		if _, _, err = link.checkPaths(v, deskNow()); err != nil && err != errCloud {
			return nil, err
		}
	case "unlink":
		link = link.changeFolder("")
	case "weekly":
		if link.Folder == "" {
			return nil, errors.New("Link a notes folder first.")
		}
		if q.Path != "on" && q.Path != "off" {
			return nil, errors.New("Choose on or off.")
		}
		if q.Path == "off" {
			link.Weekly, link.WeeksFrom, link.Days, link.Weeks = false, "", nil, nil
		} else if !link.Weekly {
			link.Weekly = true
			if err := link.startWeeks(markdownFolder(link.Folder), deskNow()); err != nil {
				return nil, err
			}
		}
	case "pin", "unpin":
		if link.Folder == "" {
			return nil, errors.New("Link a notes folder first.")
		}
		if filepath.IsAbs(q.Path) {
			root, err := filepath.EvalSymlinks(filepath.Dir(q.Path))
			if err != nil {
				return nil, errPath
			}
			q.Path, err = filepath.Rel(link.Folder, filepath.Join(root, filepath.Base(q.Path)))
			if err != nil {
				return nil, errPath
			}
		}
		if !markdownName(q.Path) {
			return nil, errPath
		}
		name := filepath.Clean(q.Path)
		index := slices.Index(link.Pins, name)
		if q.Action == "pin" && index < 0 {
			if len(link.Pins) >= 8 {
				return nil, errors.New("Unpin a note first. You can pin eight notes.")
			}
			n, err := markdownFolder(link.Folder).read(name, pinLimit)
			if err != nil {
				return nil, err
			}
			if !n.exists {
				return nil, errors.New("Choose an existing note.")
			}
			link.Pins = append(link.Pins, name)
		} else if q.Action == "unpin" && index >= 0 {
			link.Pins = slices.Delete(link.Pins, index, index+1)
		}
	case "dismiss":
		copies, _, err := link.checkNotices()
		if err != nil {
			return nil, err
		}
		for _, name := range copies {
			link.Copies[name] = true
		}
	case "status":
	default:
		return nil, errEdit
	}
	save := func() error {
		data := encoded(link)
		if len(data) > noteSettingsSize {
			return errSave
		}
		if bytes.Equal(data, raw) {
			return nil
		}
		if err := replaceFile(config, data); err != nil {
			return err
		}
		raw = data
		return nil
	}
	status := map[string]any{"linked": link.Folder != ""}
	if q.Action != "status" {
		if _, err := a.current(); err != nil {
			return nil, err
		}
		if err := save(); err != nil {
			return nil, err
		}
	}
	if link.Weekly {
		a.replaced.follow(link.Folder)
	} else {
		a.replaced.follow("")
	}
	var problems []string
	check := func(err error) {
		if err != nil {
			problems = append(problems, noteProblem(err))
		}
	}
	v := markdownFolder(link.Folder)
	if link.Folder == "" {
		if raw == nil {
			return status, nil
		}
		// Finish an unlink even if the helper exited after saving the
		// settings and before withdrawing the previews.
		r, err := a.current()
		if err != nil {
			return nil, err
		}
		var s fields
		deskDecode(r.State, &s)
		if s["pins"] != nil {
			if err := a.refreshPins(nil, "", nil); err != nil {
				return status, err
			}
		}
	} else {
		now := deskNow()
		path := link.dailyPath(now)
		if !link.IntoDaily {
			status["template"] = "![[Pixel/{{date:" + link.Format + "}}]]"
		}
		status["folder"], status["daily"], status["inbox"], status["pins"] = link.Folder, path, link.Inbox, link.Pins
		if link.Weekly {
			status["weekly"] = weekPath(mondayOf(now))
		}
		if err := writableFolder(link.Folder); err != nil {
			check(err)
		} else if daily, inbox, err := link.checkPaths(v, now); err != nil {
			check(err)
		} else {
			if warning := noteWarning(link.IntoDaily, inboxSwap(inbox)); warning != "" {
				status["warning"] = warning
			}
			check(link.checkCopies(v, daily, inbox))
			remember := func(path string, h heldNote) error {
				link.hold(path, h)
				return save()
			}
			dailyErr := a.daily(noteWriter{v, &link.DailyWrite, &a.dailyWait, remember, nil}, path, now.Format(time.DateOnly), &link, save)
			check(dailyErr)
			inboxErr := a.deliverCaptures(noteWriter{v, &link.InboxWrite, &a.inboxWait, remember, nil}, link.Inbox)
			if inboxErr == errNoteOpen {
				check(inboxErr)
			} else if inboxErr != nil {
				problems = append(problems, "The inbox could not be updated. "+noteProblem(inboxErr))
			}
			if a.ownWaits == nil {
				a.ownWaits = map[string]*noteWait{}
			}
			own := ownNotes{v, &link, daily, inbox, a.ownWaits, remember, save, nil}
			weekErr := a.weekly(own, now)
			if weekErr != nil {
				problems = append(problems, "The weekly note could not be updated. "+noteProblem(weekErr))
			}
			markErr := a.deliverHighlights(own)
			if markErr != nil {
				problems = append(problems, "Some highlights could not be saved. "+noteProblem(markErr))
			}
			if dailyErr == errRestore || inboxErr == errRestore || weekErr == errRestore || markErr == errRestore {
				check(link.checkCopies(v, daily, inbox))
			}
		}
		check(a.refreshPins(v, link.Folder, link.Pins))
	}
	check(link.checkHeld())
	copies, missing, err := link.checkNotices()
	check(err)
	check(save())
	if q.Action == "status" && len(missing) > 0 {
		slices.Sort(missing)
		status["unavailableCopies"] = missing
	}
	if len(copies) > 0 {
		slices.Sort(copies)
		problems = append(problems, "Check "+strings.Join(copies, ", ")+".")
	}
	if len(problems) > 0 {
		problem := strings.Join(problems, " ")
		a.notesProblem.Store(&problem)
		status["problem"] = problem
		if q.Action == "status" && len(copies) > 0 {
			status["problem"] = problem + " To hide this notice, run pixel notes dismiss."
		}
	} else {
		a.notesProblem.Store(nil)
	}
	return status, nil
}

// Remember complete writes on the Mac only. A leftover from an earlier
// version has a random number but no destination or content in its name.
type noteWriter struct {
	markdownFolder
	last     *string
	wait     *noteWait
	remember func(string, heldNote) error
	still    func() bool // asked last, just before the note is put in place
}

func (w noteWriter) unwanted() bool { return w.still != nil && !w.still() }

func (w noteWriter) replace(old noteFile, text string) error {
	if err := w.writeNote(old, text); err != nil {
		return err
	}
	*w.last = fingerprint([]byte(text))
	return nil
}

func inboxSwap(path string) bool {
	dir := filepath.Dir(path)
	for {
		if _, err := os.Stat(dir); !os.IsNotExist(err) || dir == filepath.Dir(dir) {
			return canSwap(dir)
		}
		dir = filepath.Dir(dir)
	}
}

// Save the destination before renaming the displaced file. An interrupted
// pass can also leave a held file for the directory scan to pick up.
func (l *noteLink) hold(path string, h heldNote) {
	if l.Held == nil {
		l.Held = make(map[string]heldNote)
	}
	if _, ok := l.Held[path]; !ok {
		if h.ID == "" && h.Root == "" {
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				h.ID = noteID(info)
			}
		}
		l.Held[path] = h
	}
}

// Recorded directories were already resolved. Stop at the first missing
// component or link, before looking up any file below it.
func recordedDir(dir string) error {
	path := "/"
	for _, part := range strings.Split(dir, "/") {
		if part == "" {
			continue
		}
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) || err == nil && info.Mode()&os.ModeSymlink != 0 {
			return os.ErrNotExist
		}
		if err != nil || !info.IsDir() {
			return errPath
		}
	}
	return nil
}

func (l noteLink) changeFolder(folder string) noteLink {
	// The weekly note is a choice for one folder, and so are the words in it.
	next := noteLink{Folder: folder}
	for name, dismissed := range l.Copies {
		next.notice(l.copyPath(name), dismissed)
	}
	var found map[string][]string
	for path, h := range l.Held {
		if h.Root == "" {
			h.Root = l.Folder
		}
		next.hold(path, h)
		dir := filepath.Dir(path)
		rel, err := filepath.Rel(h.Root, dir)
		if folder == "" || err != nil || !filepath.IsLocal(rel) || filepath.Dir(h.Note) != dir {
			continue
		}
		name := filepath.Base(path)
		// A copied folder changes the file's identity and late words change
		// its text. The random name in the same place is then enough.
		moved := []string{}
		exact := filepath.Join(folder, rel, name)
		match := h.match(exact)
		if match != heldNone {
			moved = append(moved, exact)
		}
		if match != heldSame {
			if found == nil {
				found = heldFiles(folder)
			}
			// Elsewhere, prefer the file itself to an older copy of it.
			candidates := found[name]
			i := slices.IndexFunc(candidates, func(p string) bool { return h.match(p) == heldSame })
			if i < 0 && match == heldNone {
				i = slices.IndexFunc(candidates, func(p string) bool { return h.match(p) == heldText })
			}
			if i >= 0 {
				moved = append(moved, candidates[i])
			}
		}
		for _, to := range moved {
			if to == path {
				continue
			}
			// If both folders still exist, finish checking both copies.
			if recordedDir(dir) == os.ErrNotExist {
				delete(next.Held, path)
			}
			next.hold(to, heldNote{Note: filepath.Join(filepath.Dir(to), filepath.Base(h.Note)), Since: h.Since})
		}
	}
	return next
}

func (l *noteLink) checkHeld() error {
	var problem error
	for path, h := range l.Held {
		dir, name := filepath.Dir(path), filepath.Base(path)
		match := noteTemp.FindStringSubmatch(name)
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Clean(h.Note) != h.Note ||
			filepath.Dir(h.Note) != dir || !markdownName(filepath.Base(h.Note)) ||
			match == nil || !strings.HasSuffix(name, ".held") || tempPrefix(h.Note) != ".pixel-"+match[1] {
			problem = errPath
			continue
		}
		if err := recordedDir(dir); err != nil {
			if err != os.ErrNotExist {
				problem = err
			}
			continue
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			delete(l.Held, path)
			continue
		}
		if err != nil || !info.Mode().IsRegular() || dataless(info) {
			problem = errRead
			continue
		}
		if !h.Since.IsZero() && time.Since(h.Since) < time.Minute {
			continue
		}
		// A stopped probe may have left its second hard link behind.
		check := path + ".check"
		if prior, err := os.Lstat(check); err == nil && os.SameFile(info, prior) {
			if err := os.Remove(check); err != nil {
				problem = errWritable
				continue
			}
		}
		// Probe before reading so a final save and close cannot race the read.
		if err := probeNote(path, check); err != nil {
			if err != errors.ErrUnsupported {
				continue
			}
			if h.Since.IsZero() {
				h.Since = time.Now()
				l.Held[path] = h
				continue
			}
		}
		copy, err := l.recoverTemp(path, match[1], match[2], []noteTarget{{path: h.Note}})
		if err != nil {
			problem = errWritable
			continue
		}
		if copy != "" {
			l.notice(copy, false)
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			delete(l.Held, path)
		}
	}
	return problem
}

func (l noteLink) copyPath(name string) string {
	if l.Folder != "" && filepath.IsLocal(name) {
		return filepath.Join(l.Folder, name)
	}
	return name
}

func (l *noteLink) notice(path string, dismissed bool) {
	if rel, err := filepath.Rel(l.Folder, path); err == nil && filepath.IsLocal(rel) {
		path = rel
	}
	if l.Copies == nil {
		l.Copies = map[string]bool{}
	}
	if _, ok := l.Copies[path]; !ok {
		l.Copies[path] = dismissed
	}
}

func (l *noteLink) checkNotices() (copies, missing []string, problem error) {
	for name, dismissed := range l.Copies {
		path := l.copyPath(name)
		if !filepath.IsAbs(path) || !otherCopy.MatchString(path) {
			delete(l.Copies, name)
			continue
		}
		if err := recordedDir(filepath.Dir(path)); err != nil {
			if err != os.ErrNotExist {
				problem = err
			} else if !dismissed && filepath.IsLocal(name) {
				missing = append(missing, name)
			}
			continue
		} else if _, err := os.Lstat(path); os.IsNotExist(err) {
			delete(l.Copies, name)
			continue
		}
		if !dismissed {
			copies = append(copies, name)
		}
	}
	return copies, missing, problem
}

func (l *noteLink) checkCopies(v markdownFolder, daily, inbox string) error {
	// The last pass may have stopped before midnight, even in another month.
	notes := []noteTarget{{inbox, l.InboxWrite}, {daily, l.DailyWrite}}
	if last, err := time.Parse(time.DateOnly, l.Base.Day); err == nil && l.Base.Day != deskToday() {
		if previous, err := v.resolve(l.dailyPath(last), false); err == nil && previous != daily {
			notes[1].last = ""
			notes = append(notes, noteTarget{previous, l.DailyWrite})
		}
	}
	for name, digest := range l.Writes {
		if path, err := v.resolve(name, false); err == nil {
			notes = append(notes, noteTarget{path, digest})
		}
	}
	targets := map[string][]noteTarget{}
	for _, target := range notes {
		dir := filepath.Dir(target.path)
		targets[dir] = append(targets[dir], target)
	}
	for dir, notes := range targets {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return errRead
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			name := entry.Name()
			path := filepath.Join(dir, name)
			if match := noteTemp.FindStringSubmatch(name); match != nil {
				if strings.HasSuffix(name, ".held.check") {
					continue // Only checkHeld can identify this link.
				}
				if strings.HasSuffix(name, ".held") {
					for _, note := range notes {
						if tempPrefix(note.path) == ".pixel-"+match[1] {
							l.hold(path, heldNote{Note: note.path})
						}
					}
					continue
				}
				path, err = l.recoverTemp(path, match[1], match[2], notes)
				if err != nil {
					return errWritable
				}
				if path == "" {
					continue
				}
			} else if !otherCopy.MatchString(name) {
				continue
			}
			stem := otherCopy.ReplaceAllString(path, "")
			for _, note := range notes {
				if stem != strings.TrimSuffix(note.path, filepath.Ext(note.path)) {
					continue
				}
				l.notice(path, false)
			}
		}
	}
	return nil
}
