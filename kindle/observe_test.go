package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

func TestObserveArguments(t *testing.T) {
	for arg, want := range map[string]int{
		"": 60, "1": 1, "180": 180, "0": 0, "-1": 0, "181": 0, "1.5": 0,
		"+2": 0, "1s": 0, "1 2": 0, "99999999999999999999": 0,
	} {
		if got := observeSeconds(strings.Fields(arg)); got != want {
			t.Errorf("%q: got %d want %d", arg, got, want)
		}
	}
	if observeSeconds([]string{""}) != 0 {
		t.Fatal("accepted an empty argument")
	}
}

func TestObserveLabels(t *testing.T) {
	for _, state := range []string{"active", "screenSaver", "Screen Saver", "readyToSuspend", "suspended"} {
		if powerLabel(state, nil) != state {
			t.Errorf("lost the spelling of %q", state)
		}
	}
	// A state this list does not know is the very thing to learn from a run.
	for state, want := range map[string]string{
		"preSuspend 2": "other:preSuspend 2", "a@b.test": "other", "two\nlines": "other",
		strings.Repeat("a", 25): "other",
	} {
		if got := powerLabel(state, nil); got != want {
			t.Errorf("power %q got %q", state, got)
		}
	}
	for title, want := range map[string]string{
		"L:C_N:searchBar_A:private":      "C/searchBar",
		"L:A_N:application_ID:private":   "A/application",
		"L:D_N:private":                  "D/-",
		"L:KB_N:keyboard_DM:KB_KBS:S_":   "KB/keyboard",
		"L:SS_N:private":                 "SS/-",
		"L:ABC_N:private":                "-/-",
		"L:_N:private":                   "-/-",
		"L:C_N:searchBarExtra_A:private": "C/-",
		"L:C_N:searchBar\nprivate":       "C/-",
		"private L:C_N:searchBar":        "-/-",
		"L:room_N:private":               "-/-",
		"private":                        "-/-",
	} {
		layer, name := layerName([]byte(title))
		if layer+"/"+name != want {
			t.Errorf("unexpected label %q/%q", layer, name)
		}
	}
	for class, want := range map[string]string{
		"private\x00Safe_X-2\x00": "Safe_X-2",
		"mesquite\x00":            "mesquite",
		"":                        "-",
		"private\x00a@b.test\x00": "-",
		"private\nextra":          "-",
		"bad\x1b[0m":              "-",
		"123.4.5.6":               "-",
		strings.Repeat("a", 60):   strings.Repeat("a", 24),
	} {
		if got := safeClass([]byte(class)); got != want {
			t.Errorf("unexpected class %q", got)
		}
	}
}

type observation struct {
	at      stamp
	state   string
	err     error
	windows []windowInfo
}

type fakeObserver struct {
	t     *testing.T
	steps []observation
	index int
}

func (s *fakeObserver) power(ctx context.Context) (string, error) {
	if until, ok := ctx.Deadline(); !ok || time.Until(until) > time.Second {
		s.t.Fatal("power read has no short deadline")
	}
	if s.index >= len(s.steps) {
		s.t.Fatal("polled past end")
	}
	step := s.steps[s.index]
	s.index++
	return step.state, step.err
}
func (s *fakeObserver) tree() ([]windowInfo, error) {
	return s.steps[s.index-1].windows, nil
}
func (s *fakeObserver) now() stamp {
	return s.steps[max(0, s.index-1)].at
}
func observeSteps(t *testing.T, seconds int, steps ...observation) string {
	t.Helper()
	s := &fakeObserver{t: t, steps: steps}
	var output strings.Builder
	o := observer{now: s.now, out: &output, closed: func() bool { return false }, period: time.Millisecond}
	if err := o.run(s, seconds); err != nil || s.index != len(steps) {
		t.Fatalf("polls=%d, err=%v, output=%s", s.index, err, output.String())
	}
	return output.String()
}

