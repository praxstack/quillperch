package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// All Markdown access is through this boundary. A write is conditional on
// the exact copy read, including its resolved location and permissions.
type noteFiles interface {
	read(string, int) (noteFile, error)
	replace(noteFile, string) error
}

type noteWait struct {
	since time.Time
	info  os.FileInfo
}

type markdownFolder string
type noteFile struct {
	name, path, text, id string
	mode                 os.FileMode
	exists, locked       bool
}

const dailySettings = ".obsidian/daily-notes.json"
const noteSize = 16 << 20

// notes.json also lists every replaced note still waiting for late words. An
// older Mac keeps each for a minute, so quick saves can leave hundreds at once.
// Leave room for every one: a file missing from the list is never looked at
// again once the day or the folder changes.
const noteSettingsSize = 8 << 20

var (
	errNoteOpen = errors.New("Another app has this note open.")
	errRestore  = errors.New("The note changed again. Check both copies in the folder.")
	errPath     = errors.New("Choose a Markdown file inside the linked folder.")
	errCloud    = errors.New("Download the note on this Mac first.")
	errWritable = errors.New("Choose a folder and notes you can write to.")
	errRead     = errors.New("Could not read the note. Check its size and text.")
)

func writableFolder(root string) error {
	if err := recordedDir(root); err == os.ErrNotExist {
		return errors.New("The notes folder is missing. Check its location.")
	} else if err != nil {
		return errWritable
	}
	info, err := os.Lstat(root)
	const writeAccess = 2
	if err != nil || !info.IsDir() || info.Mode().Perm()&0222 == 0 || syscall.Access(root, writeAccess) != nil {
		return errWritable
	}
	return nil
}

func openFolder(name string) (markdownFolder, error) {
	root, err := filepath.EvalSymlinks(name)
	if err != nil || !filepath.IsAbs(root) {
		return "", errWritable
	}
	if err := writableFolder(root); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(root, ".pixel-")
	if err != nil {
		return "", errWritable
	}
	if errors.Join(f.Close(), os.Remove(f.Name())) != nil {
		return "", errWritable
	}
	return markdownFolder(root), nil
}

var otherCopy = regexp.MustCompile(`(?i) \(other copy(?: [0-9]+)?\)\.md$`)

func markdownName(name string) bool {
	return filepath.IsLocal(name) && !otherCopy.MatchString(name) && strings.EqualFold(filepath.Ext(name), ".md") && !strings.ContainsAny(name, "\x00\r\n")
}

// Resolve one component at a time so even creating a missing subfolder
// cannot follow an existing link outside the vault.
func (v markdownFolder) resolve(name string, create bool) (string, error) {
	if name != dailySettings && !markdownName(name) {
		return "", errPath
	}
	path := string(v)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || recordedDir(path) != nil {
		return "", errPath
	}
	parts := strings.Split(filepath.Clean(name), "/")
	for i, part := range parts {
		if _, err := os.Lstat(filepath.Join(path, "."+part+".icloud")); !os.IsNotExist(err) {
			return "", errCloud
		}
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			if !create || i == len(parts)-1 {
				return filepath.Join(path, filepath.Join(parts[i+1:]...)), nil
			}
			if os.Mkdir(path, 0700) != nil {
				return "", errWritable
			}
			continue
		}
		if err != nil || dataless(info) {
			return "", errCloud
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if name == dailySettings {
				return "", errPath
			}
			path, err = filepath.EvalSymlinks(path)
			rel, e := filepath.Rel(string(v), path)
			if err != nil || e != nil || !filepath.IsLocal(rel) || (i == len(parts)-1 && !markdownName(rel)) {
				return "", errPath
			}
			info, err = os.Stat(path)
			if err != nil || dataless(info) {
				return "", errCloud
			}
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", errPath
		}
	}
	return path, nil
}

func (v markdownFolder) read(name string, limit int) (noteFile, error) {
	path, err := v.resolve(name, false)
	n := noteFile{name: name, path: path, mode: 0600}
	if err != nil {
		return n, err
	}
	return readNoteAt(n, limit)
}

