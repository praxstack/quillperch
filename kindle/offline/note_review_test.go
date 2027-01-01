package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDailyRecoverBody(t *testing.T) {
	for _, change := range []string{"relink", "format", "mode", "interrupted", "long"} {
		t.Run(change, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			edit(t, a, priority("Today"))
			q := noteRequest{Action: "link", Folder: root}
			notesCall(t, a, "link", root, true)
			path := filepath.Join(root, "Pixel", deskToday()+".md")
			original := readMD(t, path)
			switch change {
			case "format":
				q.Daily = "YYYYMMDD"
				path = filepath.Join(root, "Pixel", dailyName(q.Daily, deskNow()))
			case "mode":
				q.IntoDaily = true
				path = filepath.Join(root, deskToday()+".md")
			case "interrupted":
				config := filepath.Join(a.dir, "notes.json")
				var link noteLink
				if !deskDecode([]byte(readMD(t, config)), &link) {
					t.Fatal("missing link")
				}
				link.Base.Day = deskNow().AddDate(0, 0, -1).Format(time.DateOnly)
				writeMD(t, config, string(encoded(link)))
				q.Action = "status"
			default:
				notesCall(t, a, "unlink", "", true)
			}
			reflection := "My reflection"
			if change == "long" {
				reflection = strings.Repeat("🐈", 750)
			}
			body := "\nFocus: 47 min\n\nReflection\n" + reflection + "\n\nTomorrow\n- Study optics\n"
			changed := strings.Replace(original, dailyBody(noteState(t, a), deskToday()), body, 1)
			writeMD(t, path, strings.Replace(changed, "[ ] Today", "[x] File", 1))
			status, err := a.notes(q)
			if err != nil || status["problem"] != nil || readMD(t, path) != original {
				t.Fatal(status, err)
			}
			var got string
			var priorityKept bool
			for _, name := range a.keptNames() {
				items, err := a.readKept(name)
				if err != nil {
					t.Fatal(err)
				}
				for _, item := range items {
					if item.Day != deskToday() {
						t.Fatal(item)
					}
					if item.Kind == "note" {
						got += item.Text
					}
					if item.Kind == "priority" && item.Text == "File" {
						priorityKept = true
					}
				}
			}
			if got != body || !priorityKept {
				t.Fatal(got, priorityKept)
			}
		})
	}
}

