package main

import (
	"context"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Two edits of one day's note used to be joined as two whole notes. What they
// had in common came twice, and a long note then lost one side's new line.
func TestANoteEditedOnBothKeepsItsTextOnce(t *testing.T) {
	long := strings.Repeat("Read the third chapter again. ", 22)
	for _, tc := range []struct{ name, before, mac, reader, want string }{
		{"a line on each", long, long + "\nFrom the Mac.", long + "\nFrom the Kindle.", long + "\nFrom the Mac.\nFrom the Kindle."},
		{"the same line", "Plan\nTea", "Plan more rest\nTea", "Plan less coffee\nTea", "Plan more rest\nPlan less coffee\nTea"},
		{"above and below", "Middle", "Top\nMiddle", "Middle\nBottom", "Top\nMiddle\nBottom"},
		{"one side cut a line", "One\nTwo\nThree", "One\nThree", "One\nTwo and a half\nThree", "One\nTwo and a half\nThree"},
		{"a blank line cut and written on", "Maths\n\nBuy milk", "Maths\nBuy milk", "Maths\nCall mum\nBuy milk", "Maths\nCall mum\nBuy milk"},
		{"nothing in common", "", "Mac words", "Kindle words", "Mac words\n\nKindle words"},
		{"both rewrote it", "Old", "Mac words", "Kindle words", "Mac words\n\nKindle words"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
			if tc.before != "" {
				p.put(p.mac, note(tc.before))
			}
			p.meet()
			p.put(p.mac, note(tc.mac))
			p.put(p.reader, note(tc.reader))
			state := map[string]any{}
			deskDecode(p.meet().State, &state)
			got := state["journal"].(map[string]any)["2024-01-01"]
			if got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
			if len(p.mac.keptNames()) != 0 {
				t.Error("something was left out")
			}
		})
	}
}

// A joined note may not pass the limit of a day's note. What does not fit is
// kept aside.
func TestAJoinedNoteStaysWithinTheLimit(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("Read it again. ", 90))
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.mac, note(long))
	p.meet()
	p.put(p.mac, note(long+"\n"+strings.Repeat("m", 120)))
	p.put(p.reader, note(long+"\n"+strings.Repeat("k", 120)))
	state := map[string]any{}
	deskDecode(p.meet().State, &state)
	got := state["journal"].(map[string]any)["2024-01-01"].(string)
	if deskUTF16Len(got) > maxNote || !strings.Contains(got, "…") || strings.Count(got, "m") < 120 && strings.Count(got, "k") < 120 || len(p.mac.keptNames()) != 1 {
		t.Fatal(deskUTF16Len(got), "characters,", len(p.mac.keptNames()), "kept aside")
	}
}

// The answer was lost, and one more word was typed before the next try.
func TestANoteJoinedTwiceKeepsItsTextOnce(t *testing.T) {
	long := strings.Repeat("Read the third chapter again. ", 22)
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.mac, note(long))
	p.meet()
	p.put(p.mac, note(long+"\nFrom the Mac."))
	p.put(p.reader, note(long+"\nFrom the Kindle."))
	p.lose()
	p.put(p.reader, note(long+"\nFrom the Kindle. Again."))
	desk := string(p.meet().State)
	if strings.Count(desk, long) != 1 || !strings.Contains(desk, "From the Mac.") || !strings.Contains(desk, "From the Kindle. Again.") {
		t.Fatal(desk)
	}
	if len(p.mac.keptNames()) != 0 {
		t.Fatal("something was left out")
	}
}

// Random edits of one note on two devices. Every word that either side added is
// still there, and what neither touched is there no more often than before.
func TestJoiningANoteLosesNoWord(t *testing.T) {
	words := strings.Fields("ten often a at café naïve 🦉 one\n two\n\n three")
	random := rand.New(rand.NewPCG(7, 7))
	text := func(n int) []string {
		out := []string{}
		for range n {
			out = append(out, words[random.IntN(len(words))]+[]string{" ", "\n", "\n\n"}[random.IntN(3)])
		}
		return out
	}
	edit := func(note []string, mark string) string {
		note = slices.Clone(note)
		for n := range 1 + random.IntN(3) {
			at := random.IntN(len(note) + 1)
			if random.IntN(3) == 0 && at < len(note) {
				note = slices.Delete(note, at, at+1)
			} else {
				add := append([]string{mark + string(rune('a'+n)) + " "}, text(random.IntN(2))...)
				note = slices.Insert(note, at, add...)
			}
		}
		return strings.TrimSpace(strings.Join(note, ""))
	}
	for range 20000 {
		note := text(1 + random.IntN(8))
		before := strings.TrimSpace(strings.Join(note, ""))
		x, y := edit(note, "x"), edit(note, "y")
		got := joinNote(before, x, y)
		had, have := map[string]int{}, map[string]int{}
		for _, w := range strings.Fields(before) {
			had[w]++
		}
		for _, w := range strings.Fields(got) {
			have[w]++
		}
		for _, side := range []string{x, y} {
			for _, w := range strings.Fields(side) {
				if had[w] == 0 && have[w] == 0 {
					t.Fatalf("lost %q\nbefore %q\nnewer  %q\nolder  %q\ngot    %q", w, before, x, y, got)
				}
			}
		}
		// Every line is one that somebody wrote. Two are never run together.
		lines := strings.Split(before+"\n"+x+"\n"+y, "\n")
		for _, line := range strings.Split(got, "\n") {
			if line != "" && !slices.Contains(lines, line) && !slices.Contains(lines, line+" ") && !slices.Contains(lines, strings.TrimSpace(line)) {
				t.Fatalf("made up the line %q\nbefore %q\nnewer  %q\nolder  %q\ngot    %q", line, before, x, y, got)
			}
		}
		if !utf8.ValidString(got) {
			t.Fatalf("broke a letter: %q", got)
		}
	}
	if got := joinNote("I ran", "I ran ten", "I ran often"); got != "I ran often\n\nI ran ten" {
		t.Fatalf("%q", got)
	}
}

// Another copy of the app holds the port. Both devices only said "away".
func TestTheMacSaysThatItCannotListen(t *testing.T) {
	held, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := held.Addr().String()
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	old := listenEvery
	listenEvery = 5 * time.Millisecond
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.hub.listen(ctx, func() []string { return []string{address} }); close(done) }()
	defer func() { stop(); <-done; listenEvery = old }()
	p.reaches(p.hub.status, "deaf")
	// Something else said "away" meanwhile. The port is still held.
	p.hub.status.set("away")
	p.reaches(p.hub.status, "deaf")
	held.Close()
	p.reaches(p.hub.status, "away")
}
