package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	pictureLong  = 800
	pictureShort = 600
	maxPicture   = 512 << 10
	maxFile      = 64 << 20
	maxPixels    = 64 << 20
)

var errPicture = usage("That file is not a PNG, JPEG, GIF or HEIC picture this tool can read.")

func fileTitle(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	name = strings.TrimSpace(strings.Join(strings.FieldsFunc(visible(name), func(r rune) bool { return r == '\n' || r == '\t' }), " "))
	if r := []rune(name); len(r) > 30 {
		name = string(r[:30])
	}
	if name == "" {
		return "Picture"
	}
	return name
}

// convertFile turns any supported picture into the one format both devices
// store: a grayscale PNG that uses the panel's 16 levels. pictureSize sets how
// large it is.
func convertFile(path string) ([]byte, error) {
	data, err := readPicture(path)
	if err != nil {
		return nil, err
	}
	if isHEIC(data) {
		if data, err = fromHEIC(data); err != nil {
			return nil, err
		}
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width < 1 || size.Height < 1 {
		return nil, errPicture
	}
	if int64(size.Width)*int64(size.Height) > maxPixels {
		return nil, usage("That picture is larger than 64 megapixels.")
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errPicture
	}
	var out bytes.Buffer
	if png.Encode(&out, dither(fill(orient(gray(source), orientation(data))))) != nil || out.Len() > maxPicture {
		return nil, internal("The converted picture is too large for the desk.")
	}
	return out.Bytes(), nil
}

func readPicture(path string) ([]byte, error) {
	// O_NONBLOCK keeps a named pipe from hanging the tool.
	f, err := os.OpenFile(path, os.O_RDONLY|noWait, 0)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, usage("macOS does not let this tool read that picture.")
		}
		return nil, usage("Cannot open the picture. Check the path.")
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, usage("The picture must be a regular file.")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, usage("Cannot read the picture.")
	}
	if len(data) > maxFile {
		return nil, usage("The picture file is larger than 64 MB.")
	}
	return data, nil
}

func isHEIC(data []byte) bool {
	return len(data) > 12 && string(data[4:8]) == "ftyp" &&
		slices.Contains([]string{"heic", "heix", "hevc", "heim", "heis", "mif1", "msf1"}, string(data[8:12]))
}

// Go has no HEIC decoder, so the one that ships with macOS makes a JPEG. It
// works on a private copy of the bytes already checked.
func fromHEIC(data []byte) ([]byte, error) {
	if !mac {
		return nil, usage("Only a Mac can convert HEIC pictures. Save it as a JPEG first.")
	}
	dir, err := os.MkdirTemp("", "pixel-")
	if err != nil {
		return nil, internal("Could not make a temporary folder.")
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "in.heic"), filepath.Join(dir, "out.jpg")
	if os.WriteFile(in, data, 0600) != nil {
		return nil, internal("Could not write a temporary file.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "95", in, "--out", out).Run() != nil {
		return nil, usage("macOS could not convert that HEIC picture.")
	}
	return readPicture(out)
}

// gray flattens the picture onto white, a strip at a time, so a large photo
// needs one byte per pixel.
func gray(source image.Image) *image.Gray {
	b := source.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	strip := image.NewRGBA(image.Rect(0, 0, b.Dx(), 1))
	for y := 0; y < b.Dy(); y++ {
		draw.Draw(strip, strip.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(strip, strip.Rect, source, image.Pt(b.Min.X, b.Min.Y+y), draw.Over)
		row := out.Pix[y*out.Stride:]
		for x := 0; x < b.Dx(); x++ {
			p := strip.Pix[x*4:]
			row[x] = uint8((299*uint32(p[0]) + 587*uint32(p[1]) + 114*uint32(p[2]) + 500) / 1000)
		}
	}
	return out
}

// orientation reads the one EXIF tag that says how a phone was held. Go's
// decoder ignores it, and portrait photos would land on their side.
func orientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if size < 2 || data[i+1] == 0xDA || i+2+size > len(data) {
			return 1
		}
		if body := data[i+4 : i+2+size]; data[i+1] == 0xE1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
			return exifOrientation(body[6:])
		}
		i += 2 + size
	}
	return 1
}

func exifOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int64(order.Uint32(t[4:]))
	if at+2 > int64(len(t)) {
		return 1
	}
	for n := int64(order.Uint16(t[at:])); n > 0; n-- {
		entry := at + 2 + (n-1)*12
		if entry+12 > int64(len(t)) {
			continue
		}
		if order.Uint16(t[entry:]) == 0x0112 {
			if v := int(order.Uint16(t[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

func orient(g *image.Gray, how int) *image.Gray {
	if how == 1 {
		return g
	}
	w, h := g.Rect.Dx(), g.Rect.Dy()
	if how >= 5 {
		w, h = h, w
	}
	out := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sx, sy := x, y
			switch how {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, w-1-x
			case 7:
				sx, sy = h-1-y, w-1-x
			case 8:
				sx, sy = h-1-y, x
			}
			out.Pix[y*out.Stride+x] = g.Pix[sy*g.Stride+sx]
		}
	}
	return out
}

// pictureSize makes the long side 800, unless that leaves the short side under
// 600. Then the short side is 600 and the long side is cropped, so a screen held
// the same way as the picture gets every dot. views.js follows the same rule.
func pictureSize(w, h int) (int, int) {
	scale := max(float64(pictureLong)/float64(max(w, h)), float64(pictureShort)/float64(min(w, h)))
	side := func(v int) int { return min(pictureLong, int(math.Floor(float64(v)*scale+0.5))) }
	return side(w), side(h)
}

// fill scales the picture until it covers its stored size and crops the rest
// evenly from both sides. It returns rows of luminance and that size.
func fill(g *image.Gray) (v []float32, width, height int) {
	width, height = pictureSize(g.Rect.Dx(), g.Rect.Dy())
	w, h := float64(g.Rect.Dx()), float64(g.Rect.Dy())
	scale := min(w/float64(width), h/float64(height)) // source pixels per stored pixel
	across := weights(g.Rect.Dx(), width, (w-scale*float64(width))/2, scale)
	down := weights(g.Rect.Dy(), height, (h-scale*float64(height))/2, scale)
	first, last := down[0].from, down[height-1].from+len(down[height-1].w)
	rows := make([]float32, (last-first)*width)
	for y := first; y < last; y++ {
		line := g.Pix[y*g.Stride:]
		for x, c := range across {
			var sum float32
			for i, k := range c.w {
				sum += k * float32(line[c.from+i])
			}
			rows[(y-first)*width+x] = sum
		}
	}
	out := make([]float32, width*height)
	for y, c := range down {
		for i, k := range c.w {
			line := rows[(c.from+i-first)*width:]
			for x := 0; x < width; x++ {
				out[y*width+x] += k * line[x]
			}
		}
	}
	return out, width, height
}

type span struct {
	from int
	w    []float32
}

// weights builds a triangle filter: smooth when enlarging, and wide enough to
// average every covered pixel when shrinking.
func weights(size, count int, start, scale float64) []span {
	reach := max(1, scale)
	list := make([]span, count)
	for i := range list {
		centre := start + (float64(i)+0.5)*scale - 0.5
		from, to := max(0, int(centre-reach)), min(size-1, int(centre+reach)+1)
		from = min(from, size-1)
		s := span{from: from}
		var sum float64
		for p := from; p <= to; p++ {
			d := float64(p) - centre
			k := max(0, 1-max(d, -d)/reach)
			s.w = append(s.w, float32(k))
			sum += k
		}
		if sum == 0 {
			s.w, sum = []float32{1}, 1
		}
		for p := range s.w {
			s.w[p] /= float32(sum)
		}
		list[i] = s
	}
	return list
}

// dither spreads the rounding error (Floyd-Steinberg) over the 16 gray levels
// an e-ink panel can show.
func dither(v []float32, width, height int) *image.Gray {
	out := image.NewGray(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			at := y*width + x
			level := min(15, max(0, int(v[at]/17+0.5)))
			out.SetGray(x, y, color.Gray{Y: uint8(level * 17)})
			miss := v[at] - float32(level*17)
			if x+1 < width {
				v[at+1] += miss * 7 / 16
			}
			if y+1 < height {
				if x > 0 {
					v[at+width-1] += miss * 3 / 16
				}
				v[at+width] += miss * 5 / 16
				if x+1 < width {
					v[at+width+1] += miss / 16
				}
			}
		}
	}
	return out
}