func TestDailyNeedsFullDate(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	for _, format := range []string{"YYYY-MM", "dddd", "[Desk]", "YYYY-MM-dddd", "[YYYY]/MM-DD", "YYYY-[MM]-DD", "MM-DD"} {
		_, err := a.notes(noteRequest{Action: "link", Folder: root, Daily: format})
		if err == nil || !strings.Contains(err.Error(), "YYYY-MM-DD") {
			t.Errorf("%q: %v", format, err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, ".obsidian"), 0700); err != nil {
		t.Fatal(err)
	}
	writeMD(t, filepath.Join(root, dailySettings), `{"format":"YYYY-MM"}`)
	notesCall(t, a, "link", root, false)
}

func TestDailyOtherDayAfterRelink(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	path := filepath.Join(root, "Pixel", deskToday()+".md")
	original := readMD(t, path)
	if !strings.Contains(original, deskToday()) {
		t.Fatal(original)
	}
	yesterday := deskNow().AddDate(0, 0, -1).Format(time.DateOnly)
	stale := strings.Replace(strings.Replace(original, deskToday(), yesterday, 1), "[ ] ", "[x] Old", 1)
	notesCall(t, a, "unlink", "", true)
	writeMD(t, path, stale)
	if status := notesCall(t, a, "link", root, true); !strings.Contains(status, "problem") || readMD(t, path) != stale || len(a.keptNames()) != 0 {
		t.Fatal(status)
	}
}

func TestDailyMatchingEditImportsTick(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	edit(t, a, priority("Before"))
	notesCall(t, a, "link", root, true)
	path := filepath.Join(root, "Pixel", deskToday()+".md")
	edit(t, a, priority("After"))
	writeMD(t, path, strings.Replace(readMD(t, path), "[ ] Before", "[x] After", 1))
	notesCall(t, a, "status", "", true)
	tasks, done := tasksOf(noteState(t, a))
	if tasks[0] != "After" || !done[0] {
		t.Fatal(tasks, done)
	}
}

func TestNoteLeftovers(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	path := filepath.Join(root, "Inbox.md")
	edit(t, a, captureOp("a", "First"))
	notesCall(t, a, "link", root, true)
	old := readMD(t, path)
	writeMD(t, path, "Newer")
	writeMD(t, filepath.Join(root, ".pixel-123"), "Newer")
	writeMD(t, filepath.Join(root, ".pixel-124"), old)
	writeMD(t, filepath.Join(root, ".pixel-125"), "My saved version")
	writeMD(t, filepath.Join(root, ".pixel-personal"), "Private")
	writeMD(t, filepath.Join(root, "Inbox (other copy).md"), "Existing")
	copyName := "Inbox (other copy 2).md"
	for i := 0; i < 2; i++ {
		if status := notesCall(t, a, "status", "", true); !strings.Contains(status, copyName) {
			t.Fatal(status)
		}
	}
	for file, want := range map[string]string{copyName: "My saved version", "Inbox (other copy).md": "Existing", "Inbox.md": "Newer", ".pixel-personal": "Private"} {
		if got := readMD(t, filepath.Join(root, file)); got != want {
			t.Fatal(file, got)
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(root, ".pixel-[0-9]*")); len(matches) != 0 {
		t.Fatal(matches)
	}
	if err := os.Remove(filepath.Join(root, copyName)); err != nil {
		t.Fatal(err)
	}
	if status := notesCall(t, a, "status", "", true); strings.Contains(status, copyName) {
		t.Fatal(status)
	}
}

func TestNoteCopyIsSeparate(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	name := "Inbox (other copy).md"
	path := filepath.Join(root, name)
	writeMD(t, path, "Private")
	if err := os.Symlink(name, filepath.Join(root, "Alias.md")); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{name, "Alias.md"} {
		if _, err := a.notes(noteRequest{Action: "pin", Path: file}); err == nil {
			t.Error("pinned", file)
		}
		if _, err := a.notes(noteRequest{Action: "link", Folder: root, Inbox: file}); err == nil {
			t.Error("accepted inbox", file)
		}
	}
	if _, err := a.notes(noteRequest{Action: "link", Folder: root, Daily: "YYYY-MM-DD[ (other copy 2)]", IntoDaily: true}); err == nil {
		t.Error("accepted daily")
	}
	if readMD(t, path) != "Private" {
		t.Fatal("overwrote copy")
	}
}

func TestNoteChangedTime(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(string(v), "Inbox.md")
	writeMD(t, path, "old")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	n, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	if err = v.replace(n, "new"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.ModTime().After(past.Add(time.Minute)) {
		t.Fatal(info, err)
	}
}

func checkNoNoteTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".pixel-") {
			t.Error("left behind", entry.Name())
		}
	}
}

func TestNoteMissingInboxParents(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	status, err := a.notes(noteRequest{Action: "link", Folder: root, Inbox: "Missing/Also missing/Inbox.md"})
	if err != nil || (status["warning"] == nil) != canSwap(root) {
		t.Fatal(status, err)
	}
}

func TestNoteCreateExclusive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Inbox.md")
	writeMD(t, path, "Keep")
	if err := createNote(path, "New", 0600, nil); err != errAgain || readMD(t, path) != "Keep" {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "Next.md")
	if err := createNote(path, "New", 0600, func() bool { return true }); err != errDisconnected {
		t.Fatal(err)
	} else if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left a note nobody wants")
	}
	if err := createNote(path, "New", 0600, nil); err != nil || readMD(t, path) != "New" {
		t.Fatal(err)
	}
}