func noteID(info os.FileInfo) string {
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
}

// A swapped out file has a temporary name. Read it with the same bounds
// and refusal to follow links as the original note.
func readNoteAt(n noteFile, limit int) (noteFile, error) {
	path := n.path
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return n, nil
	}
	if err != nil || !info.Mode().IsRegular() || dataless(info) || info.Size() > int64(limit) {
		return n, errRead
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return n, errRead
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, info) {
		return n, errAgain
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) {
		return n, errRead
	}
	n.locked = noteLocked(info)
	n.id = noteID(info)
	n.text, n.mode, n.exists = string(data), info.Mode().Perm(), true
	return n, nil
}

func (v markdownFolder) replace(old noteFile, text string) error {
	return noteWriter{markdownFolder: v}.writeNote(old, text)
}

func (w noteWriter) writeNote(old noteFile, text string) (result error) {
	v, wait := w.markdownFolder, w.wait
	if old.locked {
		return errors.New("The note is locked. Unlock it to save changes.")
	}
	if old.name == dailySettings || old.mode&0222 == 0 || len(text) > noteSize {
		return errWritable
	}
	path, err := v.resolve(old.name, true)
	if err != nil {
		return err
	}
	if path != old.path {
		return errAgain
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, tempPrefix(path)+fingerprint([]byte(text))+"-")
	if err != nil {
		return errWritable
	}
	defer func() {
		if result != errRestore {
			if err := removeNoteTemp(f.Name()); err != nil && !os.IsNotExist(err) {
				result = errRestore
			}
		}
		if result == errRestore {
			if n, err := readNoteAt(noteFile{path: f.Name()}, noteSize); err == nil && n.exists && n.text == text {
				// A failed cleanup or rollback left our own bytes. Retry in place.
				result = errAgain
			} else if _, err := keepOther(f.Name(), path); err != nil {
				result = errWritable
			}
		}
		if result == nil {
			d, err := os.Open(dir)
			if err != nil || errors.Join(d.Sync(), d.Close()) != nil {
				result = errWritable
			}
		}
	}()
	if w.unwanted() { // No words may reach the folder, not even in a hidden file.
		f.Close()
		return errDisconnected
	}
	_, err = f.WriteString(text)
	if err == nil && old.exists {
		err = copyNoteMetadata(path, f)
	}
	if errors.Join(err, f.Chmod(old.mode), f.Sync(), f.Close()) != nil {
		return errWritable
	}
	// Probe before the final read. An editor can finish a save during the
	// probe, so keep the last comparison as close to the swap as possible.
	var probe error
	if old.exists && canSwap(dir) {
		probe = probeNote(path, f.Name()+".check")
	}
	if probe != nil && probe != errors.ErrUnsupported {
		if wait == nil {
			return errAgain
		}
		info, err := os.Lstat(old.path)
		if err != nil {
			return errAgain
		}
		if wait.info == nil || !os.SameFile(wait.info, info) ||
			wait.info.Size() != info.Size() || !wait.info.ModTime().Equal(info.ModTime()) {
			*wait = noteWait{time.Now(), info}
		}
		if time.Since(wait.since) <= time.Minute {
			return errNoteOpen
		}
	} else if wait != nil {
		*wait = noteWait{}
	}
	current, err := v.read(old.name, noteSize)
	if err != nil {
		return err
	}
	if current != old {
		return errAgain
	}
	if w.unwanted() {
		return errDisconnected
	}
	if !old.exists {
		// An editor can create today's file at any point, including after the check.
		if err = os.Link(f.Name(), path); os.IsExist(err) {
			return errAgain
		}
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EPERM) {
			if err := createNote(path, text, old.mode, w.unwanted); err != nil {
				return err
			}
		} else if err != nil {
			return errWritable
		}
	} else if err = w.replaceExisting(f.Name(), old, text, probe); err != nil {
		return err
	}
	return nil
}

