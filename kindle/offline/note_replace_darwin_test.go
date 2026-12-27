//go:build darwin && cgo

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNoteMetadata(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(string(v), "Inbox.md")
	writeMD(t, path, "Start")
	run := func(cmd string, args ...string) string {
		t.Helper()
		out, err := exec.Command(cmd, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %s %v", cmd, out, err)
		}
		return string(out)
	}
	const tags = "com.apple.metadata:_kMDItemUserTags"
	run("/usr/bin/xattr", "-w", tags, "Study", path)
	run("/bin/chmod", "+a", "everyone allow read", path)
	birth := func() syscall.Timespec {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Sys().(*syscall.Stat_t).Birthtimespec
	}
	before := birth()
	file, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.replace(file, "Start\nNew"); err != nil {
		t.Fatal(err)
	}
	if before != birth() {
		t.Error("creation date changed", before, birth())
	}
	if !strings.Contains(run("/bin/ls", "-le", path), "everyone allow read") {
		t.Error("missing access list")
	}
	if got := run("/usr/bin/xattr", "-p", tags, path); strings.TrimSpace(got) != "Study" {
		t.Error(got)
	}
}

// Simulate an editor saving after the final read and before publication.
func TestNoteSwapRestoresLateEdit(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(string(v), "Inbox.md")
	writeMD(t, path, "Original")
	old, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(string(v), ".pixel-test")
	writeMD(t, tmp, "Original\nThought")
	writeMD(t, path, "Original\nAnother app")
	if err := (noteWriter{}).replaceExisting(tmp, old, "Original\nThought", nil); err != errAgain || readMD(t, path) != "Original\nAnother app" {
		t.Fatal("late save lost", err, readMD(t, path))
	}
	id := strings.Repeat("a", 32)
	if err := writeInbox(v, "Inbox.md", []capture{{ID: id, Text: "Thought"}}); err != nil {
		t.Fatal(err)
	}
	if got := readMD(t, path); !strings.HasPrefix(got, "Original\nAnother app\n") || strings.Count(got, "Thought") != 1 {
		t.Fatal(got)
	}
}

func TestNoteProtected(t *testing.T) {
	for _, kind := range []string{"locked", "access list"} {
		t.Run(kind, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			path := filepath.Join(root, "Inbox.md")
			writeMD(t, path, "Saved")
			protect := func(path string, on bool) {
				t.Helper()
				cmd := exec.Command("/bin/chmod", "-N", path)
				if kind == "locked" {
					flag := "nouchg"
					if on {
						flag = "uchg"
					}
					cmd = exec.Command("/usr/bin/chflags", flag, path)
				} else if on {
					cmd = exec.Command("/bin/chmod", "+a", "everyone deny delete", path)
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
			}
			protect(path, true)
			defer func() {
				files, _ := filepath.Glob(filepath.Join(root, ".pixel-*"))
				for _, file := range append(files, path) {
					protect(file, false)
				}
			}()
			edit(t, a, captureOp("a", "Pending"))
			notesCall(t, a, "link", root, true)
			status := notesCall(t, a, "status", "", true)
			checkNoNoteTemps(t, root)
			if kind == "locked" && !strings.Contains(status, "is locked") {
				t.Error(status)
			}
			if !strings.Contains(status, "problem") || readMD(t, path) != "Saved" {
				t.Fatal(status)
			}
			protect(path, false)
			notesCall(t, a, "status", "", true)
			if !strings.Contains(readMD(t, path), "Pending") {
				t.Error("capture not delivered")
			}
		})
	}
}

// macOS 15 has no way to ask whether a file is still open. The desk then keeps
// a replaced note for a minute before it looks for late words. Run a test the
// way this Mac works, and again the way an older one does.
func onEveryMac(t *testing.T, test func(*testing.T)) {
	t.Run("this Mac", test)
	t.Run("older Mac", func(t *testing.T) {
		original := unlinkUnlessBusy
		defer func() { unlinkUnlessBusy = original }()
		unlinkUnlessBusy = func(string) error { return syscall.EINVAL }
		test(t)
	})
}

func TestNoteRecoverOnEveryMac(t *testing.T) { onEveryMac(t, TestNoteRecoverBeforeNextWrite) }

