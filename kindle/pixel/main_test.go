package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// These tests run the real desk server from the offline builder on a
// temporary store and socket. All desk content here is synthetic.
var server string

func TestMain(m *testing.M) {
	skipHere()
	dir, err := os.MkdirTemp("", "px-build")
	if err != nil {
		panic(err)
	}
	server = filepath.Join(dir, "desk-server")
	if ready := os.Getenv("PIXEL_TEST_SERVER"); ready != "" { // built elsewhere for this system
		server = ready
		os.Exit(m.Run())
	}
	if runtime.GOOS == "windows" {
		server += ".exe"
	}
	build := exec.Command("python3", "-B", "../offline/build.py", server)
	build.Stderr = os.Stderr
	code := 1
	if err = build.Run(); err == nil {
		code = m.Run()
	} else {
		fmt.Println("cannot build the desk server:", err)
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

type fixture struct {
	t      *testing.T
	dir    string
	socket string
	quit   func()
}

func date(days int) string { return time.Now().AddDate(0, 0, days).Format(dateLayout) }

func seed(changes map[string]any) map[string]any {
	d := map[string]any{"day": date(0), "tasks": []string{"", "", "", ""}, "done": []any{}, "duration": 25, "left": 1500, "count": 0,
		"history": map[string]int{}, "journal": map[string]string{}, "events": []any{}, "reviews": map[string]any{}, "extra": []any{},
		"theme": "pixel", "pet": "cat", "pixelDefaultApplied": true, "face": "both", "format": "12", "rotation": "portrait", "quote": "start"}
	for k, v := range changes {
		d[k] = v
	}
	return d
}

func open(t *testing.T, changes map[string]any, more ...string) *fixture {
	t.Helper()
	dir, err := os.MkdirTemp("", "px")
	if err != nil {
		t.Fatal(err)
	}
	// The helper keeps keys only in a folder with its real path.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, dir: dir, socket: filepath.Join(dir, "control.sock")}
	data, _ := json.Marshal(seed(changes))
	if _, err = store.Create(filepath.Join(dir, "desk"), data); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(server, "-supervised", "-isolated-port", "-control", f.socket, "-store", filepath.Join(dir, "desk"))
	cmd.Args = append(cmd.Args, more...)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	f.quit = func() { once.Do(func() { in.Close(); cmd.Wait() }) }
	t.Cleanup(func() { f.quit(); os.RemoveAll(dir) })
	lines := bufio.NewReader(out)
	if _, err = lines.ReadString('\n'); err != nil {
		t.Fatal("server did not start")
	}
	// Stand in for Pilot, including the access check before calendar today.
	go func() {
		scanner := bufio.NewScanner(lines)
		for scanner.Scan() {
			parts := strings.Split(scanner.Text(), " ")
			if len(parts) != 3 || parts[0] != "calendar" {
				continue
			}
			raw, _ := base64.StdEncoding.DecodeString(parts[2])
			var q map[string]string
			json.Unmarshal(raw, &q)
			result := map[string]any{"access": "allowed"}
			row := map[string]any{"id": "abc", "name": "Study", "account": "iCloud", "shared": true}
			switch q["action"] {
			case "list":
				result["calendars"] = []any{row}
			case "share", "unshare":
				if q["target"] == "Study" {
					result["error"] = "ambiguous"
				} else if q["target"] == "abc" || q["target"] == "iCloud/Study" {
					row["shared"] = q["action"] == "share"
					result["calendar"] = row
				} else {
					result["error"] = "missing"
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "refused")); err == nil {
				result = map[string]any{"access": "refused"}
			}
			newClient(f.socket).send("PUT", "/calendar/"+parts[1], encode(result), 5*time.Second)
		}
	}()
	for i := 0; ; i++ {
		if _, err = os.Lstat(f.socket); err == nil {
			break
		}
		if i == 100 {
			t.Fatal("no socket")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return f
}

type reply map[string]any

func (f *fixture) try(input string, args ...string) (int, reply) {
	f.t.Helper()
	var out, bad bytes.Buffer
	x := &tool{now: time.Now, in: strings.NewReader(input), out: &out, launch: func() error { return nil }}
	code := x.main(append([]string{"--json", "--socket", f.socket}, args...), &bad)
	r := reply{}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || bad.Len() != 0 {
		f.t.Fatal(args, err, out.String(), bad.String())
	}
	if (code == 0) != (r["ok"] == true) {
		f.t.Fatal("exit code and reply disagree", args, code, r)
	}
	return code, r
}

func (f *fixture) ok(args ...string) reply {
	f.t.Helper()
	code, r := f.try("", args...)
	if code != 0 {
		f.t.Fatal(args, code, r)
	}
	return r
}

func (f *fixture) fails(want int, args ...string) reply {
	f.t.Helper()
	code, r := f.try("", args...)
	if code != want {
		f.t.Fatal(args, "exit", code, "want", want, r)
	}
	return r
}

func (f *fixture) state() map[string]any {
	return f.ok("show", "--raw")["state"].(map[string]any)
}

// check compares desk fields through JSON, so numbers and lists stay simple.
func (f *fixture) check(want map[string]any) {
	f.t.Helper()
	state := f.state()
	for k, v := range want {
		a, _ := json.Marshal(state[k])
		b, _ := json.Marshal(v)
		if !bytes.Equal(a, b) {
			f.t.Errorf("%s is %s, want %s", k, a, b)
		}
	}
}

func TestTasksPlanNotesAndCards(t *testing.T) {
	f := open(t, nil)
	f.ok("task", "set", "1", "Read", "chapter 3")
	f.ok("task", "set", "2", "--", "--json is text here")
	f.ok("task", "done", "1")
	f.check(map[string]any{"tasks": []string{"Read chapter 3", "--json is text here", "", ""}, "done": []any{true}})
	f.ok("task", "set", "1", "Read chapter 4")
	f.check(map[string]any{"done": []any{false}})
	f.ok("task", "done", "2")
	f.ok("task", "undone", "2")
	f.fails(exitRefused, "task", "done", "3")
	f.ok("task", "clear", "2")
	if rows := f.ok("task", "list")["tasks"].([]any); len(rows) != 4 || rows[1].(map[string]any)["text"] != "" {
		t.Fatal(rows)
	}
	for _, bad := range [][]string{{"task"}, {"task", "set"}, {"task", "set", "0", "x"}, {"task", "set", "5", "x"}, {"task", "set", "1"}, {"task", "set", "1", " "},
		{"task", "set", "1", strings.Repeat("x", 57)}, {"task", "set", "1", strings.Repeat("😀", 29)}, {"task", "set", "1", "a\nb"}, {"task", "set", "1", "a\x1b[2J"},
		{"task", "done", "1", "2"}, {"task", "set", "1", "x", "--loud"}, {"nonsense"}, {"task", "set", "1", "\xff"}} {
		f.fails(exitUsage, bad...)
	}
	f.ok("task", "set", "4", strings.Repeat("😀", 28))

	f.ok("plan", "set", "Revise graphs", "Past paper")
	f.check(map[string]any{"tomorrow": map[string]any{"date": date(1), "tasks": []string{"Revise graphs", "Past paper", "", ""}}})
	if f.ok("plan", "show")["plan"] == nil {
		t.Fatal("no plan")
	}
	f.fails(exitUsage, "plan", "set", "1", "2", "3", "4", "5")

	f.ok("note", "set", "First line")
	f.ok("note", "set", "Second line", "--append")
	if got := f.ok("note", "show")["note"]; got != "First line\nSecond line" {
		t.Fatal(got)
	}
	if code, r := f.try("From\r\nstdin\n", "note", "set", "-", "--date", "2026-01-02"); code != 0 {
		t.Fatal(r)
	}
	if got := f.ok("note", "show", "2026-01-02")["note"]; got != "From\nstdin" {
		t.Fatal(got)
	}
	f.fails(exitUsage, "note", "set", strings.Repeat("x", 1490), "--append")
	f.fails(exitUsage, "note", "set", "x", "--date", "2026-02-30")

	f.ok("card", "add", "Maths", "2 + 2?", "4")
	f.ok("card", "add", "Maths", "3 + 3?", "6")
	f.check(map[string]any{"extra": [][]string{{"Maths", "2 + 2?", "4"}, {"Maths", "3 + 3?", "6"}}})
	if len(f.ok("card", "list")["cards"].([]any)) != 2 {
		t.Fatal("cards")
	}
	f.fails(exitUsage, "card", "add", "Maths", "2 + 2?")
}

func TestLooksAndQuotes(t *testing.T) {
	f := open(t, nil)
	for _, c := range [][3]string{{"view", "analogue", "view"}, {"theme", "press", "theme"}, {"face", "digital", "face"}, {"format", "24", "format"}, {"rotate", "left", "rotation"}, {"pet", "owl", "pet"}, {"slot", "auto", "slot"}, {"dial", "roman", "dial"}, {"digits", "flip", "digits"}} {
		f.ok(c[0], c[1])
		f.check(map[string]any{c[2]: c[1]})
		f.fails(exitUsage, c[0], "sideways")
		f.fails(exitUsage, c[0])
	}
	old := builtin
	defer func() { builtin = old }()
	var valid bool
	if builtin, valid = parseLibrary([]byte(`{"quotes":[{"id":"focus-1","text":"One page.","by":"","set":"focus"}],"wallpapers":[{"id":"builtin:hills","name":"Hills"}]}`)); !valid {
		t.Fatal("library")
	}
	f.fails(exitRefused, "quote", "set", "pick")
	f.fails(exitRefused, "quote", "set", "mine")
	f.ok("quote", "pick", "focus-1")
	f.check(map[string]any{"quote": "pick", "quotePick": "focus-1"})
	f.ok("quote", "set", "steady")
	f.check(map[string]any{"quote": "steady", "quoteStep": 0})
	id := f.ok("quote", "add", "Keep going", "--by", "A friend", "--pick")["id"].(string)
	f.check(map[string]any{"quote": "pick", "quotePick": id, "myQuotes": []any{map[string]string{"by": "A friend", "id": id, "text": "Keep going"}}})
	list := f.ok("quote", "list")
	if len(list["mine"].([]any)) != 1 || len(list["builtin"].([]any)) != 1 {
		t.Fatal(list)
	}
	f.fails(exitRefused, "quote", "remove", "focus-1")
	f.fails(exitRefused, "quote", "pick", "nope")
	f.ok("quote", "remove", id[:8])
	f.check(map[string]any{"quote": "mix", "quotePick": "", "myQuotes": []any{}})
	f.fails(exitUsage, "quote", "add", strings.Repeat("x", 161))
	f.fails(exitUsage, "quote", "add", "x", "--by")

	f.ok("wallpaper", "set", "builtin:hills", "--show")
	f.check(map[string]any{"wallpaper": "builtin:hills", "view": "wallpaper"})
	f.ok("wallpaper", "set", "none")
	f.fails(exitRefused, "wallpaper", "set", strings.Repeat("a", 64))
	f.fails(exitRefused, "wallpaper", "remove", "builtin:hills")
}

func photo(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x ^ y) & 255), 255})
		}
	}
	return m
}

