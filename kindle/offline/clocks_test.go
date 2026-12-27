package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestClockSettings(t *testing.T) {
	desk := newDesk(mergeDay)
	// Only marks are saved, never a calendar name or an event title.
	for _, bad := range []string{"Lab check", "c0123abcd ", "x0123abcd", strings.Repeat("c0123abcd ", 80) + "c0123abcd"} {
		var s fields
		deskDecode(desk, &s)
		s["hide"] = encoded(bad)
		if validDesk(encoded(s)) {
			t.Errorf("saved hide as %q", bad)
		}
	}
	for name, values := range map[string][]string{
		"slot":   {"timer", "calendar", "auto"},
		"dial":   {"classic", "numbers", "roman", "railway", "dots", "minimal", "night"},
		"digits": {"plain", "flip", "segment", "pixel"},
		"hide":   {"", "c0123abcd", "c0123abcd effffffff"},
	} {
		for _, value := range values {
			saved := deskWith(t, desk, set(name, value))
			expect(t, saved, map[string]string{name: `"` + value + `"`})
			// A device from before this setting must not be sent it.
			var h withheld
			h.limit("theme.shelf", nil)
			if parts(t, h.outgoing(saved))[name] != nil {
				t.Errorf("%s was sent to an older device", name)
			}
		}
		var s fields
		deskDecode(desk, &s)
		s[name] = encoded("sideways")
		if validDesk(encoded(s)) {
			t.Errorf("%s accepted an unknown value", name)
		}
	}
}

func TestMergeHiddenMarks(t *testing.T) {
	const a, b, c = "caaaaaaaa", "cbbbbbbbb", "ecccccccc"
	base := deskWith(t, newDesk(mergeDay), set("hide", a))
	for _, x := range []struct{ mine, theirs, want string }{
		{a + " " + b, a + " " + c, a + " " + b + " " + c},
		{"", a + " " + c, c},
		{a, a, a},
		{b, "", b},
	} {
		for _, swap := range []bool{false, true} {
			mine, theirs := deskWith(t, base, set("hide", x.mine)), deskWith(t, base, set("hide", x.theirs))
			if swap {
				mine, theirs = theirs, mine
			}
			got, _ := deskString(parts(t, mergeDesks(base, mine, theirs, edits{}, edits{}).State)["hide"])
			list := strings.Fields(got)
			slices.Sort(list)
			if strings.Join(list, " ") != x.want {
				t.Errorf("%q and %q gave %q, want %q", x.mine, x.theirs, got, x.want)
			}
		}
	}
	full := func(kind string) string {
		list := []string{}
		for i := range maxHidden {
			list = append(list, fmt.Sprintf("%s%08x", kind, i))
		}
		return strings.Join(list, " ")
	}
	joined := mergeDesks(base, deskWith(t, base, set("hide", full("c"))), deskWith(t, base, set("hide", full("e"))), edits{}, edits{}).State
	got, _ := deskString(parts(t, joined)["hide"])
	if n := len(strings.Fields(got)); n != maxHidden || !validDesk(joined) || strings.Count(got, "c0") < maxHidden-1 {
		t.Errorf("a full list became %d marks", n)
	}
	// The newest choice survives a full list, whichever device made it.
	for _, swap := range []bool{false, true} {
		mine, theirs := deskWith(t, base, set("hide", full("e"))), deskWith(t, base, set("hide", c))
		x, y := edits{Ms: map[string]int64{"hide": 1}}, edits{Ms: map[string]int64{"hide": 2}}
		if swap {
			mine, theirs, x, y = theirs, mine, y, x
		}
		if got, _ := deskString(parts(t, mergeDesks(base, mine, theirs, x, y).State)["hide"]); !strings.Contains(got, c) {
			t.Error("a full list dropped the newest choice")
		}
	}
}