// Rapid saves on an older Mac leave many files waiting at once. Their record
// once outgrew its own limit, and from then on nothing could be saved or cleared.
func TestNoteManyWaiting(t *testing.T) { onEveryMac(t, testNoteManyWaiting) }

func testNoteManyWaiting(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	note := filepath.Join(root, "Inbox.md")
	writeMD(t, note, "Now")
	const count = 600
	for i := 0; i < count; i++ {
		text := fmt.Sprintf("Old %d\n", i)
		name := filepath.Join(root, fmt.Sprintf("%s%s-%d.held", tempPrefix(note), fingerprint([]byte(text)), i+1))
		if i == count/2 {
			text += "Late words"
		}
		writeMD(t, name, text)
	}
	notesCall(t, a, "link", root, true)
	status := passHeldMinute(t, a)
	checkNoNoteTemps(t, root)
	files, _ := filepath.Glob(filepath.Join(root, "Inbox (other copy*.md"))
	if len(files) != 1 || !strings.Contains(readMD(t, files[0]), "Late words") || readMD(t, note) != "Now" {
		t.Fatal(files, status)
	}
}

// Late words must also come back if the day or the folder changes while many
// files wait. Nothing looks beside the earlier note again after that.
func TestNoteManyWaitingMoved(t *testing.T) { onEveryMac(t, testNoteManyWaitingMoved) }

func testNoteManyWaitingMoved(t *testing.T) {
	for _, change := range []string{"day", "format", "inbox", "unlink", "folder"} {
		t.Run(change, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			notesCall(t, a, "link", root, true)
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			note := filepath.Join(root, "Pixel", deskToday()+".md")
			switch change {
			case "day":
				config := filepath.Join(a.dir, "notes.json")
				var link noteLink
				if !deskDecode([]byte(readMD(t, config)), &link) {
					t.Fatal("missing settings")
				}
				link.Base.Day = deskNow().AddDate(0, 0, -1).Format(time.DateOnly)
				writeMD(t, config, string(encoded(link)))
				note = filepath.Join(root, "Pixel", link.Base.Day+".md")
			case "inbox":
				note = filepath.Join(root, "Inbox.md")
			}
			const count = 300
			for i := 0; i < count; i++ {
				name := fmt.Sprintf("%s%s-%d.held", tempPrefix(note), fingerprint([]byte(fmt.Sprint(i))), i+1)
				writeMD(t, filepath.Join(filepath.Dir(note), name), fmt.Sprintf("Late words %d", i))
			}
			notesCall(t, a, "status", "", true)
			q := noteRequest{Action: "link", Folder: root}
			switch change {
			case "format":
				q.Daily = "YYYY/MM/DD"
			case "inbox":
				q.Inbox = "Other.md"
			case "unlink":
				q = noteRequest{Action: "unlink"}
			case "folder":
				q.Folder = t.TempDir()
			}
			if change != "day" {
				if _, err := a.notes(q); err != nil {
					t.Fatal(err)
				}
			}
			if !canAskIfOpen(t) {
				passHeldMinute(t, a)
			}
			checkNoNoteTemps(t, filepath.Dir(note))
			copies, _ := filepath.Glob(filepath.Join(filepath.Dir(note), "* (other copy*.md"))
			if len(copies) != count {
				t.Fatal("copies", len(copies))
			}
		})
	}
}

func TestNoteWriterStillOpen(t *testing.T) { onEveryMac(t, testNoteWriterStillOpen) }

func testNoteWriterStillOpen(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := string(v)
	path := filepath.Join(root, "Inbox.md")
	writeMD(t, path, "Initial\n")
	old, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	v.replace(old, old.text+"Desk\n")
	if _, err := f.WriteString("Saved later\n"); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	a := liveApp(t)
	notesCall(t, a, "link", root, true)
	passHeldMinute(t, a)
	checkNoNoteTemps(t, root)
	files, _ := filepath.Glob(filepath.Join(root, "Inbox*.md"))
	for _, file := range files {
		if strings.Contains(readMD(t, file), "Saved later\n") {
			return
		}
	}
	t.Fatal("lost the save on the open file")
}

func TestNoteCompetingSaves(t *testing.T) { onEveryMac(t, testNoteCompetingSaves) }