// Some removable drives have no hard links. Never truncate an editor's file.
func createNote(path, text string, mode os.FileMode, unwanted func() bool) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if os.IsExist(err) {
		return errAgain
	}
	if err != nil {
		return errWritable
	}
	info, statErr := f.Stat()
	if unwanted != nil && unwanted() {
		f.Close()
		if removeIncomplete(path, info, "") != nil {
			return errRestore
		}
		return errDisconnected
	}
	n, writeErr := f.WriteString(text)
	if errors.Join(statErr, writeErr, f.Sync(), f.Close()) == nil {
		return nil
	}
	if err := removeIncomplete(path, info, text[:n]); err != nil {
		return errRestore
	}
	return errWritable
}

func removeIncomplete(path string, own os.FileInfo, partial string) error {
	if own == nil {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// A short write can end in the middle of a UTF-8 character.
	info, statErr := f.Stat()
	data, readErr := io.ReadAll(io.LimitReader(f, int64(len(partial))+1))
	if err := errors.Join(statErr, readErr, f.Close()); err != nil {
		return err
	}
	if !os.SameFile(own, info) || string(data) != partial {
		return nil
	}
	current, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !os.SameFile(own, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return err
	}
	return removeNoteTemp(path)
}

func (w noteWriter) replaceExisting(tmp string, old noteFile, text string, probe error) error {
	check := tmp + ".check"
	err := swapNotes(tmp, old.path)
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
		if os.Rename(tmp, old.path) != nil {
			return errWritable
		}
		return nil
	}
	if err != nil {
		if os.IsNotExist(err) {
			return errAgain
		}
		return errWritable
	}
	matches := func(want string, allowOpen bool) bool {
		// The editor may still hold the displaced file open. Establish
		// that it has closed before comparing, not after the last read.
		if !allowOpen {
			probe = probeNote(tmp, check)
			if probe != nil && probe != errors.ErrUnsupported {
				return false
			}
		}
		got, err := readNoteAt(noteFile{path: tmp}, noteSize)
		return err == nil && got.exists && got.text == want && got.mode == old.mode
	}
	if matches(old.text, probe != nil) {
		if probe != nil {
			// Keep the displaced inode until its last reader closes. A late
			// write will no longer match this digest and gets its own copy.
			path := heldPath(tmp, old.path, fingerprint([]byte(old.text)))
			h := heldNote{Note: old.path, ID: old.id}
			if probe == errors.ErrUnsupported {
				h.Since = time.Now()
			}
			if w.remember != nil && w.remember(path, h) != nil {
				return errRestore
			}
			if err := moveNote(tmp, path); err != nil {
				return errRestore
			}
		}
		return nil
	}
	// An editor won the race. Restore its copy, then discard only our own
	// bytes. If another save raced the rollback, keep both files.
	if swapNotes(tmp, old.path) != nil || !matches(text, false) {
		return errRestore
	}
	return errAgain
}

// A temporary name identifies the destination and the exact bytes prepared
// for it, even if the helper stops before saving notes.json.
func tempPrefix(path string) string {
	return ".pixel-" + fingerprint([]byte(filepath.Base(path)))[:16] + "-"
}

func heldPath(tmp, note, digest string) string {
	return filepath.Join(filepath.Dir(tmp), tempPrefix(note)+digest+tmp[strings.LastIndexByte(tmp, '-'):]+".held")
}

// Share one bounded search across all missing records on a folder change.
func heldFiles(root string) map[string][]string {
	found := make(map[string][]string)
	left := 512
	var visit func(string, int)
	visit = func(dir string, depth int) {
		if left == 0 {
			return
		}
		f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return
		}
		entries, _ := f.ReadDir(left)
		f.Close()
		left -= len(entries)
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() && strings.HasPrefix(name, ".") {
				continue // Notes never live in .git or .obsidian.
			}
			if entry.IsDir() && depth > 0 {
				visit(filepath.Join(dir, name), depth-1)
			} else if entry.Type().IsRegular() && strings.HasSuffix(name, ".held") {
				found[name] = append(found[name], filepath.Join(dir, name))
			}
		}
	}
	visit(root, 4)
	return found
}