func TestWallpaperFiles(t *testing.T) {
	f := open(t, nil)
	write := func(name string, encode func(io.Writer) error) string {
		var b bytes.Buffer
		if err := encode(&b); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(f.dir, name)
		os.WriteFile(path, b.Bytes(), 0600)
		return path
	}
	pic := write("wide.png", func(w io.Writer) error { return png.Encode(w, photo(1600, 900)) })
	jpg := write("tall photo.jpg", func(w io.Writer) error { return jpeg.Encode(w, photo(900, 1700), nil) })
	anim := write("small.gif", func(w io.Writer) error { return gif.Encode(w, photo(120, 90), nil) })
	heic := filepath.Join(f.dir, "phone.heic")
	files := []string{pic, jpg, anim}
	if err := exec.Command("/usr/bin/sips", "-s", "format", "heic", jpg, "--out", heic).Run(); err == nil {
		files = append(files, heic)
	} else {
		t.Log("this Mac cannot write HEIC, so that input was not tested:", err)
	}
	var ids []string
	for _, path := range files {
		r := f.ok("wallpaper", "add", path)
		ids = append(ids, r["id"].(string))
		data, err := os.ReadFile(filepath.Join(f.dir, "desk", "assets", r["id"].(string)+".png"))
		if err != nil || len(data) > maxPicture {
			t.Fatal(path, len(data), err)
		}
		m, err := png.Decode(bytes.NewReader(data))
		want := image.Rect(0, 0, 800, 600) // wide.png and small.gif
		if path == jpg || path == heic {
			want = image.Rect(0, 0, 600, 800)
		}
		if err != nil || m.Bounds() != want {
			t.Fatal(path, err)
		}
		for _, v := range m.(*image.Gray).Pix {
			if v%17 != 0 {
				t.Fatal("more than 16 levels", path)
			}
		}
	}
	// Noise is the hardest picture to compress. It must still fit.
	noise := image.NewGray(image.Rect(0, 0, 800, 800))
	rand.Read(noise.Pix)
	worst := write("noise.png", func(w io.Writer) error { return png.Encode(w, noise) })
	if data, err := convertFile(worst); err != nil || len(data) > maxPicture {
		t.Fatal(len(data), err)
	}
	list := f.ok("wallpaper", "list")["mine"].([]any)
	if len(list) != len(files) || list[1].(map[string]any)["name"] != "tall photo" {
		t.Fatal(list)
	}
	// The same picture again is one row, and --show displays it.
	f.ok("wallpaper", "add", pic, "--name", "Other", "--show")
	f.check(map[string]any{"wallpaper": ids[0], "view": "wallpaper"})
	if len(f.ok("wallpaper", "list")["mine"].([]any)) != len(files) {
		t.Fatal("duplicate row")
	}
	f.ok("wallpaper", "remove", ids[0][:10])
	f.check(map[string]any{"wallpaper": "", "view": "desk"})

	bad := write("bad.png", func(w io.Writer) error { _, err := w.Write([]byte("not a picture")); return err })
	fake := write("fake.heic", func(w io.Writer) error { _, err := w.Write([]byte("\x00\x00\x00\x18ftypheic0000junk")); return err })
	bomb := write("bomb.gif", func(w io.Writer) error { _, err := w.Write([]byte("GIF89a\xff\xff\xff\xff\x00\x00\x00;")); return err })
	for _, path := range []string{bad, fake, bomb, f.dir, filepath.Join(f.dir, "missing.png"), f.socket} {
		f.fails(exitUsage, "wallpaper", "add", path)
	}
	f.fails(exitUsage, "wallpaper", "add")
}