func testNoteCompetingSaves(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := string(v)
	path := filepath.Join(root, "Inbox.md")
	writeMD(t, path, "Start\n")
	stop := time.Now().Add(3 * time.Second)
	done := make(chan int, 1)
	go func() {
		writes := 0
		defer func() { done <- writes }()
		// On a busy Mac every try may meet a save. Finish one once they stop.
		for time.Now().Before(stop) || writes == 0 && time.Now().Before(stop.Add(10*time.Second)) {
			old, err := v.read("Inbox.md", noteSize)
			if err == errAgain {
				continue
			}
			if err != nil {
				t.Error(err)
				return
			}
			err = v.replace(old, old.text+"Desk\n")
			if err == nil {
				writes++
			} else if err != errAgain && err != errRestore {
				t.Error(err)
				return
			}
		}
	}()
	count := 0
	// While the desk swaps files a read can miss the newest save. An editor
	// must not write that older text back, or it removes its own line. A line
	// that stays away is in a copy, where the check below must find it.
	moved := map[int]bool{}
	current := func() string {
		for try := 0; ; try++ {
			text, missing := readMD(t, path), []int{}
			for i := 0; i < count; i++ {
				if !moved[i] && !strings.Contains(text, fmt.Sprintf("Saved %d\n", i)) {
					missing = append(missing, i)
				}
			}
			if len(missing) == 0 {
				return text
			}
			// On a busy Mac the swap itself can take a while, so give up on a
			// line only once a copy holds it. A lost one fails the test below.
			if try >= 100 {
				copies, away := "", 0
				files, _ := filepath.Glob(filepath.Join(root, "Inbox?*.md"))
				for _, file := range files {
					copies += readMD(t, file)
				}
				for _, i := range missing {
					if strings.Contains(copies, fmt.Sprintf("Saved %d\n", i)) {
						moved[i] = true
						away++
					}
				}
				if away == len(missing) || try == 5000 {
					return text
				}
			}
			time.Sleep(time.Millisecond)
		}
	}
	for time.Now().Before(stop) {
		line := fmt.Sprintf("Saved %d\n", count)
		if count%2 == 0 {
			tmp := filepath.Join(root, "editor")
			writeMD(t, tmp, current()+line)
			if err := os.Rename(tmp, path); err != nil {
				t.Fatal(err)
			}
		} else {
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
			_, err = f.WriteString(line)
			if closeErr := f.Close(); err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
		}
		count++
		time.Sleep(15 * time.Millisecond)
	}
	if writes := <-done; writes == 0 || count < 2 {
		t.Fatal(writes, count)
	}
	a := liveApp(t)
	notesCall(t, a, "link", root, true)
	passHeldMinute(t, a)
	checkNoNoteTemps(t, root)
	seen := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(root, "Inbox*.md"))
	for _, file := range files {
		for _, line := range strings.Split(readMD(t, file), "\n") {
			seen[line] = true
		}
	}
	for i := 0; i < count; i++ {
		if !seen[fmt.Sprintf("Saved %d", i)] {
			t.Fatalf("lost line %d of %d", i, count)
		}
	}
}

func TestNoteExFAT(t *testing.T) {
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	image, mount := filepath.Join(dir, "notes.dmg"), filepath.Join(dir, "mnt")
	run := func(args ...string) {
		t.Helper()
		out, err := exec.Command("hdiutil", args...).CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), "Device not configured") || strings.Contains(string(out), "Operation not permitted") || os.IsPermission(err) {
				t.Skipf("disk images unavailable: %s (%v)", out, err)
			}
			t.Fatalf("hdiutil: %s (%v)", out, err)
		}
	}
	run("create", "-size", "64m", "-layout", "NONE", "-fs", "ExFAT", "-volname", "NoteTest", image)
	run("attach", "-nobrowse", "-mountpoint", mount, image)
	defer func() {
		if out, err := exec.Command("hdiutil", "detach", mount).CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	}()
	v, err := openFolder(mount)
	if err != nil {
		t.Fatal(err)
	}
	n, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	if err = v.replace(n, "First"); err != nil || readMD(t, n.path) != "First" {
		t.Fatal(err)
	}
	checkNoNoteTemps(t, mount)
}