type heldMatch int

const (
	heldNone heldMatch = iota
	heldName           // A regular file with the recorded random name.
	heldText           // It also still has the text first set aside.
	heldSame           // It is the recorded file itself.
)

func (h heldNote) match(path string) heldMatch {
	match := noteTemp.FindStringSubmatch(filepath.Base(path))
	if match == nil || !strings.HasSuffix(path, ".held") || recordedDir(filepath.Dir(path)) != nil {
		return heldNone
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || dataless(info) {
		return heldNone
	}
	if h.ID == noteID(info) {
		return heldSame
	}
	n, err := readNoteAt(noteFile{path: path}, noteSize)
	if err == nil && n.exists && fingerprint([]byte(n.text)) == match[2] {
		return heldText
	}
	return heldName
}

var noteTemp = regexp.MustCompile(`^\.pixel-(?:([0-9a-f]{16}-)([0-9a-f]{64})-)?[0-9]{1,10}(?:[.]held)?(?:[.]check)?$`)

func keepOther(tmp, path string) (string, error) {
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	for i := 1; ; i++ {
		suffix := " (other copy).md"
		if i > 1 {
			suffix = fmt.Sprintf(" (other copy %d).md", i)
		}
		name := stem + suffix
		if _, err := os.Lstat(filepath.Join(filepath.Dir(path), "."+filepath.Base(name)+".icloud")); !os.IsNotExist(err) {
			if err != nil {
				return "", errCloud
			}
			continue
		}
		err := moveNote(tmp, name)
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EINVAL) {
			// Some removable drives cannot rename exclusively. Keep the
			// source until the new file is synced and its bytes still match.
			info, statErr := os.Lstat(tmp)
			n, readErr := readNoteAt(noteFile{path: tmp}, noteSize)
			if statErr != nil || readErr != nil || !n.exists {
				return "", errRead
			}
			err = createNote(name, n.text, n.mode, nil)
			if err == errAgain {
				continue
			}
			if err == nil {
				err = removeIncomplete(tmp, info, n.text)
			}
		}
		if !os.IsExist(err) {
			return name, err
		}
	}
}

type noteTarget struct{ path, last string }

// Older temporary files have no destination. In a shared directory compare
// them with both notes before choosing an unused name beside the inbox.
func (l *noteLink) recoverTemp(tmp, prefix, prepared string, notes []noteTarget) (string, error) {
	var target string
	n, err := readNoteAt(noteFile{path: tmp}, noteSize)
	digest := fingerprint([]byte(n.text))
	for _, note := range notes {
		if prefix != "" && tempPrefix(note.path) != ".pixel-"+prefix {
			continue
		}
		if target == "" {
			target = note.path
		}
		if err != nil || !n.exists {
			continue
		}
		same := digest == prepared
		if !same && !strings.HasSuffix(tmp, ".held") {
			current, readErr := readNoteAt(noteFile{path: note.path}, noteSize)
			same = digest == note.last || (readErr == nil && current.exists && n.text == current.text)
			if same && prepared != "" && !strings.HasSuffix(tmp, ".check") {
				// The swap may have landed before the displaced file was
				// renamed. An editor can still save through its open handle.
				path := heldPath(tmp, note.path, digest)
				if err := moveNote(tmp, path); err != nil {
					return "", err
				}
				l.hold(path, heldNote{Note: note.path, ID: n.id})
				return "", nil
			}
		}
		if same {
			if n.locked {
				if err := prepareLeftover(tmp); err != nil {
					return "", err
				}
			}
			if err := removeNoteTemp(tmp); err == nil || os.IsNotExist(err) {
				return "", nil
			} else if digest == prepared {
				if errors.Is(err, syscall.EBUSY) {
					return "", nil
				}
				return "", err
			}
			break
		}
	}
	if target == "" {
		return "", nil
	}
	// Preserve an editor's permissions if the file can be moved as is.
	name, err := keepOther(tmp, target)
	if os.IsPermission(err) && prepareLeftover(tmp) == nil {
		return keepOther(tmp, target)
	}
	return name, err
}

