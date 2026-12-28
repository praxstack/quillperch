package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"strings"

	"kindle-desk/panel/internal/panel"
)

// Leave room for the header. A reply that fills the buffer is rejected.
const screenReplyLimit = panel.MaxStride*panel.MaxHeight + 128

func readerPNG(data []byte) ([]byte, error) {
	header, pixels, ok := bytes.Cut(data, []byte("\n"))
	bad := refused("The Kindle reported an unsupported screen size, stride or depth.", "")
	if !ok || len(header) > 64 {
		return nil, bad
	}
	fields := strings.Fields(string(header))
	if len(fields) != 3 || fields[2] != "8" {
		return nil, bad
	}
	stride, err := strconv.Atoi(fields[1])
	if err != nil || strconv.Itoa(stride) != fields[1] {
		return nil, bad
	}
	for _, p := range panel.Sizes {
		if fields[0] != fmt.Sprintf("%d,%d", p.X, p.Y) {
			continue
		}
		if !panel.ValidStride(p.X, stride) {
			return nil, bad
		}
		if len(pixels) != stride*p.Y {
			return nil, &problem{exitUnsaved, "incomplete", "The Kindle picture was cut short.", ""}
		}
		var buf bytes.Buffer
		err = png.Encode(&buf, &image.Gray{Pix: pixels, Stride: stride, Rect: image.Rectangle{Max: p}})
		return buf.Bytes(), err
	}
	return nil, bad
}

// Screenshots must also work before the tile is installed. Send the same
// check with the command. TestScreenProbe compares it with the tile.
func screenProbe() string {
	var modes []string
	for _, p := range panel.Sizes {
		modes = append(modes, fmt.Sprintf("%dx%d", p.X, p.Y))
	}
	return `    fb=/sys/class/graphics/fb0
    # The driver may list both turns when the active mode is blank.
    screens="` + strings.Join(modes, " ") + `"
    grey="` + panel.GreyModels + `"
    check_screen() {
        [ "$(cat "$fb/bits_per_pixel")" = 8 ] && [ "$(cat "$fb/pan")" = 0,0 ] || return 1
        active=$(cat "$fb/mode") || return 1
        modes=$active
        [ -n "$modes" ] || modes=$(cat "$fb/modes") || return 1
        stride=$(cat "$fb/stride") || return 1
        virtual=$(cat "$fb/virtual_size") || return 1
        size=$(printf '%s\n' "$modes" | awk -v list="$screens" -v active="$active" -v row="$stride" -v area="$virtual" '
            !/^[A-Za-z]:[1-9][0-9]*x[1-9][0-9]*[pia]-[0-9]+$/ {bad=1}
            {
                split($0, a, /[:x]/)
                sub(/[pia]-.*/, "", a[3])
                if (a[2]+0 < a[3]+0) {
                    if (chosen && chosen != $0) bad=1
                    chosen=$0
                    w=a[2]
                    h=a[3]
                }
            }
            END {
                if (bad || !chosen || (active && chosen != active) ||
                    !index(" " list " ", " " w "x" h " ") ||
                    row !~ /^[1-9][0-9]*$/ || row%2 || row+0 < w+0 || row+0 > (w+0 > 1024 ? 2048 : 1024) ||
                    area !~ /^[1-9][0-9]*,[1-9][0-9]*$/) exit 1
                split(area, v, ",")
                if (v[1]+0 < w+0 || v[1]+0 > row+0 || v[2]+0 < h+0 || v[2]+0 > 65535) exit 1
                print w "," h
            }') || return 1
        # Seven inch colour and grey panels can report the same size.
        if [ "$size" = ` + fmt.Sprint(panel.MaxWidth, ",", panel.MaxHeight) + ` ]; then
            code=$(cut -c4-6 /proc/usid) || return 1
            case " $grey " in *" $code "*) ;; *) return 1;; esac
        fi
    }
`
}
