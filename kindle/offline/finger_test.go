package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func touchEvent(kind, code uint16, value int32) []byte {
	b := make([]byte, 2*strconv.IntSize/8)
	b = binary.LittleEndian.AppendUint16(b, kind)
	b = binary.LittleEndian.AppendUint16(b, code)
	return binary.LittleEndian.AppendUint32(b, uint32(value))
}

func TestFinger(t *testing.T) {
	a := &app{}
	ask := func() (int, fingerPlace) {
		w := httptest.NewRecorder()
		a.serveFinger(w)
		var p fingerPlace
		json.Unmarshal(w.Body.Bytes(), &p)
		return w.Code, p
	}
	if code, _ := ask(); code != 404 {
		t.Fatal("a Mac has no touchscreen", code)
	}
	var glass *io.PipeWriter
	opened, size, fail := 0, [2]int{600, 800}, true
	a.finger = &finger{rest: 300 * time.Millisecond, open: func() (io.ReadCloser, [2]int, error) {
		if fail {
			return nil, size, errors.New("no")
		}
		r, w := io.Pipe()
		glass = w
		opened++
		return r, size, nil
	}}
	if code, _ := ask(); code != 503 {
		t.Fatal(code)
	}
	fail, size = false, [2]int{0, 800}
	if code, _ := ask(); code != 503 {
		t.Fatal("used a screen of unknown size", code)
	}
	size[0] = 600
	if code, p := ask(); code != 200 || p.Seen || p.Down {
		t.Fatal(code, p)
	}
	wait := func(want fingerPlace) {
		t.Helper()
		var p fingerPlace
		for range 100 {
			if _, p = ask(); p == want {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal(p, want)
	}
	send := func(rows ...[]byte) {
		for _, row := range rows {
			glass.Write(row)
		}
	}
	send(touchEvent(3, 57, 0), touchEvent(3, 53, 150))
	if _, p := ask(); p.Seen {
		t.Fatal("half a position", p)
	}
	send(touchEvent(3, 54, 200), touchEvent(1, 330, 1), touchEvent(0, 0, 0))
	wait(fingerPlace{.25, .25, true, true})
	send(touchEvent(3, 53, 300))
	wait(fingerPlace{.5, .25, true, true})
	// The place stays after the finger lifts, for a slide faster than a question.
	send(touchEvent(1, 330, 0))
	wait(fingerPlace{.5, .25, false, true})
	send(touchEvent(3, 53, 450))
	wait(fingerPlace{.75, .25, true, true})
	send(touchEvent(3, 57, -1))
	wait(fingerPlace{.75, .25, false, true})
	// Unused, it lets go of the touchscreen and starts afresh.
	before := opened
	for range 200 {
		if _, err := glass.Write(touchEvent(0, 0, 0)); err != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := glass.Write(touchEvent(0, 0, 0)); err == nil {
		t.Fatal("still reading")
	}
	if _, p := ask(); p.Seen || opened != before+1 {
		t.Fatal(p, opened)
	}
	// A lost device does not end the bar for good.
	glass.Close()
	for i := 0; opened == before+1; i++ {
		if i > 200 {
			t.Fatal("did not open again")
		}
		ask()
		time.Sleep(2 * time.Millisecond)
	}
}

func TestHasTouch(t *testing.T) {
	for _, x := range []struct {
		words string
		bits  int
		want  bool
	}{{"6600000 0", 32, true}, {"660000000000000", 64, true}, {"3", 32, false}, {"200000 0", 32, false}, {"", 32, false}, {"zz 0", 32, false}, {"0 6600000", 32, false}} {
		if hasTouch(x.words, x.bits) != x.want {
			t.Fatal(x)
		}
	}
}
