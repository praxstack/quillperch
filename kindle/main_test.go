package main

import (
	"testing"
	"time"
)

func TestDeskEndsWhereTheKeyboardStarts(t *testing.T) {
	for _, c := range []struct {
		name string
		top  int16
		want uint32
	}{
		{"L:KB_N:keyboard_DM:KB_KBS:S_LanH:275", 525, 525},
		{"L:KB_N:keyboard_DM:KB_KBS:H_LanH:275", 525, 800},
		{"L:KB_N:keyboard_DM:KB_KBS:S_LanH:275", 0, 0},
	} {
		if got := fit([]byte(c.name), c.top, 800); got != c.want {
			t.Errorf("%s %d: %d", c.name, c.top, got)
		}
	}
}

func TestMatchesOnlyTheRequestedDesk(t *testing.T) {
	browser, runner := []byte("chromium-kindle_browser\x00Chromium\x00"), []byte("mesquite\x00Mesquite\x00")
	desk, store := []byte("L:A_N:application_PC:TS_ID:org.pixelcompanion.desk"), []byte("L:A_N:application_ID:com.lab126.store")
	for _, c := range []struct {
		app         bool
		class, name []byte
		want        bool
	}{
		{true, runner, desk, true},
		{true, runner, store, false},
		{true, browser, desk, false},
		{false, browser, store, true},
		{false, runner, desk, false},
	} {
		if matches(c.app, c.class, c.name) != c.want {
			t.Errorf("%v %s %s", c.app, c.class, c.name)
		}
	}
}

func TestTopBarCoversDesk(t *testing.T) {
	const bar, status = "L:C_N:searchBar_A:kppTopChrome_", "L:C_N:titleBar_PAIRID:JunoStatusBarWindow_"
	const home, desk = "L:A_N:application_A:KPPMainApp_", "L:A_N:application_PC:TS_ID:org.pixelcompanion.desk"
	const hidden, open = "L:KB_N:keyboard_DM:KB_KBS:H_", "L:KB_N:keyboard_DM:KB_KBS:S_"
	for _, tc := range []struct {
		name  string
		y     int16
		stack []string
		want  bool
	}{
		{"after sleep", 0, []string{hidden, home, desk, status, bar}, true},
		{"desk on top", 0, []string{hidden, home, status, bar, desk}, false},
		{"desk leaving", 120, []string{home, desk, status, bar}, false},
		{"no desk", 0, []string{home, status, bar}, false},
		{"no bar", 0, []string{home, desk, status}, false},
		{"another app", 0, []string{home, desk, "L:A_N:application_ID:settings", status, bar}, false},
		{"home in front", 0, []string{desk, home, status, bar}, false},
		{"a dialog", 0, []string{home, desk, "L:D_N:dialog_", status, bar}, false},
		{"hidden keyboard", 0, []string{home, desk, hidden, status, bar}, true},
		{"typing", 0, []string{home, desk, open, status, bar}, false},
		{"app above the bar", 0, []string{home, desk, status, bar, "L:A_N:application_ID:settings"}, true},
	} {
		place, names := -1, [][]byte{}
		for i, name := range tc.stack {
			names = append(names, []byte(name))
			if name == desk {
				place = i
			}
		}
		if got := covered(names, place, tc.y); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestMovesAreLimited(t *testing.T) {
	l, now, moved := &limit{}, time.Now(), 0
	for i := 0; i < 1000; i++ {
		if l.allow(now.Add(time.Duration(i) * time.Millisecond)) {
			moved++
		}
	}
	if moved != 3 || !l.allow(now.Add(11*time.Second)) {
		t.Fatal(moved)
	}
}