func TestNoteRecoverBeforeNextWrite(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	daily := filepath.Join(root, deskToday()+".md")
	writeMD(t, daily, "My page\n")
	notesMode(t, a, "link", root, true, true)
	inbox := filepath.Join(root, "Inbox.md")
	writeMD(t, inbox, "Newer")
	writeMD(t, filepath.Join(root, ".pixel-100"), readMD(t, daily))
	writeMD(t, filepath.Join(root, ".pixel-101"), "Newer")
	writeMD(t, filepath.Join(root, tempPrefix(daily)+fingerprint([]byte("Prepared"))+"-102"), "Prepared")
	writeMD(t, filepath.Join(root, tempPrefix(daily)+fingerprint([]byte("Prepared"))+"-103"), "Handwritten")
	edit(t, a, captureOp("b", "More"), priority("Updated"))
	notesCall(t, a, "status", "", true)
	status := passHeldMinute(t, a)
	checkNoNoteTemps(t, root)
	visible, _ := filepath.Glob(filepath.Join(root, "* (other copy*).md"))
	if len(visible) != 1 || filepath.Base(visible[0]) != deskToday()+" (other copy).md" || readMD(t, visible[0]) != "Handwritten" || !strings.Contains(status, filepath.Base(visible[0])) {
		t.Fatal(visible, status)
	}
}

func TestNoteFailedCreateCleanup(t *testing.T) {
	for _, change := range []string{"partial", "edited", "replaced"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "Inbox.md")
			writeMD(t, path, "part")
			own, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "edited":
				writeMD(t, path, "edited")
			case "replaced":
				tmp := filepath.Join(dir, "editor")
				writeMD(t, tmp, "part")
				if err := os.Rename(tmp, path); err != nil {
					t.Fatal(err)
				}
			}
			if err := removeIncomplete(path, own, "part"); err != nil {
				t.Fatal(err)
			}
			if change == "partial" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("incomplete file left behind", err)
				}
			} else if got := readMD(t, path); (change == "edited" && got != "edited") || (change == "replaced" && got != "part") {
				t.Fatal(got)
			}
		})
	}
}

func TestNoteRecoverAcrossMidnight(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	config := filepath.Join(a.dir, "notes.json")
	var l noteLink
	if !deskDecode([]byte(readMD(t, config)), &l) {
		t.Fatal("no settings")
	}
	l.Base.Day = deskNow().AddDate(0, 0, -1).Format(time.DateOnly)
	writeMD(t, config, string(encoded(l)))
	dir := filepath.Join(root, "Pixel")
	note := l.Base.Day + ".md"
	writeMD(t, filepath.Join(dir, tempPrefix(note)+fingerprint([]byte("Desk"))+"-1"), "Late words")
	name := l.Base.Day + " (other copy).md"
	for i := 0; i < 2; i++ {
		status := notesCall(t, a, "status", "", true)
		if !strings.Contains(status, name) || readMD(t, filepath.Join(dir, name)) != "Late words" {
			t.Fatal(status)
		}
	}
	checkNoNoteTemps(t, dir)
}

// Stop before or after publishing the file, without letting notes finish the pass.
type stoppedDaily struct {
	markdownFolder
	publish bool
}

func (v stoppedDaily) replace(old noteFile, text string) error {
	if v.publish {
		if err := v.markdownFolder.replace(old, text); err != nil {
			return err
		}
	}
	return errSave
}