var dateWord = regexp.MustCompile(`\[[^\]]*\]|[a-zA-Z]+`)
var dateToken = regexp.MustCompile(`\[[^\]]*\]|YYYY|YY|MMMM|MMM|MM|M|DD|Do|D|dddd|ddd|dd|d`)

// Match a whole run before looking it up. DDDD is a day of the year,
// not two copies of DD. Keep literal path components like Journal/ intact.
var dateRun = regexp.MustCompile(`Y+|M+o?|D+o?|d+o?|[A-Za-z]+`)
var folderToken = regexp.MustCompile(`^(?:[YMDdGgwWQ]+o?|[HhmsSkXxAZzaeE]+|[Ll]+|LTS?)$`)

func checkDailyFormat(pattern string) error {
	var year, month, day bool
	for _, pos := range dateWord.FindAllStringIndex(pattern, -1) {
		word := pattern[pos[0]:pos[1]]
		if word[0] == '[' || strings.Contains(pattern[pos[1]:], "/") && !folderToken.MatchString(word) {
			continue
		}
		for _, token := range dateRun.FindAllString(word, -1) {
			if dateToken.FindString(token) != token {
				return fmt.Errorf("The daily date format does not support %s. Put literal text in square brackets.", token)
			}
			switch token[0] {
			case 'Y':
				year = true
			case 'M':
				month = true
			case 'D':
				day = true
			}
		}
	}
	if !year || !month || !day {
		return errors.New("Include the year, month and day in the daily note name. Try YYYY-MM-DD.")
	}
	return nil
}

func dailyName(pattern string, day time.Time) string {
	layouts := map[string]string{"YYYY": "2006", "YY": "06", "MMMM": "January", "MMM": "Jan", "MM": "01", "M": "1", "DD": "02", "D": "2", "dddd": "Monday", "ddd": "Mon"}
	path := dateWord.ReplaceAllStringFunc(pattern, func(word string) string {
		if dateToken.ReplaceAllString(word, "") != "" {
			return word
		}
		return dateToken.ReplaceAllStringFunc(word, func(token string) string {
			if token[0] == '[' {
				return token[1 : len(token)-1]
			}
			switch token {
			case "d":
				return string('0' + rune(day.Weekday()))
			case "dd":
				return day.Format("Mon")[:2]
			case "Do":
				n := day.Day()
				suffix := "th"
				if n < 11 || n > 13 {
					switch n % 10 {
					case 1:
						suffix = "st"
					case 2:
						suffix = "nd"
					case 3:
						suffix = "rd"
					}
				}
				return day.Format("2") + suffix
			}
			return day.Format(layouts[token])
		})
	})
	return path + ".md"
}
func dailyPattern(v noteFiles, override string) (string, string, error) {
	if override != "" {
		pattern := strings.TrimSuffix(override, ".md")
		return pattern, pattern, nil
	}
	n, err := v.read(dailySettings, 64<<10)
	if err != nil {
		return "", "", err
	}
	var settings struct{ Folder, Format string }
	if n.exists && json.Unmarshal([]byte(n.text), &settings) != nil {
		return "", "", errors.New("Check the daily notes settings in Obsidian.")
	}
	if settings.Format == "" {
		settings.Format = "YYYY-MM-DD"
	}
	if settings.Folder != "" && settings.Folder != "/" {
		if !filepath.IsLocal(settings.Folder) {
			return "", "", errPath
		}
		// Folder names are literal even when they contain date letters.
		return "[" + strings.TrimSuffix(settings.Folder, "/") + "/]" + settings.Format, settings.Format, nil
	}
	return settings.Format, settings.Format, nil
}