func TestNoteProtectedLeftovers(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	inbox := filepath.Join(root, "Inbox.md")
	writeMD(t, inbox, "Current")
	for i, words := range []string{"Current", "Unfinished", "More"} {
		name := filepath.Join(root, fmt.Sprintf(".pixel-%d", 100+i))
		writeMD(t, name, words)
		cmd := exec.Command("/usr/bin/chflags", "uchg", name)
		if i == 2 {
			cmd = exec.Command("/bin/chmod", "+a", "everyone deny delete", name)
		}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := os.Lstat(name); err == nil {
				exec.Command("/usr/bin/chflags", "nouchg", name).Run()
				exec.Command("/bin/chmod", "-N", name).Run()
			}
		}()
	}
	notesCall(t, a, "link", root, true)
	checkNoNoteTemps(t, root)
	for name, want := range map[string]string{"Inbox.md": "Current", "Inbox (other copy).md": "Unfinished", "Inbox (other copy 2).md": "More"} {
		if got := readMD(t, filepath.Join(root, name)); got != want {
			t.Error(name, got)
		}
	}
}

func TestNoteOtherCopyPermissions(t *testing.T) {
	root := t.TempDir()
	tmp := filepath.Join(root, ".pixel-123")
	writeMD(t, tmp, "Keep")
	if err := exec.Command("/bin/chmod", "+a", "everyone allow read", tmp).Run(); err != nil {
		t.Fatal(err)
	}
	notesCall(t, liveApp(t), "link", root, true)
	copy := filepath.Join(root, "Inbox (other copy).md")
	out, err := exec.Command("/bin/ls", "-le", copy).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "everyone allow read") {
		t.Fatal(err, string(out))
	}
}

func TestNoteOpenBeforeSwap(t *testing.T) {
	if !canAskIfOpen(t) {
		t.Skip("this macOS cannot tell that a note is open. TestNoteUnsupportedLateSave covers it")
	}
	a, root := liveApp(t), t.TempDir()
	path := filepath.Join(root, "Inbox.md")
	writeMD(t, path, "Keep")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	original := unlinkUnlessBusy
	defer func() { unlinkUnlessBusy = original }()
	unlinkUnlessBusy = func(name string) error {
		// A check on the displaced file would be too late.
		if strings.HasSuffix(name, ".check") && readMD(t, path) != "Keep" {
			t.Error("swapped before checking")
		}
		return original(name)
	}
	edit(t, a, captureOp("a", "Later"))
	for _, q := range []noteRequest{{Action: "link", Folder: root}, {Action: "status"}} {
		status, err := a.notes(q)
		if err != nil || status["problem"] != "Another app has this note open." || readMD(t, path) != "Keep" {
			t.Fatal(status, err)
		}
		checkNoNoteTemps(t, root)
	}
}

func TestNoteUnsupportedBusyFlag(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(string(v), "Inbox.md")
	writeMD(t, path, "First")
	original := unlinkUnlessBusy
	defer func() { unlinkUnlessBusy = original }()
	unlinkUnlessBusy = func(string) error { return syscall.EINVAL }
	if err := probeNote(path, path+".check"); err != errors.ErrUnsupported {
		t.Fatal("expected unsupported check", err)
	}
	old, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.replace(old, "Next"); err != nil || readMD(t, path) != "Next" {
		t.Fatal(err)
	}
	a := liveApp(t)
	notesCall(t, a, "link", string(v), true)
	ageHeldNote(t, filepath.Join(a.dir, "notes.json"))
	notesCall(t, a, "status", "", true)
	checkNoNoteTemps(t, string(v))
}

func TestNoteBusyPreparedTextStaysHidden(t *testing.T) {
	v, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, err := v.read("Inbox.md", noteSize)
	if err != nil {
		t.Fatal(err)
	}
	original := unlinkUnlessBusy
	defer func() { unlinkUnlessBusy = original }()
	unlinkUnlessBusy = func(string) error { return syscall.EBUSY }
	v.replace(old, "My text")
	notesCall(t, liveApp(t), "link", string(v), true)
	files, _ := filepath.Glob(filepath.Join(string(v), "Inbox*.md"))
	if len(files) != 1 || readMD(t, old.path) != "My text" {
		t.Fatal(files)
	}
	unlinkUnlessBusy = original
	notesCall(t, liveApp(t), "link", string(v), true)
	checkNoNoteTemps(t, string(v))
}

