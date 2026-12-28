// Package panel checks the native, upright framebuffer. The page turns inside it.
package panel

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const MaxWidth, MaxHeight = 1264, 1680
const MaxStride = 2048

// Room for a full screen 8-bit PNG, including filter bytes and headers.
const MaxPicture = 2304 << 10

var Sizes = [...]image.Point{{600, 800}, {758, 1024}, {1072, 1448}, {1236, 1648}, {MaxWidth, MaxHeight}}

func Supported(w, h int) bool {
	for _, size := range Sizes {
		if size.X == w && size.Y == h {
			return true
		}
	}
	return false
}

func ValidStride(width, stride int) bool {
	return stride >= width && stride <= MaxStride && (width > 1024 || stride <= 1024) && stride%2 == 0
}

// The seven inch Colorsoft can have the same dimensions as a grey panel.
// Keep only the public model code (positions four to six), never the serial.
const GreyModels = "0LM 0LN 0LP 0LQ 0P1 0P2 0P6 0P7 0P8 0S1 0S2 0S3 0S4 0S7 0SA 11L 0WQ 0WP 0WN 0WM 0WL 349 346 33X 33W 3HA 3H5 3H3 3H8 3J5 3JS"

func greyModel(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var prefix [6]byte
	n, err := f.Read(prefix[:])
	if err != nil || n != len(prefix) {
		return false
	}
	for _, code := range strings.Fields(GreyModels) {
		if string(prefix[3:]) == code {
			return true
		}
	}
	return false
}

type Layout struct {
	Width, Height, Stride int
}

var modeLine = regexp.MustCompile(`^[A-Za-z]:([1-9][0-9]{2,3})x([1-9][0-9]{2,3})[pia]-[0-9]+$`)
var virtualSize = regexp.MustCompile(`^([1-9][0-9]{2,3}),([1-9][0-9]{2,4})$`)

func number(s string) int {
	v, err := strconv.Atoi(s)
	if err != nil || strconv.Itoa(v) != s {
		return 0
	}
	return v
}

// Read uses the active mode first. With an empty mode, require an unambiguous
// portrait mode. The reader may also list the same panel on its side.
func Read(sys, usid string) (Layout, error) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(sys, name))
		if err != nil {
			return "?"
		}
		return strings.TrimSpace(string(b))
	}
	bad := errors.New("Cannot read a supported grey screen with zero pan and a valid row size.")
	mode := read("mode")
	if mode == "" {
		for _, line := range strings.Split(read("modes"), "\n") {
			m := modeLine.FindStringSubmatch(line)
			if m == nil {
				return Layout{}, bad
			}
			if number(m[1]) < number(m[2]) {
				if mode != "" && mode != line {
					return Layout{}, bad
				}
				mode = line
			}
		}
	}
	m, v := modeLine.FindStringSubmatch(mode), virtualSize.FindStringSubmatch(read("virtual_size"))
	if m == nil || v == nil || read("bits_per_pixel") != "8" || read("pan") != "0,0" {
		return Layout{}, bad
	}
	w, h, stride := number(m[1]), number(m[2]), number(read("stride"))
	if !Supported(w, h) || !ValidStride(w, stride) || number(v[1]) < w || number(v[1]) > stride || number(v[2]) < h || number(v[2]) > 65535 {
		return Layout{}, bad
	}
	if w == MaxWidth && !greyModel(usid) {
		return Layout{}, errors.New("Cannot confirm a grey Kindle model. Colour screens are not supported.")
	}
	return Layout{w, h, stride}, nil
}