func TestPictureShape(t *testing.T) {
	// The page has the same table in test_views.py.
	for _, c := range [][4]int{{3000, 4000, 600, 800}, {4000, 3000, 800, 600}, {3000, 2000, 800, 600}, {1000, 1000, 800, 800}, {900, 300, 800, 600}, {1000, 900, 800, 720}, {1, 1, 800, 800}} {
		if w, h := pictureSize(c[0], c[1]); w != c[2] || h != c[3] {
			t.Error(c, w, h)
		}
	}
	// A white left half and black right half, wider than the desk keeps.
	// The middle must survive the crop, and white must stay white.
	m := image.NewGray(image.Rect(0, 0, 1200, 800))
	for i := range m.Pix {
		if i%1200 < 600 {
			m.Pix[i] = 255
		}
	}
	out := dither(fill(m))
	if out.Bounds() != image.Rect(0, 0, 800, 600) || out.GrayAt(5, 300).Y != 255 || out.GrayAt(794, 300).Y != 0 || out.GrayAt(390, 10).Y != 255 || out.GrayAt(410, 590).Y != 0 {
		t.Fatal("crop is off centre")
	}
	if tiny := dither(fill(image.NewGray(image.Rect(0, 0, 1, 1)))); tiny.GrayAt(300, 400).Y != 0 {
		t.Fatal("one pixel picture")
	}
	// Transparent pixels land on white paper.
	if g := gray(image.NewNRGBA(image.Rect(3, 3, 5, 5))); g.GrayAt(1, 1).Y != 255 {
		t.Fatal("transparency")
	}
	// A camera held upright stores the picture on its side with orientation 6:
	// the stored bottom left corner is the top left corner of the photo.
	side := image.NewGray(image.Rect(0, 0, 3, 2))
	copy(side.Pix, []uint8{1, 2, 3, 4, 5, 6})
	for how, want := range map[int][]uint8{2: {3, 2, 1, 6, 5, 4}, 3: {6, 5, 4, 3, 2, 1}, 4: {4, 5, 6, 1, 2, 3}, 5: {1, 4, 2, 5, 3, 6}, 6: {4, 1, 5, 2, 6, 3}, 7: {6, 3, 5, 2, 4, 1}, 8: {3, 6, 2, 5, 1, 4}} {
		if got := orient(side, how); !bytes.Equal(got.Pix, want) {
			t.Error(how, got.Pix, want)
		}
	}
	head := []byte{0xFF, 0xD8, 0xFF, 0xE1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 1, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0}
	if orientation(head) != 6 {
		t.Fatal("orientation tag")
	}
	for i := range head { // damaged headers must never panic
		orientation(head[:i])
		b := bytes.Clone(head)
		b[i] = 0xFF
		orientation(b)
	}
}