func TestNoteUnsupportedExclusiveRename(t *testing.T) {
	original := moveNote
	defer func() { moveNote = original }()
	for _, reason := range []error{syscall.ENOTSUP, syscall.EINVAL} {
		moveNote = func(string, string) error { return reason }
		root := t.TempDir()
		writeMD(t, filepath.Join(root, "Inbox (other copy).md"), "Keep")
		writeMD(t, filepath.Join(root, ".pixel-123"), "Rescued 🐈")
		status := notesCall(t, liveApp(t), "link", root, true)
		name := "Inbox (other copy 2).md"
		if !strings.Contains(status, name) || readMD(t, filepath.Join(root, name)) != "Rescued 🐈" || readMD(t, filepath.Join(root, "Inbox (other copy).md")) != "Keep" {
			t.Fatal(status)
		}
		checkNoNoteTemps(t, root)
	}
}

func TestNoteOpenTimeout(t *testing.T) {
	if !canAskIfOpen(t) {
		t.Skip("this macOS cannot tell that a note is open. TestNoteUnsupportedLateSave covers it")
	}
	for _, late := range []bool{false, true} {
		a, root := liveApp(t), t.TempDir()
		path := filepath.Join(root, "Inbox.md")
		writeMD(t, path, "Keep")
		flags := os.O_RDONLY
		if late {
			flags = os.O_WRONLY | os.O_APPEND
		}
		f, err := os.OpenFile(path, flags, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		edit(t, a, captureOp("a", "Later"))
		notesCall(t, a, "link", root, true)
		a.inboxWait.since = time.Now().Add(-61 * time.Second)
		if late {
			if _, err := f.WriteString(" more"); err != nil {
				t.Fatal(err)
			}
			if s := notesCall(t, a, "status", "", true); !strings.Contains(s, "Another app") || readMD(t, path) != "Keep more" {
				t.Fatal(s)
			}
			a.inboxWait.since = time.Now().Add(-61 * time.Second)
		}
		for i := 0; i < 2; i++ {
			if s := notesCall(t, a, "status", "", true); strings.Contains(s, "problem") || strings.Count(readMD(t, path), "Later") != 1 {
				t.Fatal(s)
			}
		}
		if late {
			// Finish a save just as the next pass tries to unlink the old inode.
			original := unlinkUnlessBusy
			defer func() { unlinkUnlessBusy = original }()
			unlinkUnlessBusy = func(name string) error {
				unlinkUnlessBusy = original
				if _, err := f.WriteString(" saved"); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				return original(name)
			}
		} else if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		s := notesCall(t, a, "status", "", true)
		if late {
			if readMD(t, filepath.Join(root, "Inbox (other copy).md")) != "Keep more saved" {
				t.Fatal(s)
			}
		} else if strings.Contains(s, "problem") {
			t.Fatal(s)
		}
		checkNoNoteTemps(t, root)
	}
}

func TestNoteUnsupportedLateSave(t *testing.T) {
	original := unlinkUnlessBusy
	defer func() { unlinkUnlessBusy = original }()
	for _, change := range []string{"unchanged", "unlink", "relink", "format", "unsupported volume"} {
		t.Run(change, func(t *testing.T) {
			unsupported := func(string) error { return syscall.EINVAL }
			if change == "unsupported volume" {
				unsupported = func(string) error { return syscall.ENOTSUP }
			}
			unlinkUnlessBusy = unsupported
			a, root := liveApp(t), t.TempDir()
			notesCall(t, a, "link", root, true)
			path := filepath.Join(root, "Pixel", deskToday()+".md")
			before := readMD(t, path)
			past := time.Now().Add(-time.Hour)
			if err := os.Chtimes(path, past, past); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			edit(t, a, priority("New priority"))
			notesCall(t, a, "status", "", true)
			config := filepath.Join(a.dir, "notes.json")
			held, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".pixel-*.held"))
			if len(held) != 1 || !strings.Contains(readMD(t, path), "New priority") {
				t.Fatal("missing displaced file or new priority", held)
			}
			if raw := readMD(t, config); !strings.Contains(raw, held[0]) || !strings.Contains(raw, path) {
				t.Fatal("missing paths in notes.json", raw)
			}
			switch change {
			case "unlink":
				notesCall(t, a, "unlink", "", true)
			case "relink":
				notesCall(t, a, "link", t.TempDir(), true)
			case "format":
				if _, err := a.notes(noteRequest{Action: "link", Folder: root, Daily: "YYYY/MM/DD"}); err != nil {
					t.Fatal(err)
				}
			}
			notesCall(t, a, "status", "", true)
			if readMD(t, held[0]) != before {
				t.Fatal("removed or changed the old file too soon")
			}
			if change != "unchanged" {
				if _, err := f.WriteString("Late words"); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			// Even a later successful probe must respect the original minute.
			unlinkUnlessBusy = original
			notesCall(t, a, "status", "", true)
			unlinkUnlessBusy = unsupported
			if _, err := os.Stat(held[0]); err != nil {
				t.Fatal("grace period ended early", err)
			}
			ageHeldNote(t, config)
			status := notesCall(t, a, "status", "", true)
			other := strings.TrimSuffix(path, ".md") + " (other copy).md"
			if change == "unchanged" {
				if _, err := os.Stat(other); !os.IsNotExist(err) {
					t.Fatal("made an unnecessary copy")
				}
			} else if readMD(t, other) != before+"Late words" || !strings.Contains(status, filepath.Base(other)) {
				t.Fatal(status)
			}
			if strings.Contains(readMD(t, config), ".held") || !strings.Contains(readMD(t, path), "New priority") {
				t.Fatal("stale record or changed export")
			}
			checkNoNoteTemps(t, filepath.Dir(path))
		})
	}
}