func TestDailyStoppedExport(t *testing.T) {
	for _, step := range []string{"before replace", "after priority", "after reflection", "outside edit", "whole digest", "old record", "after save"} {
		t.Run(step, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			day := deskToday()
			edit(t, a, priority("First"))
			notesCall(t, a, "link", root, true)
			config := filepath.Join(a.dir, "notes.json")
			var link noteLink
			if !deskDecode([]byte(readMD(t, config)), &link) {
				t.Fatal("missing settings")
			}
			path := link.dailyPath(deskNow())
			reflection := func(text string) fields {
				return fields{"kind": encoded("SaveNote"), "name": encoded(day), "value": encoded(text)}
			}
			edit(t, a, priority("Middle"))
			if step != "after priority" {
				edit(t, a, reflection("Earlier reflection"))
			}
			if step == "after save" {
				notesCall(t, a, "status", "", true)
			} else {
				v := stoppedDaily{markdownFolder(link.Folder), step != "before replace"}
				save := func() error { return replaceFile(config, encoded(link)) }
				if err := a.daily(v, path, day, &link, save); err != errSave {
					t.Fatal(err)
				}
			}
			if step == "old record" {
				link.Pending.BlockDigest = ""
				writeMD(t, config, string(encoded(link)))
			}
			if step == "outside edit" || step == "whole digest" {
				file := filepath.Join(root, path)
				written := readMD(t, file)
				writeMD(t, file, "Before\n"+written+"\nAfter")
				if step == "whole digest" {
					notesCall(t, a, "status", "", true)
					if !deskDecode([]byte(readMD(t, config)), &link) || link.DailyWrite != fingerprint([]byte(written)) {
						t.Fatal("lost the complete export digest")
					}
				}
			}
			edit(t, a, priority("Latest"), reflection("New reflection"))
			for i := 0; i < 2; i++ {
				status := notesCall(t, a, "status", "", true)
				got := readMD(t, filepath.Join(root, path))
				if step == "outside edit" && (!strings.HasPrefix(got, "Before\n") || !strings.HasSuffix(got, "\nAfter")) {
					t.Fatal("lost surrounding text", got)
				}
				tasks, _ := tasksOf(noteState(t, a))
				if strings.Contains(status, "problem") || tasks[0] != "Latest" || !strings.Contains(got, "[ ] Latest") || !strings.Contains(got, "New reflection") || len(a.keptNames()) != 0 {
					t.Fatal(status, tasks, got)
				}
			}
		})
	}
}

func TestNoteCopyNoticeFits(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	for _, name := range []string{".pixel-1", ".pixel-2"} {
		writeMD(t, filepath.Join(root, name), "Saved")
	}
	status, err := a.notes(noteRequest{Action: "link", Folder: root})
	if err != nil || status["problem"] != "Check Inbox (other copy 2).md, Inbox (other copy).md." {
		t.Fatal(status, err)
	}
}

// Start with an earlier day's saved record, outside the current daily scan.
func earlierHeld(t *testing.T, a *app, root string) (string, string) {
	t.Helper()
	notesCall(t, a, "link", root, true)
	config := filepath.Join(a.dir, "notes.json")
	var l noteLink
	if !deskDecode([]byte(readMD(t, config)), &l) {
		t.Fatal("missing link")
	}
	dir := filepath.Join(l.Folder, "Journal", "2020")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "2020-01-01.md")
	held := filepath.Join(dir, tempPrefix(note)+fingerprint([]byte("First"))+"-123.held")
	writeMD(t, note, "Newer")
	writeMD(t, held, "Late words")
	l.hold(held, heldNote{Note: note, Since: time.Now().Add(-time.Hour)})
	writeMD(t, config, string(encoded(l)))
	return held, strings.TrimSuffix(note, ".md") + " (other copy).md"
}

func TestHeldFolderMoved(t *testing.T) {
	for _, step := range []string{"link", "unlink", "outside link"} {
		t.Run(step, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			held, other := earlierHeld(t, a, root)
			moved := filepath.Join(t.TempDir(), "Moved")
			if err := os.Rename(root, moved); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(a.dir, "notes.json")
			if step == "unlink" {
				for _, action := range []string{"unlink", "status"} {
					if s := notesCall(t, a, action, "", true); strings.Contains(s, "problem") || !strings.Contains(readMD(t, config), held) {
						t.Errorf("lost record or stale warning: %s", s)
					}
				}
			}
			if step == "outside link" {
				newRoot := t.TempDir()
				if err := os.Symlink(filepath.Join(moved, "Journal"), filepath.Join(newRoot, "Journal")); err != nil {
					t.Fatal(err)
				}
				notesCall(t, a, "link", newRoot, true)
				if readMD(t, filepath.Join(moved, "Journal", "2020", filepath.Base(held))) != "Late words" || !strings.Contains(readMD(t, config), held) {
					t.Fatal("followed a link outside the folder or lost the record")
				}
				return
			}
			s := notesCall(t, a, "link", moved, true)
			dir := filepath.Join(moved, "Journal", "2020")
			if strings.Contains(s, errPath.Error()) || !strings.Contains(s, filepath.Base(other)) || strings.Contains(readMD(t, config), ".held") {
				t.Fatal(s, readMD(t, config))
			}
			if readMD(t, filepath.Join(dir, filepath.Base(other))) != "Late words" || readMD(t, filepath.Join(dir, "2020-01-01.md")) != "Newer" {
				t.Fatal("lost words after move")
			}
			checkNoNoteTemps(t, dir)
			if s := notesCall(t, a, "dismiss", "", true); strings.Contains(s, "problem") {
				t.Fatal(s)
			}
		})
	}
}