func TestEvents(t *testing.T) {
	// Events from old desks have no IDs until the first event edit.
	f := open(t, map[string]any{"events": []any{map[string]string{"time": date(2) + "T09:00", "title": "Seminar"}, map[string]string{"time": "2020-01-01T09:00", "title": "Long ago"}}})
	list := f.ok("event", "list")["events"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != "legacy-0" {
		t.Fatal(list)
	}
	id := f.ok("event", "add", "tomorrow", "14:30", "Study", "<group>")["event"].(map[string]any)["id"].(string)
	if len(f.ok("event", "list", "--all")["events"].([]any)) != 3 {
		t.Fatal("list")
	}
	f.ok("event", "remove", "legacy-0")
	f.fails(exitRefused, "event", "remove", "legacy-0")
	f.ok("event", "remove", id[:6])
	f.check(map[string]any{"events": []any{map[string]string{"id": "legacy-1", "time": "2020-01-01T09:00", "title": "Long ago"}}})
	for _, bad := range [][]string{{"today", "25:00", "x"}, {"today", "9:00", "x"}, {"someday", "09:00", "x"}, {"today", "09:00"}, {"today", "09:00", strings.Repeat("x", 61)}} {
		f.fails(exitUsage, append([]string{"event", "add"}, bad...)...)
	}
}

func timer(r reply) (string, float64, float64) {
	v := r["timer"].(map[string]any)
	return v["state"].(string), v["minutes"].(float64), v["secondsLeft"].(float64)
}

func TestTimer(t *testing.T) {
	f := open(t, nil)
	expect := func(r reply, state string, minutes, low, high float64) {
		t.Helper()
		if s, m, left := timer(r); s != state || m != minutes || left < low || left > high {
			t.Fatal(s, m, left, "want", state, minutes, low, high)
		}
	}
	expect(f.ok("timer", "start"), "running", 25, 1490, 1500)
	expect(f.ok("timer", "start"), "running", 25, 1490, 1500)
	f.fails(exitRefused, "timer", "start", "50")
	time.Sleep(1100 * time.Millisecond)
	expect(f.ok("timer", "pause"), "paused", 25, 1480, 1499)
	expect(f.ok("timer", "pause"), "paused", 25, 1480, 1499)
	expect(f.ok("timer", "resume"), "running", 25, 1480, 1499)
	expect(f.ok("timer", "start", "50", "--force"), "running", 50, 2990, 3000)
	expect(f.ok("timer", "reset"), "ready", 50, 3000, 3000)
	expect(f.ok("timer", "start", "5"), "running", 5, 290, 300)
	f.check(map[string]any{"rest": true, "history": map[string]int{}})
	expect(f.ok("timer", "reset"), "ready", 5, 300, 300)
	for _, bad := range []string{"0", "601", "-1", "010", "1.5", "+7"} {
		f.fails(exitUsage, "timer", "start", bad)
	}
	f.fails(exitUsage, "timer", "start", "--rest")
	expect(f.ok("timer", "start", "90"), "running", 90, 5390, 5400)
	f.check(map[string]any{"rest": false})
	time.Sleep(1100 * time.Millisecond)
	expect(f.ok("timer", "pause"), "paused", 90, 5380, 5400)
	expect(f.ok("timer", "resume"), "running", 90, 5380, 5400)
	expect(f.ok("timer", "start", "7", "--rest", "--force"), "running", 7, 410, 420)
	f.check(map[string]any{"rest": true, "history": map[string]int{}})
	expect(f.ok("timer", "start", "7", "--force"), "running", 7, 410, 420)
	f.check(map[string]any{"rest": false})
	f.fails(exitUsage, "timer", "pause", "now")
	f.fails(exitUsage, "timer")
}

func TestFinishedTimerIsCreditedOnce(t *testing.T) {
	end := time.Now().Add(-2 * time.Second)
	if end.Format(dateLayout) != date(0) {
		t.Skip("midnight")
	}
	f := open(t, map[string]any{"end": end.UnixMilli(), "lastTrustedMs": end.Add(-25 * time.Minute).UnixMilli(), "localSelected": true, "rest": false})
	if s, _, _ := timer(f.ok("show")); s != "finished" {
		t.Fatal(s)
	}
	if s, m, _ := timer(f.ok("timer", "start", "50")); s != "running" || m != 50 {
		t.Fatal(s, m)
	}
	f.check(map[string]any{"history": map[string]int{date(0): 25}, "count": 1})
	f.fails(exitRefused, "timer", "start", "25")
	f.check(map[string]any{"history": map[string]int{date(0): 25}, "count": 1})

	// Pausing too late finishes it. Nothing is left to resume.
	f = open(t, map[string]any{"end": end.UnixMilli(), "lastTrustedMs": end.Add(-25 * time.Minute).UnixMilli(), "localSelected": true, "rest": false})
	if s, _, _ := timer(f.ok("timer", "pause")); s != "finished" {
		t.Fatal(s)
	}
	f.fails(exitRefused, "timer", "resume")
	// With no length the next timer follows the page: the same length again.
	if s, m, _ := timer(f.ok("timer", "start")); s != "running" || m != 25 {
		t.Fatal(s, m)
	}
}

func TestDayRollover(t *testing.T) {
	yesterday := map[string]any{"day": date(-1), "tasks": []string{"Old", "", "", ""}, "done": []any{true}, "count": 3,
		"tomorrow": map[string]any{"date": date(0), "tasks": []string{"Planned", "Second", "", ""}}}
	f := open(t, yesterday)
	if f.ok("show")["day"] != date(-1) {
		t.Fatal("reading must not change the desk")
	}
	f.ok("task", "done", "2")
	f.check(map[string]any{"day": date(0), "tasks": []string{"Planned", "Second", "", ""}, "done": []any{nil, true}, "count": 0, "tomorrow": nil})

	f = open(t, yesterday)
	f.ok("timer", "start", "25")
	f.check(map[string]any{"day": date(0), "count": 0})

	// A plan written after midnight must not swallow the one due today.
	f = open(t, yesterday)
	f.ok("plan", "set", "Later")
	f.check(map[string]any{"day": date(0), "tasks": []string{"Planned", "Second", "", ""}, "tomorrow": map[string]any{"date": date(1), "tasks": []string{"Later", "", "", ""}}})

	// A session that ended before midnight belongs to yesterday.
	y, m, d := time.Now().Date()
	end := time.Date(y, m, d, 0, 0, 0, 0, time.Local).Add(-time.Hour)
	f = open(t, map[string]any{"day": date(-1), "count": 3, "end": end.UnixMilli(), "lastTrustedMs": end.Add(-25 * time.Minute).UnixMilli(), "localSelected": true, "rest": false})
	f.ok("timer", "start", "25")
	f.check(map[string]any{"day": date(0), "history": map[string]int{date(-1): 25}, "count": 0})
}

// After a flight west the desk is one day ahead until the clock gets there.
func TestADeskOneDayAheadTakesEdits(t *testing.T) {
	f := open(t, map[string]any{"day": date(1), "count": 2})
	f.ok("task", "set", "1", "Unpack")
	f.ok("timer", "start", "25")
	f.ok("plan", "set", "Read")
	f.check(map[string]any{"day": date(1), "count": 2, "tasks": []string{"Unpack", "", "", ""}, "tomorrow": map[string]any{"date": date(2), "tasks": []string{"Read", "", "", ""}}})
}

func TestClockNeedsAPerson(t *testing.T) {
	ahead := time.Now().Add(time.Hour).UnixMilli()
	for name, changes := range map[string]map[string]any{
		"held": {"clockHold": true}, "days away": {"day": date(-3)}, "future day": {"day": date(2)}, "future stamp": {"lastTrustedMs": ahead},
	} {
		f := open(t, changes)
		for _, args := range [][]string{{"timer", "start"}, {"task", "set", "1", "x"}, {"plan", "set", "x"}} {
			if r := f.fails(exitClock, args...); !strings.Contains(fmt.Sprint(r), here("A person needs to open the Mac app and answer Check clock.")) {
				t.Fatal(name, r)
			}
		}
		f.ok("pet", "owl")
		if got := f.ok("show")["revision"].(float64); got != 2 {
			t.Fatal(name, "clock edits leaked", got)
		}
	}
}

func TestAppNotRunning(t *testing.T) {
	f := open(t, nil)
	f.quit()
	if _, err := os.Lstat(f.socket); !os.IsNotExist(err) {
		t.Fatal("socket left after a clean exit", err)
	}
	for _, args := range [][]string{{"status"}, {"show"}, {"task", "set", "1", "x"}, {"timer", "start"}, {"watch"}, {"calendar", "today"}, {"wallpaper", "add", "/none.png"}} {
		r := f.fails(exitDown, args...)
		if e := r["error"].(map[string]any); e["code"] != "not_running" || !strings.Contains(e["hint"].(string), "pixel open") {
			t.Fatal(r)
		}
	}
	var out, bad bytes.Buffer
	x := &tool{now: time.Now, out: &out}
	if code := x.main([]string{"--socket", f.socket, "status"}, &bad); code != exitDown || out.Len() != 0 || !strings.Contains(bad.String(), "not running") {
		t.Fatal(code, out.String(), bad.String())
	}
	x.launch = func() error { return io.EOF }
	if code := x.main([]string{"--socket", f.socket, "open"}, &bad); code != exitDown {
		t.Fatal(code)
	}
	f.fails(exitUsage, "status", "--socket", "/"+strings.Repeat("x", 200))
}

func TestOpenWaitsForTheApp(t *testing.T) {
	if !mac {
		t.Skip("headless_test.go opens the desk where there is no app")
	}
	f := open(t, nil)
	if f.ok("open")["revision"].(float64) != 1 || f.ok("status")["version"] == "" {
		t.Fatal("status")
	}
}

func TestConcurrentEdits(t *testing.T) {
	f := open(t, nil)
	var wg sync.WaitGroup
	codes := make(chan string, 40)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, args := range [][]string{{"card", "add", "S", fmt.Sprint("Question ", i), "A"}, {"event", "add", "today", "10:00", fmt.Sprint("Event ", i)}, {"quote", "add", fmt.Sprint("Quote ", i)}} {
				var out, bad bytes.Buffer
				x := &tool{now: time.Now, out: &out}
				if code := x.main(append([]string{"--socket", f.socket}, args...), &bad); code != 0 {
					codes <- bad.String()
				}
			}
		}()
	}
	wg.Wait()
	close(codes)
	for problem := range codes {
		t.Error(problem)
	}
	d := f.state()
	if len(d["extra"].([]any)) != 8 || len(d["events"].([]any)) != 8 || len(d["myQuotes"].([]any)) != 8 {
		t.Fatal("lost an edit")
	}
}