func TestObserveChangesAndWake(t *testing.T) {
	w := windowInfo{id: 9, parent: 1, x: -4, y: 12, width: 600, height: 800,
		mapped: x.MapStateViewable, override: true, class: "Safe", stack: 3,
		layer: "C", name: "titleBar"}
	moved := w
	moved.stack = 2
	log := observeSteps(t, 60,
		observation{at: stamp{10000, 6000}, state: "active", windows: []windowInfo{w}},
		observation{at: stamp{10200, 6200}, state: "active", windows: []windowInfo{w}},
		observation{at: stamp{10400, 6400}, state: "active", err: errors.New("private"), windows: []windowInfo{w}},
		observation{at: stamp{10600, 6600}, state: "active", windows: []windowInfo{moved}},
		observation{at: stamp{10800, 6800}, state: "screenSaver"},
		observation{at: stamp{11000, 7000}, err: io.EOF},
		observation{at: stamp{11200, 7200}, state: "active"},
	)
	for _, want := range []string{
		"boot_ms=10000 active_ms=6000 power=active", "window=add id=0x9 parent=0x1",
		"x=-4 y=12 w=600 h=800 map=viewable override=true class=Safe stack=3 layer=C name=titleBar",
		"window=change id=0x9", "stack=2", "power=screenSaver", "window=gone id=0x9",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in %s", want, log)
		}
	}
	if strings.Count(log, "power=unknown") != 2 || strings.Count(log, "window=") != 3 ||
		strings.Contains(log, "private") || strings.Contains(log, "boot_ms=10200") ||
		!strings.HasSuffix(log, "end=wake\n") {
		t.Fatal(log)
	}
}

func TestObserveSuspendAndLimit(t *testing.T) {
	active := observation{at: stamp{5000, 4000}, state: "active"}
	for _, test := range []struct {
		seconds int
		want    string
	}{
		{60, "end=wake\n"}, {3, "end=time-limit\n"},
	} {
		log := observeSteps(t, test.seconds, active,
			observation{at: stamp{9500, 4500}, state: "active"})
		if !strings.HasSuffix(log, "boot_ms=9500 active_ms=4500 "+test.want) {
			t.Error(log)
		}
	}
	log := observeSteps(t, 60, active,
		observation{at: stamp{9000, 4400}, err: io.EOF},
		observation{at: stamp{9200, 4600}, state: "active"})
	if !strings.HasSuffix(log, "end=wake\n") || !strings.Contains(log, "power=unknown") {
		t.Fatal(log)
	}
	log = observeSteps(t, 1, active,
		observation{at: stamp{6000, 5000}, state: "active"})
	if !strings.HasSuffix(log, "end=time-limit\n") {
		t.Fatal(log)
	}
}

func TestObserveBoundedOutput(t *testing.T) {
	windows := make([]windowInfo, 3000)
	for i := range windows {
		windows[i].id = x.Window(i + 1)
	}
	log := observeSteps(t, 60, observation{at: stamp{5000, 4000}, state: "private\nextra", windows: windows})
	if strings.Count(log, "\n") > 2048 || !strings.HasSuffix(log, "end=line-limit\n") || strings.Contains(log, "private") {
		t.Fatal("output unbounded, unsafe or missing end")
	}
}

func TestObserveClosedOutput(t *testing.T) {
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	s := &fakeObserver{t: t, steps: []observation{{at: stamp{5000, 4000}, state: "active"}}}
	o := observer{now: s.now, out: w, closed: func() bool { return false }, period: time.Millisecond}
	if err := o.run(s, 60); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("lost output error: %v", err)
	}
	s.index = 0
	o.out = io.Discard
	o.closed = func() bool { return s.index > 0 }
	if err := o.run(s, 60); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("polled after quiet pipe closed: %v", err)
	}
}

func TestObservePowerCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	getter := "#!/bin/sh\n" +
		"[ \"$*\" = 'com.lab126.powerd state' ] || exit 1\n" +
		"echo active\n" +
		"if [ \"$SLOW\" = long ]; then printf '%080d' 0; fi\n" +
		"if [ \"$SLOW\" = yes ]; then exec /bin/sleep 10; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "lipc-get-prop"), []byte(getter), 0700); err != nil {
		t.Fatal(err)
	}
	s := &readerObserver{}
	for mode, want := range map[string]string{"no": "active", "yes": "unknown", "long": "unknown"} {
		t.Setenv("SLOW", mode)
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		got := powerLabel(s.power(ctx))
		cancel()
		if got != want {
			t.Errorf("slow=%s got %q want %q", mode, got, want)
		}
	}
}

// Use a pipe for the wire protocol. A deleting GetProperty or any mutation
// fails the test. Window 2 disappears while window 3 still has a child.
func TestObserveReadOnlyTree(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	client.SetDeadline(time.Now().Add(3 * time.Second))
	s := &srv{conn: server}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		header := make([]byte, 12)
		if _, err := io.ReadFull(server, header); err != nil {
			return
		}
		n := xgb.Pad(int(le.Uint16(header[6:]))) + xgb.Pad(int(le.Uint16(header[8:])))
		io.CopyN(io.Discard, server, int64(n))
		setup := make([]byte, 80)
		setup[0], setup[28] = 1, 1
		le.PutUint16(setup[2:], 11)
		le.PutUint16(setup[6:], 18)
		le.PutUint32(setup[16:], 0x1fffff)
		le.PutUint16(setup[26:], 65535)
		le.PutUint32(setup[40:], 1)
		server.Write(setup)
		for {
			if _, err := io.ReadFull(server, header[:4]); err != nil {
				return
			}
			data := make([]byte, int(le.Uint16(header[2:]))*4-4)
			if _, err := io.ReadFull(server, data); err != nil {
				return
			}
			s.seq++
			p := make([]byte, 32)
			var extra []byte
			switch header[0] {
			case 15: // QueryTree
				switch le.Uint32(data) {
				case 1:
					extra = le.AppendUint32(le.AppendUint32(nil, 2), 3)
				case 3:
					le.PutUint32(p[12:], 1)
					extra = le.AppendUint32(nil, 4)
				case 4:
					le.PutUint32(p[12:], 3)
				case 2:
					p[1] = 3 // BadWindow
					le.PutUint16(p[2:], s.seq)
					server.Write(p)
					continue
				}
				le.PutUint16(p[16:], uint16(len(extra)/4))
			case 3: // GetWindowAttributes
				p[26], p[27] = 2, 1
				extra = make([]byte, 12)
			case 14: // GetGeometry
				le.PutUint16(p[16:], 600)
				le.PutUint16(p[18:], 800)
			case 20: // GetProperty
				if header[1] != 0 {
					t.Error("property deletion requested")
					return
				}
				switch x.Atom(le.Uint32(data[4:])) {
				case x.AtomWmName:
					extra = []byte("L:C_N:screensaver_A:private")
				case x.AtomWmClass:
					extra = []byte("private\x00Safe\x00")
				default:
					t.Error("unexpected property")
					return
				}
				p[1] = 8
				le.PutUint32(p[8:], 31)
				le.PutUint32(p[16:], uint32(len(extra)))
			case 43: // XGB sync
			default:
				t.Errorf("unexpected request %d", header[0])
				return
			}
			s.reply(p, extra)
		}
	}()
	c, err := xgb.NewConnNet(client)
	if err != nil {
		t.Fatal(err)
	}
	windows, err := (&readerObserver{conn: c}).tree()
	c.Close()
	<-done
	if err != nil || len(windows) != 2 || windows[0].id != 3 || windows[0].stack != 1 ||
		windows[1].parent != 3 || windows[1].id != 4 || windows[1].name != "screensaver" ||
		windows[1].class != "Safe" || !windows[1].override || windows[1].height != 800 {
		t.Fatalf("tree=%+v err=%v", windows, err)
	}
}
