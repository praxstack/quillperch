package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The Kindle's browser reports a slide as one event and never says where the
// finger goes. The brightness bar asks here while a finger slides along it.
// Nothing is stored, and the touchscreen is read only after the panel opened.
type finger struct {
	open func() (io.ReadCloser, [2]int, error)
	rest time.Duration

	mu    sync.Mutex
	src   io.ReadCloser
	size  [2]int
	at    [2]int
	seen  [2]bool
	down  bool
	timer *time.Timer
}

type fingerPlace struct {
	X    float64 `json:"x"` // Share of the glass from its left edge, upright.
	Y    float64 `json:"y"`
	Down bool    `json:"down"`
	Seen bool    `json:"seen"` // False until a finger has touched.
}

const (
	touchX, touchY, touchID = 53, 54, 57
	touchKey                = 330
)

func (f *finger) place() (fingerPlace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.src == nil {
		src, size, err := f.open()
		if err != nil {
			return fingerPlace{}, err
		}
		if size[0] < 1 || size[1] < 1 {
			src.Close()
			return fingerPlace{}, errors.New("unknown touchscreen size")
		}
		f.src, f.size, f.seen, f.down = src, size, [2]bool{}, false
		f.timer = time.AfterFunc(f.rest, func() { f.stop(src) })
		go f.read(src)
	}
	f.timer.Reset(f.rest)
	return fingerPlace{float64(f.at[0]) / float64(f.size[0]), float64(f.at[1]) / float64(f.size[1]), f.down, f.seen[0] && f.seen[1]}, nil
}

// stop closes one reading, and leaves a newer one alone.
func (f *finger) stop(src io.ReadCloser) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.src == src {
		f.timer.Stop()
		f.src = nil
		src.Close()
	}
}

func (f *finger) read(src io.ReadCloser) {
	defer f.stop(src)
	// A time of two machine words, then type, code and value.
	head := 2 * strconv.IntSize / 8
	event := make([]byte, head+8)
	for {
		if _, err := io.ReadFull(src, event); err != nil {
			return
		}
		kind, code := binary.LittleEndian.Uint16(event[head:]), binary.LittleEndian.Uint16(event[head+2:])
		value := int(int32(binary.LittleEndian.Uint32(event[head+4:])))
		f.mu.Lock()
		switch {
		case f.src != src:
		case kind == 3 && (code == touchX || code == touchY):
			f.at[code-touchX], f.seen[code-touchX], f.down = value, true, true
		case kind == 3 && code == touchID && value < 0, kind == 1 && code == touchKey && value == 0:
			f.down = false
		}
		f.mu.Unlock()
	}
}

// openTouch finds the input device that reports finger positions.
func openTouch() (io.ReadCloser, [2]int, error) {
	list, _ := filepath.Glob("/sys/class/input/event*")
	for _, dir := range list {
		text, err := os.ReadFile(filepath.Join(dir, "device/capabilities/abs"))
		if err != nil || !hasTouch(string(text), strconv.IntSize) {
			continue
		}
		file, err := os.Open(filepath.Join("/dev/input", filepath.Base(dir)))
		if err != nil {
			return nil, [2]int{}, err
		}
		x, y := axisSize(file, touchX), axisSize(file, touchY)
		return file, [2]int{x, y}, nil
	}
	return nil, [2]int{}, errors.New("no touchscreen")
}

// hasTouch reads the kernel's list of axes: hex machine words, highest first.
func hasTouch(words string, bits int) bool {
	all := new(big.Int)
	for _, word := range strings.Fields(words) {
		n, err := strconv.ParseUint(word, 16, bits)
		if err != nil {
			return false
		}
		all.Lsh(all, uint(bits)).Or(all, new(big.Int).SetUint64(n))
	}
	return all.Bit(touchX) == 1 && all.Bit(touchY) == 1
}

func axisSize(file *os.File, axis uintptr) int {
	var info [6]int32 // value, minimum, maximum, fuzz, flat, resolution
	raw, err := file.SyscallConn()
	if err != nil {
		return 0
	}
	var failed syscall.Errno
	err = raw.Control(func(fd uintptr) {
		_, _, failed = syscall.Syscall(syscall.SYS_IOCTL, fd, 0x80184540+axis, uintptr(unsafe.Pointer(&info)))
	})
	if err != nil || failed != 0 || info[1] != 0 {
		return 0
	}
	return int(info[2]) + 1
}

func (a *app) serveFinger(w http.ResponseWriter) {
	if a.finger == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	place, err := a.finger.place()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	json.NewEncoder(w).Encode(place)
}