func ageHeldNote(t *testing.T, config string) {
	t.Helper()
	var link noteLink
	if !deskDecode([]byte(readMD(t, config)), &link) || len(link.Held) != 1 {
		t.Fatal("missing held note")
	}
	for path, record := range link.Held {
		record.Since = time.Now().Add(-time.Minute - time.Second)
		link.Held[path] = record
	}
	writeMD(t, config, string(encoded(link)))
}

func TestNoteHeldAcrossMidnight(t *testing.T) { onEveryMac(t, testNoteHeldAcrossMidnight) }

func testNoteHeldAcrossMidnight(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	config := filepath.Join(a.dir, "notes.json")
	var link noteLink
	if !deskDecode([]byte(readMD(t, config)), &link) {
		t.Fatal("missing settings")
	}
	link.Base.Day = deskNow().AddDate(0, 0, -1).Format(time.DateOnly)
	writeMD(t, config, string(encoded(link)))
	dir := filepath.Join(root, "Pixel")
	note := link.Base.Day + ".md"
	held := filepath.Join(dir, tempPrefix(note)+fingerprint([]byte("First"))+"-123.held")
	writeMD(t, held, "First")
	f, err := os.OpenFile(held, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i := 0; i < 2; i++ {
		notesCall(t, a, "status", "", true)
	}
	if _, err := f.WriteString(" and last"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	passHeldMinute(t, a)
	name := link.Base.Day + " (other copy).md"
	for i := 0; i < 2; i++ {
		status := notesCall(t, a, "status", "", true)
		if !strings.Contains(status, name) || readMD(t, filepath.Join(dir, name)) != "First and last" {
			t.Fatal(status)
		}
	}
	checkNoNoteTemps(t, dir)
}

func TestNoteStoppedBeforeHeldRename(t *testing.T) {
	original := unlinkUnlessBusy
	defer func() { unlinkUnlessBusy = original }()
	unlinkUnlessBusy = func(string) error { return syscall.EINVAL }
	a, root := liveApp(t), t.TempDir()
	edit(t, a, priority("First"))
	notesCall(t, a, "link", root, true)
	path := filepath.Join(root, "Pixel", deskToday()+".md")
	before := readMD(t, path)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	next := strings.Replace(before, "First", "Next", 1)
	tmp := filepath.Join(filepath.Dir(path), tempPrefix(path)+fingerprint([]byte(next))+"-123")
	writeMD(t, tmp, next)
	if err := swapNotes(tmp, path); err != nil {
		t.Fatal(err)
	}
	notesCall(t, a, "status", "", true)
	notesCall(t, a, "unlink", "", true)
	if _, err := f.WriteString("Late words"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	notesCall(t, a, "status", "", true)
	config := filepath.Join(a.dir, "notes.json")
	ageHeldNote(t, config)
	s := notesCall(t, a, "status", "", true)
	other := strings.TrimSuffix(path, ".md") + " (other copy).md"
	if !strings.Contains(s, filepath.Base(other)) || readMD(t, other) != before+"Late words" || readMD(t, path) != next {
		t.Fatal(s)
	}
	checkNoNoteTemps(t, filepath.Dir(path))
}