func TestCopyNoticeFolderReturns(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	dismissed, open := "Inbox (other copy).md", "Inbox (other copy 2).md"
	writeMD(t, filepath.Join(root, dismissed), "First")
	notesCall(t, a, "status", "", true)
	notesCall(t, a, "dismiss", "", true)
	writeMD(t, filepath.Join(root, open), "Second")
	notesCall(t, a, "status", "", true)
	away := filepath.Join(t.TempDir(), "Away")
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	if s := notesCall(t, a, "status", "", true); !strings.Contains(s, open) || strings.Contains(s, dismissed) {
		t.Error(s)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	if s := notesCall(t, a, "status", "", true); !strings.Contains(s, open) || strings.Contains(s, dismissed) {
		t.Error(s)
	}
	if err := os.Remove(filepath.Join(root, dismissed)); err != nil {
		t.Fatal(err)
	}
	notesCall(t, a, "status", "", true)
	writeMD(t, filepath.Join(root, dismissed), "New")
	if s := notesCall(t, a, "status", "", true); !strings.Contains(s, dismissed) {
		t.Fatal(s)
	}
}

func TestHeldInterruptedCheck(t *testing.T) {
	for _, kind := range []string{"same", "unrelated", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			held, other := earlierHeld(t, a, root)
			check := held + ".check"
			switch kind {
			case "same":
				if err := os.Link(held, check); err != nil {
					t.Fatal(err)
				}
			case "unrelated":
				writeMD(t, check, "Private")
			case "symlink":
				if err := os.Symlink(held, check); err != nil {
					t.Fatal(err)
				}
			}
			s := notesCall(t, a, "status", "", true)
			switch kind {
			case "same":
				if !strings.Contains(s, filepath.Base(other)) || readMD(t, other) != "Late words" {
					t.Fatal(s)
				}
				checkNoNoteTemps(t, filepath.Dir(held))
			case "unrelated":
				if readMD(t, check) != "Private" {
					t.Fatal("replaced another file")
				}
			case "symlink":
				if target, err := os.Readlink(check); err != nil || target != held {
					t.Fatal(target, err)
				}
			}
		})
	}
}

func TestDailyEditedStoppedExport(t *testing.T) {
	for _, change := range []string{"priority", "reflection", "before replace", "file reflection", "conflict", "pending tick", "edited tick"} {
		t.Run(change, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			day := deskToday()
			reflection := func(text string) fields {
				return fields{"kind": encoded("SaveNote"), "name": encoded(day), "value": encoded(text)}
			}
			edit(t, a, priority("One"))
			notesCall(t, a, "link", root, true)
			config := filepath.Join(a.dir, "notes.json")
			var l noteLink
			if !deskDecode([]byte(readMD(t, config)), &l) {
				t.Fatal("missing link")
			}
			edit(t, a, priority("Two"))
			tick := func(done bool) fields {
				return fields{"kind": encoded("SetDone"), "day": encoded(day), "index": encoded(0), "value": encoded(done)}
			}
			switch change {
			case "pending tick", "edited tick":
				edit(t, a, tick(true))
			case "priority":
			default:
				edit(t, a, reflection("Second reflection"))
			}
			path := l.dailyPath(deskNow())
			v := stoppedDaily{markdownFolder(l.Folder), change != "before replace"}
			if err := a.daily(v, path, day, &l, func() error { return replaceFile(config, encoded(l)) }); err != errSave {
				t.Fatal(err)
			}
			file := filepath.Join(root, path)
			text := strings.Replace(readMD(t, file), "[ ] \n", "[x] From file\n", 1)
			if change == "file reflection" {
				text = strings.Replace(text, "Second reflection", "Personal words", 1)
			}
			if change == "conflict" {
				text = strings.Replace(text, "[ ] Two", "[ ] My edit", 1)
			}
			if change == "edited tick" {
				text = strings.Replace(text, "[x] Two", "[ ] Two", 1)
			}
			writeMD(t, file, text)
			if change == "pending tick" || change == "edited tick" {
				edit(t, a, tick(change == "edited tick"), reflection("Latest reflection"))
			} else {
				edit(t, a, priority("Three"), reflection("Latest reflection"))
			}
			for i := 0; i < 2; i++ {
				s := notesCall(t, a, "status", "", true)
				got := readMD(t, file)
				if change == "file reflection" {
					if !strings.Contains(s, errBlock.Error()) || got != text {
						t.Fatal(s, got)
					}
					continue
				}
				want := "Three"
				if change == "pending tick" || change == "edited tick" {
					want = "Two"
				}
				if change == "conflict" {
					want = "My edit"
					names := a.keptNames()
					if len(names) != 1 || !strings.Contains(readMD(t, filepath.Join(a.dir, names[0])), "Three") {
						t.Fatal("lost displaced priority", names)
					}
				} else if len(a.keptNames()) != 0 {
					t.Error("kept our own write as a conflict")
				}
				tasks, ticks := tasksOf(noteState(t, a))
				if strings.Contains(s, "problem") || tasks[0] != want || ticks[0] || tasks[1] != "From file" || !ticks[1] ||
					!strings.Contains(got, "[ ] "+want+"\n- [x] From file") || !strings.Contains(got, "Latest reflection") {
					t.Fatal(s, tasks, got)
				}
			}
		})
	}
}