func TestWatch(t *testing.T) {
	f := open(t, nil)
	done := make(chan reply)
	go func() {
		_, r := f.try("", "watch", "--once")
		done <- r
	}()
	time.Sleep(300 * time.Millisecond)
	f.ok("pet", "rabbit")
	select {
	case r := <-done:
		if fmt.Sprint(r["changed"]) != "[pet]" || fmt.Sprint(r["values"]) != "map[pet:rabbit]" {
			t.Fatal(r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change seen")
	}
}

func TestCalendar(t *testing.T) {
	f := open(t, nil)
	if f.ok("calendar", "today")["available"] != false {
		t.Fatal("empty feed")
	}
	now := time.Now()
	y, m, d := now.Date()
	noon, utc := time.Date(y, m, d, 12, 0, 0, 0, time.Local).Unix(), time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()
	row := func(id, title string, start, end int64, all bool) map[string]any {
		return map[string]any{"id": id, "calendar": "c", "title": title, "start": start, "end": end, "allDay": all}
	}
	feed, _ := json.Marshal(map[string]any{"asof": now.Unix(), "calendars": []any{map[string]string{"id": "c", "name": "Uni", "account": "Test"}}, "events": []any{
		row("1", "Lecture", noon, noon+3600, false), row("2", "Holiday", utc, utc+86400, true), row("3", "Next day", utc+86400, utc+172800, true), row("4", "Later", noon+86400, noon+90000, false)}})
	if _, _, err := newClient(f.socket).send("PUT", "/agenda", feed, time.Second*5); err != nil {
		t.Fatal(err)
	}
	list := f.ok("calendar", "today")["events"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["title"] != "Holiday" || list[1].(map[string]any)["calendar"] != "Uni" {
		t.Fatal(list)
	}
}

func TestCalendarHide(t *testing.T) {
	// The same marks as deskMark in faces.js.
	if a, b := deskMark("c", "desk"), deskMark("e", "one\nCafé 🎓"); a != "c8b030cb8" || b != "e2af0329f" {
		t.Fatal(a, b)
	}
	f := open(t, nil)
	now := time.Now()
	feed, _ := json.Marshal(map[string]any{"asof": now.Unix(), "calendars": []any{map[string]string{"id": "a", "name": "Uni", "account": "One"}, map[string]string{"id": "b", "name": "Uni", "account": "Two"}, map[string]string{"id": "c", "name": "Home", "account": "One"}},
		"events": []any{map[string]any{"id": "1", "calendar": "c", "title": "Lab check", "start": now.Unix() + 60, "end": now.Unix() + 120, "allDay": false}}})
	if _, _, err := newClient(f.socket).send("PUT", "/agenda", feed, time.Second*5); err != nil {
		t.Fatal(err)
	}
	hidden := func(want float64) {
		t.Helper()
		if got := f.ok("show")["hidden"]; got != want {
			t.Fatalf("%v hidden, want %v", got, want)
		}
	}
	f.ok("calendar", "hide", "home")
	f.ok("calendar", "hide", "Home")
	hidden(1)
	f.ok("calendar", "hide", "lab check")
	f.ok("calendar", "hide", "two/uni")
	f.ok("calendar", "hide", "desk")
	hidden(4)
	f.ok("calendar", "show", "Lab check")
	f.ok("calendar", "show", "desk")
	hidden(2)
	f.fails(exitRefused, "calendar", "hide", "Uni")
	f.fails(exitRefused, "calendar", "hide", "Nothing by this name")
	f.fails(exitUsage, "calendar", "hide")
}

func TestTextOutputIsSafe(t *testing.T) {
	f := open(t, map[string]any{"tasks": []string{"\x1b]0;x\x07evil\u202e", "", "", ""}})
	var out, bad bytes.Buffer
	x := &tool{now: time.Now, out: &out}
	if x.main([]string{"--socket", f.socket, "show"}, &bad) != 0 || strings.ContainsAny(out.String(), "\x1b\x07\u202e") || !strings.Contains(out.String(), "evil") {
		t.Fatalf("%q", out.String())
	}
	out.Reset()
	if x.main([]string{"help"}, &bad) != 0 {
		t.Fatal(bad.String())
	}
	all := out.String()
	for name := range commands {
		if !strings.Contains(all, "  pixel "+name+" ") {
			t.Errorf("missing from pixel help: %s", name)
		}
		out.Reset()
		if x.main(append([]string{"help"}, strings.Fields(name)...), &bad) != 0 || !strings.Contains(out.String(), name) {
			t.Fatal(name)
		}
	}
}

func (f *fixture) mcp(lines ...string) []map[string]any {
	f.t.Helper()
	var out, bad bytes.Buffer
	x := &tool{now: time.Now, in: strings.NewReader(strings.Join(lines, "\n") + "\n"), out: &out}
	if code := x.main([]string{"--socket", f.socket, "mcp"}, &bad); code != 0 {
		f.t.Fatal(code, bad.String())
	}
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var r map[string]any
		if json.Unmarshal([]byte(line), &r) != nil || r["jsonrpc"] != "2.0" {
			f.t.Fatal("bad line", line)
		}
		replies = append(replies, r)
	}
	return replies
}

const hello = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`

func TestMCPHandshake(t *testing.T) {
	f := open(t, nil)
	r := f.mcp(`{"jsonrpc":"2.0","id":0,"method":"server/discover"}`, `{"jsonrpc":"2.0","id":"early","method":"tools/list"}`, hello, `{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"list","method":"tools/list"}`, `{"jsonrpc":"2.0","id":3,"method":"ping"}`, `{"jsonrpc":"2.0","id":4,"method":"resources/list"}`,
		`{oops`, `[]`, `{"jsonrpc":"2.0","id":{},"method":"ping"}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rm"}}`, strings.Replace(hello, "2025-06-18", "2099-01-01", 1))
	code := func(i int) any { return r[i]["error"].(map[string]any)["code"] }
	if len(r) != 11 || code(0) != -32601.0 || code(1) != -32600.0 || r[1]["id"] != "early" {
		t.Fatal(len(r), r)
	}
	if v := r[2]["result"].(map[string]any); v["protocolVersion"] != "2025-06-18" || v["capabilities"].(map[string]any)["tools"] == nil {
		t.Fatal(v)
	}
	tools := r[3]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != len(mcpTools) || r[3]["id"] != "list" {
		t.Fatal(len(tools))
	}
	for _, item := range tools {
		s := item.(map[string]any)["inputSchema"].(map[string]any)
		if s["type"] != "object" || s["additionalProperties"] != false {
			t.Fatal(item)
		}
	}
	if code(5) != -32601.0 || code(6) != -32700.0 || code(7) != -32600.0 || code(8) != -32600.0 || code(9) != -32602.0 {
		t.Fatal(r[5:])
	}
	if r[10]["result"].(map[string]any)["protocolVersion"] != mcpVersions[0] {
		t.Fatal(r[10])
	}
}

func TestMCPTools(t *testing.T) {
	f := open(t, nil)
	call := func(name, args string) (bool, string) {
		t.Helper()
		r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		v := r[1]["result"].(map[string]any)
		return v["isError"] != true, v["content"].([]any)[0].(map[string]any)["text"].(string)
	}
	path := filepath.ToSlash(filepath.Join(f.dir, "a.png"))
	var b bytes.Buffer
	png.Encode(&b, photo(300, 400))
	os.WriteFile(path, b.Bytes(), 0600)
	for _, c := range [][2]string{{"desk_show", "{}"}, {"desk_calendar", "{}"}, {"desk_task", `{"action":"set","number":1,"text":"--socket /x"}`}, {"desk_task", `{"action":"done","number":1}`},
		{"desk_timer", `{"action":"start","minutes":25}`}, {"desk_timer", `{"action":"start","minutes":50,"force":true}`}, {"desk_timer", `{"action":"pause"}`}, {"desk_look", `{"setting":"view","value":"clock"}`},
		{"desk_quote", `{"action":"add","text":"--pick","by":"--by","pick":true}`}, {"desk_quote", `{"action":"set","set":"mix"}`}, {"desk_wallpaper", `{"action":"add","path":"` + path + `","name":"--show"}`},
		{"desk_wallpaper", `{"action":"list"}`}, {"desk_event", `{"action":"add","date":"today","time":"10:00","title":"Talk"}`}, {"desk_note", `{"action":"append","text":"-"}`}, {"desk_note", `{"action":"show"}`},
		{"desk_plan", `{"tasks":["--help","b"]}`}, {"desk_card", `{"action":"add","subject":"S","question":"Q","answer":"A"}`}, {"desk_card", `{"action":"list"}`}} {
		if ok, text := call(c[0], c[1]); !ok || !json.Valid([]byte(text)) {
			t.Error(c, text)
		}
	}
	d := f.state()
	if d["tasks"].([]any)[0] != "--socket /x" || d["journal"].(map[string]any)[date(0)] != "-" || d["view"] != "clock" || d["duration"] != 50.0 || d["quote"] != "mix" ||
		d["tomorrow"].(map[string]any)["tasks"].([]any)[0] != "--help" || d["wallpapers"].([]any)[0].(map[string]any)["name"] != "--show" {
		t.Fatal(d)
	}
	before := f.ok("status")["revision"]
	for _, c := range [][2]string{{"desk_show", `{"x":1}`}, {"desk_show", `[]`}, {"desk_task", `{"action":"set","number":1}`}, {"desk_task", `{"action":"set","number":"1","text":"x"}`}, {"desk_task", `{"action":"done","number":9}`},
		{"desk_task", `{"action":"done","number":1,"text":"x"}`}, {"desk_task", `{"action":"list","number":1}`}, {"desk_timer", `{"action":"start","minutes":601}`}, {"desk_timer", `{"action":"start","minutes":0}`}, {"desk_timer", `{"action":"start","rest":true}`}, {"desk_timer", `{"action":"pause","force":true}`}, {"desk_timer", `{}`},
		{"desk_look", `{"setting":"history","value":"x"}`}, {"desk_look", `{"setting":"view","value":"wide"}`}, {"desk_wallpaper", `{"action":"add","path":"a.png"}`}, {"desk_wallpaper", `{"action":"set"}`},
		{"desk_note", `{"action":"set","text":"` + strings.Repeat("x", 1501) + `"}`}, {"desk_note", `{"action":"set","text":null}`}, {"desk_plan", `{"tasks":[]}`}, {"desk_plan", `{"tasks":["a",null]}`}, {"desk_event", `{"action":"remove","id":"none"}`}} {
		if ok, text := call(c[0], c[1]); ok {
			t.Error("accepted", c, text)
		}
	}
	if f.ok("status")["revision"] != before {
		t.Fatal("a refused call changed the desk")
	}
	f.quit()
	if ok, text := call("desk_show", "{}"); ok || !strings.Contains(text, "not_running") || !strings.Contains(text, "pixel open") {
		t.Fatal(text)
	}
}

func TestLibraryFormat(t *testing.T) {
	if _, ok := parseLibrary(libraryFile); !ok {
		t.Fatal("the built-in library is broken")
	}
	for _, bad := range []string{"[]", `{"quotes":[{"id":"Focus 1","text":"x"}]}`, `{"quotes":[{"id":"focus-1","text":""}]}`, `{"wallpapers":[{"id":"hills","name":"x"}]}`,
		`{"quotes":[{"id":"focus-1","text":"x"},{"id":"focus-1","text":"y"}]}`} {
		if _, ok := parseLibrary([]byte(bad)); ok {
			t.Error("accepted", bad)
		}
	}
}

func TestBuilder(t *testing.T) {
	dir := t.TempDir()
	library := filepath.Join(dir, "in.json")
	os.WriteFile(library, []byte(`{"quotes":[{"id":"start-3","text":"Begin."}],"wallpapers":[]}`), 0600)
	out := filepath.Join(dir, "pixel")
	if data, err := exec.Command("python3", "-B", "build.py", out, "--library", library).CombinedOutput(); err != nil {
		t.Fatal(string(data))
	}
	f := open(t, nil)
	data, err := exec.Command(out, "quote", "pick", "start-3", "--json", "--socket", f.socket).Output()
	if err != nil || !bytes.Contains(data, []byte("start-3")) {
		t.Fatal(string(data), err)
	}
	// Without a list of its own, the tool carries the one in the page.
	page, err := exec.Command("python3", "-B", "library.py").Output()
	want, ok := parseLibrary(page)
	if err != nil || !ok || len(want.Quotes) < 300 || len(want.Wallpapers) < 10 {
		t.Fatal(len(want.Quotes), len(want.Wallpapers), err)
	}
	full := filepath.Join(dir, "full")
	if data, err := exec.Command("python3", "-B", "build.py", full).CombinedOutput(); err != nil {
		t.Fatal(string(data))
	}
	for _, c := range []struct {
		kind string
		ids  int
	}{{"quote", len(want.Quotes)}, {"wallpaper", len(want.Wallpapers)}} {
		data, err := exec.Command(full, c.kind, "list", "--json", "--socket", f.socket).Output()
		if err != nil || bytes.Count(data, []byte(`"id":`)) != c.ids {
			t.Fatal(c.kind, bytes.Count(data, []byte(`"id":`)), err)
		}
	}
	os.WriteFile(library, []byte(`{"quotes":[{"id":"BAD","text":"Begin."}],"wallpapers":[]}`), 0600)
	if exec.Command("python3", "-B", "build.py", filepath.Join(dir, "other"), "--library", library).Run() == nil {
		t.Fatal("built a broken library")
	}
}

func TestCalendarChoices(t *testing.T) {
	f := open(t, nil)
	if f.ok("calendar", "status")["access"] != "allowed" || len(f.ok("calendar", "list")["calendars"].([]any)) != 1 {
		t.Fatal("calendar list")
	}
	var out bytes.Buffer
	x := &tool{out: &out}
	if x.main([]string{"--socket", f.socket, "calendar", "list"}, &out) != 0 || out.String() != "iCloud\n  [x] Study  abc\n" {
		t.Fatal(out.String())
	}
	f.ok("calendar", "share", "iCloud/Study")
	f.ok("calendar", "unshare", "abc")
	f.fails(exitRefused, "calendar", "share", "Study")
	f.fails(exitRefused, "calendar", "share", "missing")
	f.fails(exitUsage, "calendar", "unshare", "a\nclose")
	f.fails(exitUsage, "calendar", "share")
	f.fails(exitUsage, "calendar", "allow", "abc")
	if err := os.WriteFile(filepath.Join(f.dir, "refused"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status"}, {"list"}, {"today"}, {"share", "abc"}, {"unshare", "abc"}} {
		r := f.fails(exitRefused, append([]string{"calendar"}, args...)...)
		if !strings.Contains(fmt.Sprint(r), "needs calendar access") {
			t.Fatal(r)
		}
	}
	if f.ok("calendar", "allow")["access"] != "refused" {
		t.Fatal("claimed permission")
	}
}

func TestARemovedCardIsNotListed(t *testing.T) {
	f := open(t, map[string]any{"extra": [][]string{{"Maths", "2 + 2?", "5"}, {"Maths", "2 + 2?", "4"}},
		"reviews": map[string]any{"7": map[string]any{"days": 90, "due": 253402300799999}}})
	if left := f.ok("card", "list")["cards"].([]any); len(left) != 1 || left[0].(map[string]any)["answer"] != "4" {
		t.Fatal(left)
	}
}