func TestHeldCheckInDailyScan(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	dir := filepath.Join(root, "Pixel")
	held := filepath.Join(dir, tempPrefix(deskToday()+".md")+fingerprint([]byte("Earlier"))+"-1.held")
	writeMD(t, held, "Late words")
	writeMD(t, held+".check", "Private")
	notesCall(t, a, "status", "", true)
	if readMD(t, held+".check") != "Private" {
		t.Fatal("changed an unrelated check file")
	}
}

func TestHeldRedirectedFolder(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	held, other := earlierHeld(t, a, root)
	moved := filepath.Join(t.TempDir(), "Moved")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, root); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(a.dir, "notes.json")
	if s := notesCall(t, a, "status", "", true); strings.Contains(s, errPath.Error()) || !strings.Contains(s, "folder is missing") {
		t.Error(s)
	}
	for _, action := range []string{"unlink", "status", "dismiss"} {
		if s := notesCall(t, a, action, "", true); strings.Contains(s, "problem") || !strings.Contains(readMD(t, config), held) {
			t.Errorf("%s: %s", action, s)
		}
	}
	dir := filepath.Join(moved, "Journal", "2020")
	if readMD(t, filepath.Join(dir, filepath.Base(held))) != "Late words" {
		t.Fatal("followed the old folder")
	}
	s := notesCall(t, a, "link", moved, true)
	if strings.Contains(s, errPath.Error()) || strings.Contains(readMD(t, config), held) ||
		!strings.Contains(s, filepath.Base(other)) || readMD(t, filepath.Join(dir, filepath.Base(other))) != "Late words" {
		t.Fatal(s, readMD(t, config))
	}
}

func TestDailyStoppedPriorityReverted(t *testing.T) {
	for _, change := range []string{"desk", "file", "tick", "unchanged", "before swap"} {
		t.Run(change, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			edit(t, a, priority("One"))
			notesCall(t, a, "link", root, true)
			config := filepath.Join(a.dir, "notes.json")
			var l noteLink
			if !deskDecode([]byte(readMD(t, config)), &l) {
				t.Fatal("missing link")
			}
			path := l.dailyPath(deskNow())
			file := filepath.Join(root, path)
			before := readMD(t, file)
			if change == "tick" {
				edit(t, a, fields{"kind": encoded("SetDone"), "day": encoded(deskToday()), "index": encoded(0), "value": encoded(true)})
			} else {
				edit(t, a, priority("Two"))
			}
			v := stoppedDaily{markdownFolder(l.Folder), change != "before swap"}
			if err := a.daily(v, path, deskToday(), &l, func() error { return replaceFile(config, encoded(l)) }); err != errSave {
				t.Fatal(err)
			}
			want := "Two"
			switch change {
			case "desk":
				edit(t, a, priority("One"))
				writeMD(t, file, strings.Replace(readMD(t, file), "Two", "Mine", 1))
				want = "Mine"
			case "tick", "file":
				writeMD(t, file, before)
				if change == "tick" {
					want = "One"
				}
			}
			for i := 0; i < 2; i++ {
				s := notesCall(t, a, "status", "", true)
				tasks, ticks := tasksOf(noteState(t, a))
				if strings.Contains(s, "problem") || tasks[0] != want || ticks[0] != (change == "tick") || !strings.Contains(readMD(t, file), "] "+want+"\n") {
					t.Fatal(s, tasks, ticks)
				}
				names := a.keptNames()
				if change == "unchanged" || change == "before swap" {
					if len(names) != 0 {
						t.Fatal("kept an unedited priority", names)
					}
					continue
				}
				if len(names) != 1 {
					t.Fatal("unexpected See it entries", names)
				}
				items, err := a.readKept(names[0])
				if err != nil || len(items) != 1 || items[0] != (leftover{Kind: "priority", Day: deskToday(), Text: "One"}) {
					t.Fatal(items, err)
				}
			}
		})
	}
}

func TestCopyNoticesAcrossLinks(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	dismissed, open := "Inbox (other copy).md", "Inbox (other copy 2).md"
	writeMD(t, filepath.Join(root, dismissed), "First")
	notesCall(t, a, "status", "", true)
	notesCall(t, a, "dismiss", "", true)
	writeMD(t, filepath.Join(root, open), "Second")
	notesCall(t, a, "status", "", true)
	check := func(action, folder string, visible bool) {
		t.Helper()
		s := notesCall(t, a, action, folder, true)
		if strings.Contains(s, open) != visible || strings.Contains(s, dismissed) || !visible && strings.Contains(s, "problem") {
			t.Errorf("%s: %s", action, s)
		}
	}
	check("link", t.TempDir(), true)
	away := filepath.Join(t.TempDir(), "Away")
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	check("unlink", "", false)
	check("dismiss", "", false)
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	check("status", "", true)
	check("link", root, true)
}

func TestHeldInMovedSubfolder(t *testing.T) {
	for _, step := range []string{"late save", "digest", "wrong file", "symlink", "too deep"} {
		t.Run(step, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			held, other := earlierHeld(t, a, root)
			parent := t.TempDir()
			dir := filepath.Join(parent, "Moved", "Journal", "2020")
			path := filepath.Join(dir, filepath.Base(held))
			config := filepath.Join(a.dir, "notes.json")
			away := filepath.Join(t.TempDir(), "Away")
			awayHeld := filepath.Join(away, "Journal", "2020", filepath.Base(held))
			if err := os.Rename(root, away); err != nil {
				t.Fatal(err)
			}
			if step == "too deep" {
				dir = filepath.Join(dir, "a/b/c/d/e/f/g/h")
				path = filepath.Join(dir, filepath.Base(held))
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			switch step {
			case "late save":
				// Move the original inode, with text different from its name.
				if err := os.Rename(awayHeld, path); err != nil {
					t.Fatal(err)
				}
			case "wrong file":
				writeMD(t, path, "Private")
			case "symlink":
				outside := filepath.Join(t.TempDir(), "Private")
				writeMD(t, outside, "First")
				if err := os.Symlink(outside, path); err != nil {
					t.Fatal(err)
				}
			default:
				writeMD(t, path, "First")
			}
			s := notesCall(t, a, "link", parent, true)
			switch step {
			case "late save":
				if !strings.Contains(s, filepath.Base(other)) || readMD(t, filepath.Join(dir, filepath.Base(other))) != "Late words" {
					t.Fatal(s)
				}
			case "digest":
				if _, err := os.Lstat(path); !os.IsNotExist(err) || strings.Contains(s, "problem") {
					t.Fatal(s, err)
				}
			default:
				if _, err := os.Lstat(path); err != nil || !strings.Contains(readMD(t, config), held) || strings.Contains(s, "problem") {
					t.Fatal(s, err)
				}
				return
			}
			if strings.Contains(readMD(t, config), held) {
				t.Fatal("stale held record")
			}
		})
	}
}

func TestMissingCopyDirectoryStaysQuiet(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	_, other := earlierHeld(t, a, root)
	name := filepath.Base(other)
	if s := notesCall(t, a, "status", "", true); !strings.Contains(s, name) {
		t.Fatal(s)
	}
	dir := filepath.Dir(other)
	away := filepath.Join(t.TempDir(), "Away")
	if err := os.Rename(dir, away); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"status", "dismiss"} {
		if s := notesCall(t, a, action, "", true); strings.Contains(s, "problem") {
			t.Error(s)
		}
	}
	if err := os.Rename(away, dir); err != nil {
		t.Fatal(err)
	}
	if s := notesCall(t, a, "status", "", true); !strings.Contains(s, name) {
		t.Fatal(s)
	}
}

// A copy to another drive gives the held file a new identity, and its late
// words no longer match its name. The same place in the copy must do.
func TestHeldFolderCopied(t *testing.T) {
	for _, step := range []string{"copy", "duplicate", "hidden files"} {
		t.Run(step, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			held, other := earlierHeld(t, a, root)
			parent, vault := t.TempDir(), "Copy"
			journal := func(name string) string { return filepath.Join(parent, name, "Journal", "2020") }
			link := filepath.Join(parent, vault)
			if step == "copy" {
				if err := os.CopyFS(link, os.DirFS(root)); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(root); err != nil {
					t.Fatal(err)
				}
			} else {
				// The moved folder sorts last, after what could hide it.
				vault, link = "Vault", parent
				if err := os.Rename(root, filepath.Join(parent, vault)); err != nil {
					t.Fatal(err)
				}
				if step == "duplicate" {
					if err := os.MkdirAll(journal("Older"), 0700); err != nil {
						t.Fatal(err)
					}
					writeMD(t, filepath.Join(journal("Older"), filepath.Base(held)), "First")
				} else {
					if err := os.MkdirAll(filepath.Join(parent, ".git"), 0700); err != nil {
						t.Fatal(err)
					}
					for i := range 600 {
						writeMD(t, filepath.Join(parent, ".git", strconv.Itoa(i)), "")
					}
				}
			}
			s := notesCall(t, a, "link", link, true)
			if !strings.Contains(s, filepath.Base(other)) || readMD(t, filepath.Join(journal(vault), filepath.Base(other))) != "Late words" {
				t.Fatal(s)
			}
			if strings.Contains(readMD(t, filepath.Join(a.dir, "notes.json")), held) {
				t.Fatal("stale held record")
			}
			if step == "duplicate" && readMD(t, filepath.Join(journal("Older"), filepath.Base(held))) != "First" {
				t.Fatal("changed the older copy")
			}
		})
	}
}

func canAskIfOpen(t *testing.T) bool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Probe.md")
	writeMD(t, path, "")
	err := probeNote(path, path+".check")
	if err != nil && err != errors.ErrUnsupported {
		t.Fatal(err)
	}
	return err == nil
}

// Let the minute pass on a Mac that needs it, for each part of a long list.
func passHeldMinute(t *testing.T, a *app) string {
	t.Helper()
	status := notesCall(t, a, "status", "", true)
	if canAskIfOpen(t) {
		return status
	}
	config := filepath.Join(a.dir, "notes.json")
	for part := 0; part < 20; part++ {
		var link noteLink
		if !deskDecode([]byte(readMD(t, config)), &link) {
			t.Fatal("missing settings")
		}
		if len(link.Held) == 0 {
			if part == 0 {
				t.Fatal("no replaced note is waiting", status)
			}
			return status
		}
		for path, record := range link.Held {
			if record.Since.IsZero() {
				t.Fatal("the minute never started", path)
			}
			record.Since = time.Now().Add(-time.Minute - time.Second)
			link.Held[path] = record
		}
		writeMD(t, config, string(encoded(link)))
		notesCall(t, a, "status", "", true)
		status = notesCall(t, a, "status", "", true)
	}
	t.Fatal("replaced notes are still waiting", status)
	return status
}
