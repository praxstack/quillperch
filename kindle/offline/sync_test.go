package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

type syncPair struct {
	t            *testing.T
	mac, reader  *app
	macPeer      *peer
	readerPeer   *peer
	hub          *hub
	twin         *twin
	stopHub      func()
	address      string
	macDir, rDir string
}

func openDesk(t *testing.T, dir string, initial []byte) *app {
	t.Helper()
	db, err := store.Open(dir)
	if initial != nil {
		db, err = store.Create(dir, initial)
	}
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	a.dir, a.grant = dir, ""
	return a
}

func newSyncPair(t *testing.T, mac, reader []byte) *syncPair {
	t.Helper()
	p := &syncPair{t: t, macDir: filepath.Join(privateRoot(t), "mac"), rDir: filepath.Join(privateRoot(t), "reader")}
	p.macPeer, p.readerPeer = pairFixture(t)
	p.mac, p.reader = openDesk(t, p.macDir, mac), openDesk(t, p.rDir, reader)
	p.startHub()
	p.startTwin()
	return p
}

func (p *syncPair) startHub() {
	p.hub = newHub(p.mac, p.macPeer, &syncStatus{a: p.mac, state: "away"})
	listen := p.address
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	p.address, p.stopHub = serveFixture(p.t, p.hub.server(), listen)
	if err := saveAddresses(p.readerPeer.home, []string{p.address}); err != nil {
		p.t.Fatal(err)
	}
}
func (p *syncPair) startTwin() {
	p.twin = newTwin(p.reader, p.readerPeer, &syncStatus{a: p.reader, state: "away"})
}
func (p *syncPair) restartHub() {
	p.stopHub()
	p.mac = openDesk(p.t, p.macDir, nil)
	p.startHub()
}
func (p *syncPair) restartTwin() {
	p.twin.link.CloseIdleConnections()
	p.reader = openDesk(p.t, p.rDir, nil)
	p.startTwin()
}

func (p *syncPair) desk(a *app) deskCopy {
	r, err := a.current()
	if err != nil {
		p.t.Fatal(err)
	}
	return shared(r.State)
}

// meet runs rounds until both desks are the same and nothing is left to send.
func (p *syncPair) meet() deskCopy {
	p.t.Helper()
	p.twin.loseReply = nil
	for i := 0; i < 6; i++ {
		if err := p.twin.round(context.Background()); err != nil {
			p.t.Fatal("round", i, err)
		}
		if p.desk(p.mac).ID == p.desk(p.reader).ID && p.twin.s.file.Link.Base == p.desk(p.reader).ID {
			return p.desk(p.mac)
		}
	}
	p.t.Fatalf("no agreement\n%s\n%s", p.desk(p.mac).State, p.desk(p.reader).State)
	return deskCopy{}
}

func edit(t *testing.T, a *app, ops ...fields) {
	t.Helper()
	if _, err := a.apply(ops); err != nil {
		t.Fatal(err, string(encoded(ops)))
	}
}

func TestOfflineEditsMeet(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	day := encoded(deskToday())
	note := func(text string) fields {
		return fields{"kind": encoded("SaveNote"), "name": day, "value": encoded(text)}
	}
	p.stopHub()
	edit(t, p.mac, set("pet", "owl"), set("theme", "press"), note("Mac"))
	time.Sleep(5 * time.Millisecond)
	edit(t, p.reader, set("face", "digital"), set("theme", "quiet"), note("Kindle"),
		fields{"kind": encoded("SaveDraft"), "name": encoded("card"), "value": json.RawMessage(`{"q":"half","a":""}`)})
	if p.twin.round(context.Background()) == nil {
		t.Fatal("round without a Mac")
	}
	p.restartHub()
	got := p.meet()
	expect(t, got.State, map[string]string{"pet": `"owl"`, "face": `"digital"`, "journal": string(encoded(map[string]string{deskToday(): "Mac\n\nKindle"}))})
	for a, want := range map[*app]bool{p.mac: false, p.reader: true} {
		r, _ := a.current()
		if strings.Contains(string(r.State), "half") != want {
			t.Fatal("a draft left its device")
		}
	}
}

func TestOpeningADeskIsNotAnEdit(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	edit(t, p.mac, set("theme", "press"))
	p.hub.s.observe()
	p.hub.s.remember()
	time.Sleep(5 * time.Millisecond)
	edit(t, p.reader, set("theme", "quiet"))
	time.Sleep(5 * time.Millisecond)
	p.restartHub()
	p.hub.s.observe()
	edit(t, p.mac, fields{"kind": encoded("SampleClock"), "value": encoded(time.Now().UnixMilli())})
	expect(t, p.meet().State, map[string]string{"theme": `"quiet"`})
}

func TestLiveEditsCrossBothWays(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.twin.run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	arrives := func(a *app, text string) time.Duration {
		started := time.Now()
		for time.Since(started) < 5*time.Second {
			next := a.changed()
			if r, err := a.current(); err == nil && strings.Contains(string(r.State), text) {
				return time.Since(started)
			}
			select {
			case <-next:
			case <-time.After(time.Second):
			}
		}
		t.Fatal("never arrived", text)
		return 0
	}
	for deadline := time.Now().Add(5 * time.Second); p.twin.status.apart(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
	}
	var slowest [2]time.Duration
	for i := 0; i < 10; i++ {
		time.Sleep(20 * time.Millisecond)
		for side, pair := range [][2]*app{{p.mac, p.reader}, {p.reader, p.mac}} {
			text := fmt.Sprintf("edit %d %d", side, i)
			edit(t, pair[0], fields{"kind": encoded("SetPriority"), "index": encoded(side), "value": encoded(text), "day": encoded(deskToday())})
			slowest[side] = max(slowest[side], arrives(pair[1], text))
		}
	}
	t.Logf("slowest of 10: Mac to reader %v, reader to Mac %v", slowest[0], slowest[1])
	if slowest[0] > 2*time.Second || slowest[1] > 2*time.Second {
		t.Fatal("too slow", slowest)
	}
	// The Mac goes away and comes back on the same address.
	p.stopHub()
	edit(t, p.reader, set("pet", "rabbit"))
	for deadline := time.Now().Add(8 * time.Second); !p.twin.status.apart(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("absence unnoticed")
		}
	}
	p.mac = openDesk(t, p.macDir, nil)
	p.startHub()
	started := time.Now()
	for time.Since(started) < 10*time.Second && !strings.Contains(string(p.desk(p.mac).State), `"rabbit"`) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(string(p.desk(p.mac).State), `"rabbit"`) {
		t.Fatal("did not catch up")
	}
}

// Random edits on both sides, with lost answers and restarts at any point.
// Nothing may be lost, doubled or brought back.
func TestSyncSurvivesFaults(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		rng := rand.New(rand.NewSource(seed))
		start := newDesk(mergeDay)
		p := newSyncPair(t, start, start)
		p.meet()
		unique := 0
		names := func(state json.RawMessage) map[string]bool {
			var m fields
			deskDecode(state, &m)
			found := map[string]bool{}
			for _, key := range []string{"events", "myQuotes"} {
				for _, row := range rowsOf(m[key]) {
					found[key+rowID(row)] = true
				}
			}
			for _, card := range rowsOf(m["extra"]) {
				found[string(canonicalState(card))] = true
			}
			return found
		}
		expected := map[string]bool{}
		change := func() {
			a := p.mac
			if rng.Intn(2) == 0 {
				a = p.reader
			}
			if _, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
				next := randomEdit(rng, state, &unique)
				before, after := names(state), names(next)
				for name := range after {
					if !before[name] {
						expected[name] = true
					}
				}
				for name := range before {
					if !after[name] {
						delete(expected, name)
					}
				}
				return next, nil
			}); err != nil {
				t.Fatal(seed, err)
			}
		}
		for step := 0; step < 60; step++ {
			switch n := rng.Intn(10); {
			case n < 6:
				change()
			case n == 6:
				p.restartHub()
			case n == 7:
				p.restartTwin()
			default:
				lose := rng.Intn(2) == 0
				p.twin.loseReply = func() bool {
					// Edits also land while the answer is on its way.
					for i := rng.Intn(3); i > 0; i-- {
						change()
					}
					return lose
				}
				_ = p.twin.round(context.Background())
			}
		}
		got := names(p.meet().State)
		for name := range expected {
			if !got[name] {
				t.Errorf("seed %d lost %s", seed, name)
			}
		}
		for name := range got {
			if !expected[name] {
				t.Errorf("seed %d brought back %s", seed, name)
			}
		}
		var m fields
		var cards []json.RawMessage
		deskDecode(p.desk(p.mac).State, &m)
		deskDecode(m["extra"], &cards)
		for i := range cards {
			for j := range cards[:i] {
				if same(cards[i], cards[j]) {
					t.Errorf("seed %d doubled a card", seed)
				}
			}
		}
		p.stopHub()
	}
}

func TestTimerFinishedOnBothWithLostAnswer(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	end := mergeDay.UnixMilli()
	raw := func(a *app, ops ...fields) {
		if _, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
			next, ok := applyEdits(state, ops)
			if !ok {
				return nil, errEdit
			}
			return next, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	finish := []fields{{"kind": encoded("SampleClock"), "value": encoded(end)}, timerOp("Finish", 0, 0, 25, false, "2024-01-01")}
	raw(p.mac, timerOp("Start", end, 1500, 25, true, ""))
	p.meet()
	raw(p.reader, finish...)
	raw(p.mac, finish...)
	p.twin.loseReply = func() bool { return true }
	for i := 0; i < 3; i++ {
		if p.twin.round(context.Background()) == nil {
			t.Fatal("answer was not lost")
		}
	}
	p.restartHub()
	expect(t, p.meet().State, map[string]string{"history": `{"2024-01-01":25}`, "count": "1"})
}

func TestInterruptedSaves(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	// Written before a save that never happened: the old link still holds.
	before := p.twin.s.file
	broken := before
	next := before.Link
	next.Base = strings.Repeat("a", 64)
	r, _ := p.reader.current()
	broken.Next, broken.Seq, broken.Digest = &next, r.Sequence+1, strings.Repeat("b", 64)
	if err := p.twin.s.save(broken); err != nil {
		t.Fatal(err)
	}
	p.restartTwin()
	if _, err := p.twin.s.settle(); err != nil || p.twin.s.file.Link.Base != before.Link.Base {
		t.Fatal("followed a save that never landed")
	}
	// Written before a save that did land: the new link counts.
	edit(t, p.mac, set("pet", "owl"))
	p.meet()
	raw, _ := os.ReadFile(p.twin.s.path("sync.json"))
	if !bytes.Contains(raw, []byte(`"next"`)) {
		t.Fatal("no note was written before the save")
	}
	base := p.twin.s.file.Link.Base
	p.restartTwin()
	if _, err := p.twin.s.settle(); err != nil || p.twin.s.file.Link.Base != base {
		t.Fatal("forgot a save that landed")
	}
	// A damaged note only costs the shared base. Nothing is lost.
	os.WriteFile(p.twin.s.path("sync.json"), []byte("{"), 0600)
	p.restartTwin()
	edit(t, p.reader, set("theme", "press"))
	expect(t, p.meet().State, map[string]string{"theme": `"press"`, "pet": `"owl"`})
}

func TestRestoredDeskMergesInsteadOfReplacing(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	edit(t, p.mac, fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(1)})
	edit(t, p.reader, fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(2)})
	p.meet()
	// Another desk opens on the Mac, with its own history.
	p.stopHub()
	p.macDir = filepath.Join(privateRoot(t), "restored")
	p.mac = openDesk(t, p.macDir, newDesk(time.Now()))
	edit(t, p.mac, fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(3)})
	p.startHub()
	var m fields
	deskDecode(p.meet().State, &m)
	if n := len(rowsOf(m["events"])); n != 3 {
		t.Fatal("events after a restore:", n)
	}
	// The reader's desk is swapped in place. Its old link must not be used.
	link := p.twin.s.file
	p.rDir = filepath.Join(privateRoot(t), "swapped")
	p.reader = openDesk(t, p.rDir, newDesk(time.Now()))
	edit(t, p.reader, set("pet", "rabbit"))
	p.startTwin()
	if p.twin.s.save(link) != nil {
		t.Fatal("fixture")
	}
	p.startTwin()
	deskDecode(p.meet().State, &m)
	if n := len(rowsOf(m["events"])); n != 3 || !deskEnum(m["pet"], "rabbit") {
		t.Fatal("events after a swap:", n)
	}
}

func testPicture(shade uint8) []byte {
	img := image.NewGray(image.Rect(0, 0, 60, 80))
	for i := range img.Pix {
		img.Pix[i] = shade + uint8(i%7)
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestPicturesAndAgendaTravel(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	wall := func(a *app, data []byte, name string) string {
		id, err := putAsset(a.dir, data)
		if err != nil {
			t.Fatal(err)
		}
		edit(t, a, fields{"kind": encoded("AddWallpaper"), "value": encoded(map[string]string{"id": id, "name": name})})
		return id
	}
	first, second := wall(p.mac, testPicture(10), "Mac"), wall(p.reader, testPicture(90), "Reader")
	feed := agendaDoc(deskNow().Unix())
	if err := acceptAgenda(p.macDir, []byte(feed)); err != nil {
		t.Fatal(err)
	}
	p.meet()
	for _, a := range []*app{p.mac, p.reader} {
		for _, id := range []string{first, second} {
			if _, err := getAsset(a.dir, id); err != nil {
				t.Fatal("missing picture", id[:6])
			}
		}
	}
	if got, _ := os.ReadFile(filepath.Join(p.rDir, "agenda.json")); string(got) != feed {
		t.Fatal("agenda", string(got))
	}
	os.Remove(filepath.Join(p.macDir, "agenda.json"))
	p.twin.round(context.Background())
	if _, err := os.Stat(filepath.Join(p.rDir, "agenda.json")); !os.IsNotExist(err) {
		t.Fatal("agenda stayed after sharing ended")
	}
	// Uploads are limited to pictures this desk asks for, under their own name.
	other := testPicture(200)
	for _, id := range []string{fingerprint(other), first, "../state.A"} {
		if _, code, err := p.twin.fetch(context.Background(), "PUT", "/v2/sync/asset/"+id, other, 0); err == nil && code/100 == 2 {
			t.Fatal("accepted", id)
		}
	}
	var colour bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	png.Encode(&colour, img)
	id := fingerprint(colour.Bytes())
	edit(t, p.mac, fields{"kind": encoded("AddWallpaper"), "value": encoded(map[string]string{"id": id, "name": "Colour"})})
	if _, code, err := p.twin.fetch(context.Background(), "PUT", "/v2/sync/asset/"+id, colour.Bytes(), 0); err != nil || code != 422 {
		t.Fatal("accepted a colour picture", code, err)
	}
}

func TestClockDisagreementWaits(t *testing.T) {
	today := time.Now().Format(time.DateOnly)
	ahead := func(days int, extra string) []byte {
		day := time.Now().AddDate(0, 0, days).Format(time.DateOnly)
		return []byte(strings.Replace(string(newDesk(time.Now())), `"day":"`+today+`"`, `"day":"`+day+`"`+extra, 1))
	}
	back := fmt.Sprintf(`,"lastTrustedMs":%d`, time.Now().Add(time.Hour).UnixMilli())
	for name, odd := range map[string][]byte{"two days ahead": ahead(2, ""), "a clock that went back": ahead(1, back)} {
		p := newSyncPair(t, newDesk(time.Now()), odd)
		if err := p.twin.round(context.Background()); !errors.Is(err, errClock) {
			t.Fatal("sent", name, err)
		}
		p = newSyncPair(t, odd, newDesk(time.Now()))
		if err := p.twin.round(context.Background()); !errors.Is(err, errClock) {
			t.Fatal("took", name, err)
		}
		if day, _ := deskString(noteState(t, p.reader)["day"]); day != today {
			t.Fatal("day moved early after", name, day)
		}
	}
	// A flight west leaves one desk a day ahead. The two still meet.
	p := newSyncPair(t, newDesk(time.Now()), ahead(1, ""))
	p.meet()
	one, _ := deskString(noteState(t, p.mac)["day"])
	if two, _ := deskString(noteState(t, p.reader)["day"]); one != two {
		t.Fatal("two days after a flight", one, two)
	}
	p = newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	q := syncRequest{Session: strings.Repeat("0", 32), Turn: 1, Now: time.Now().UnixMilli() - 3600000, ID: p.desk(p.reader).ID, State: p.desk(p.reader).State}
	if _, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(q), 1000); err != nil || code != http.StatusTooEarly {
		t.Fatal("clock difference accepted", code, err)
	}
}

func TestOvertakenRequestIsRefused(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	old := p.desk(p.reader)
	p.meet()
	edit(t, p.reader, set("pet", "owl"))
	p.meet()
	late := syncRequest{Session: p.twin.session, Turn: 1, Now: time.Now().UnixMilli(), Base: old.ID, ID: old.ID, State: old.State}
	if _, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(late), 1000); err != nil || code != http.StatusGone {
		t.Fatal("late request answered", code, err)
	}
	p.restartTwin()
	p.meet()
	late.Turn = 99
	if _, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(late), 1000); err != nil || code != http.StatusGone {
		t.Fatal("request from an ended session answered", code, err)
	}
	expect(t, p.desk(p.mac).State, map[string]string{"pet": `"owl"`})
}

func TestReaderFindsTheMac(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	other, _ := pairFixture(t)
	impostor, _ := serveFixture(t, newHub(p.mac, other, &syncStatus{a: p.mac}).server(), "127.0.0.1:0")
	ln, _ := net.Listen("tcp4", "127.0.0.1:0")
	nobody := ln.Addr().String()
	ln.Close()
	if err := saveAddresses(p.readerPeer.home, []string{nobody, impostor, p.address, "some-mac.local:9444"}); err != nil {
		t.Fatal(err)
	}
	conn, at, err := p.readerPeer.reach(context.Background(), loadAddresses(p.readerPeer.home))
	if err != nil || at != p.address {
		t.Fatal(at, err)
	}
	conn.Close()
	p.meet()
	saved := loadAddresses(p.readerPeer.home)
	if !slices.Contains(saved, "some-mac.local:9444") || !slices.Contains(saved, p.address) {
		t.Fatal("addresses", saved)
	}
	for _, bad := range [][]string{{"8.8.8.8:9444"}, {"mac.example.com:9444"}, {"192.168.1.2"}, {}, {"-x.local:9444"}} {
		if saveAddresses(p.readerPeer.home, bad) == nil {
			t.Error("accepted", bad)
		}
	}
	if forgetPeer(p.readerPeer.home) != nil || p.twin.round(context.Background()) == nil {
		t.Fatal("sync after unpairing")
	}
	// Only the desk copied before the first meeting stays.
	if !onlyCopies(p.readerPeer.home) || len(copiesIn(t, p.readerPeer.home)) != 1 {
		t.Fatal("identity left behind")
	}
}

func TestNameQuestion(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		buf := make([]byte, 1500)
		n, from, err := server.ReadFromUDP(buf)
		if err != nil {
			return
		}
		reply := append([]byte{}, buf[:n]...)
		reply[2] = 0x84
		binary.BigEndian.PutUint16(reply[6:], 1)
		reply = append(reply, 0xC0, 12, 0, 1, 0x80, 1, 0, 0, 0, 120, 0, 4, 192, 168, 7, 9)
		server.WriteToUDP([]byte("noise"), from)
		server.WriteToUDP(reply, from)
	}()
	if got := askName(context.Background(), "desk-mac.local", server.LocalAddr().String()); len(got) != 1 || got[0] != "192.168.7.9" {
		t.Fatal(got)
	}
	// Loops and cut packets must end quietly.
	for _, packet := range [][]byte{nil, bytes.Repeat([]byte{0xC0}, 40), append([]byte{0, 0, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0}, 0xC0, 12, 0, 1, 0, 1, 0, 0, 0, 1, 0, 9)} {
		if answers(packet, "a.local") != nil {
			t.Error("read a broken packet")
		}
	}
}

// nameServer answers a name question with each address in turn, one reply each.
func nameServer(t *testing.T, asked *atomic.Int32, ips ...[4]byte) string {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := server.ReadFromUDP(buf)
			if err != nil {
				return
			}
			asked.Add(1)
			for i, ip := range ips {
				if i > 0 {
					time.Sleep(50 * time.Millisecond)
				}
				reply := append([]byte{}, buf[:n]...)
				reply[2] = 0x84
				binary.BigEndian.PutUint16(reply[6:], 1)
				reply = append(reply, 0xC0, 12, 0, 1, 0x80, 1, 0, 0, 0, 120, 0, 4)
				server.WriteToUDP(append(reply, ip[:]...), from)
			}
		}
	}()
	return server.LocalAddr().String()
}

func useNearby(t *testing.T, list ...string) {
	old := nearby
	t.Cleanup(func() { nearby = old })
	nearby = func([]netip.Prefix) []string { return list }
}

// Both devices moved and nothing known answers. The reader's firewall drops
// answers to a multicast question, so only a direct question finds the Mac.
func TestReaderAsksEachAddress(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	var asked atomic.Int32
	// Another device answers first with a wrong address.
	server := nameServer(t, &asked, [4]byte{127, 0, 0, 9}, [4]byte{127, 0, 0, 1})
	_, port, _ := net.SplitHostPort(p.address)
	known := []string{"quillperch-test-nobody.local:" + port}
	reach := func(want bool, questions int32, what string) {
		t.Helper()
		conn, at, err := p.readerPeer.reach(context.Background(), known)
		if err == nil {
			conn.Close()
		}
		if (err == nil) != want || (want && at != p.address) || asked.Load() != questions {
			t.Fatal(what, at, err, asked.Load())
		}
	}
	useNearby(t)
	reach(false, 0, "no network")
	useNearby(t, "not an address")
	began := time.Now()
	reach(false, 0, "nothing could be sent")
	if time.Since(began) > 4*time.Second {
		t.Fatal("waited for an answer to nothing", time.Since(began))
	}
	useNearby(t, "not an address", server)
	reach(true, 1, "neither of those may use up a turn")
	reach(false, 1, "asked the whole network again at once")
	p.readerPeer.asked.Store(time.Now().Add(-askEvery).UnixMilli())
	reach(true, 2, "two minutes later")
	p.readerPeer.asked.Store(time.Now().Add(time.Hour).UnixMilli())
	reach(true, 3, "after the clock went back")
	p.readerPeer.asked.Store(0)
	known = []string{"127.0.0.1:1"}
	reach(false, 3, "asked without a saved name")
	if p.readerPeer.asked.Load() != 0 {
		t.Fatal("used a turn without a saved name")
	}
}

// An edit cancels an attempt. That must end at once, and the next search comes
// soon, whether or not the Mac had answered. A stream of edits must not flood
// the network, so it does not come at once either.
func TestReaderSearchCutShort(t *testing.T) {
	for _, answers := range [][][4]byte{nil, {{127, 0, 0, 1}}} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		var asked atomic.Int32
		useNearby(t, nameServer(t, &asked, answers...), "127.0.0.1:9")
		_, port, _ := net.SplitHostPort(p.address)
		known := []string{"quillperch-test-nobody.local:" + port}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			for asked.Load() == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()
		began := time.Now()
		_, _, err := p.readerPeer.reach(ctx, known)
		// The multicast question before it takes a second and a half.
		if err == nil || time.Since(began) > 3500*time.Millisecond {
			t.Fatal(err, time.Since(began))
		}
		wait := askEvery - time.Since(time.UnixMilli(p.readerPeer.asked.Load()))
		if wait > askSoon || wait < askSoon-5*time.Second {
			t.Fatal("next search in", wait)
		}
		if _, _, err = p.readerPeer.reach(context.Background(), known); err == nil || asked.Load() != 1 {
			t.Fatal("asked again at once", asked.Load())
		}
		p.readerPeer.asked.Add(-askSoon.Milliseconds())
		conn, _, err := p.readerPeer.reach(context.Background(), known)
		if asked.Load() != 2 || (err == nil) != (answers != nil) {
			t.Fatal("next search", err, asked.Load())
		}
		if err == nil {
			conn.Close()
		} else if askEvery-time.Since(time.UnixMilli(p.readerPeer.asked.Load())) < time.Minute {
			t.Fatal("a full search with no answer must wait two minutes")
		}
	}
}

// Absent devices can block sending for seconds. The answer must still be heard.
func TestAnswerHeardWhileAsking(t *testing.T) {
	var asked atomic.Int32
	targets := []string{nameServer(t, &asked, [4]byte{192, 168, 7, 9})}
	quiet := nameServer(t, &asked)
	for range 3000 {
		targets = append(targets, quiet)
	}
	began := time.Now()
	got, sent := askNames(context.Background(), "desk-mac.local", targets, 1500*time.Millisecond)
	if !sent || len(got) != 1 || got[0] != "192.168.7.9" || time.Since(began) > 1400*time.Millisecond {
		t.Fatal(got, sent, time.Since(began))
	}
}

func TestNearbyStaysHome(t *testing.T) {
	for _, c := range []struct {
		links       []string
		count       int
		first, last string
	}{
		{nil, 0, "", ""},
		{[]string{"192.168.7.4/24"}, 253, "192.168.7.1:5353", "192.168.7.254:5353"},
		{[]string{"172.20.10.2/28"}, 13, "172.20.10.1:5353", "172.20.10.14:5353"},
		{[]string{"10.1.2.3/8"}, 253, "10.1.2.1:5353", "10.1.2.254:5353"},
		{[]string{"192.168.7.4/24", "192.168.7.9/24"}, 252, "192.168.7.1:5353", "192.168.7.254:5353"},
		{[]string{"192.168.7.4/31"}, 0, "", ""},
		{[]string{"192.168.7.4/32"}, 0, "", ""},
	} {
		var links []netip.Prefix
		for _, link := range c.links {
			links = append(links, netip.MustParsePrefix(link))
		}
		got := nearby(links)
		if len(got) != c.count || (c.count > 0 && (got[0] != c.first || got[len(got)-1] != c.last)) {
			t.Error(c.links, len(got), got)
		}
		for _, link := range links {
			if slices.Contains(got, link.Addr().String()+":5353") {
				t.Error("asks itself", link)
			}
		}
	}
}

func TestReaderKeyPlace(t *testing.T) {
	kind := func(n int64) func(string) int64 { return func(string) int64 { return n } }
	for _, dir := range []string{"/mnt/us/pixel-companion", "/var/local/other", "/var/local/pixel-companion/..", "/tmp/pixel-companion"} {
		if readerKeyPlace(dir, kind(extVolume)) {
			t.Error("allowed", dir)
		}
	}
	if readerKeyPlace(readerHome, kind(0x4d44)) || readerKeyPlace(readerHome, kind(extVolume)) != (os.Geteuid() == 0) {
		t.Error("the volume or the owner was not checked")
	}
}

func TestPageHearsSyncState(t *testing.T) {
	a := liveApp(t)
	status := &syncStatus{a: a, state: "away"}
	a.peerStatus = status.get
	got := make(chan string)
	go func() { got <- call(a, "POST", "/v2/changes", a.write, []byte("1 away")).Body.String() }()
	time.Sleep(50 * time.Millisecond)
	status.set("connected")
	select {
	case body := <-got:
		if !strings.Contains(body, `"peer":"connected"`) || !strings.Contains(body, `"revision":"1"`) {
			t.Fatal(body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("page was not told")
	}
}

func TestRememberOnlyPinnedSyncAddress(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	path := filepath.Join(filepath.Dir(p.macPeer.home), "reader-ip")
	legacy := filepath.Join(p.macPeer.home, "reader-ip")
	if err := os.WriteFile(legacy, []byte("192.168.10.20"), 0600); err != nil {
		t.Fatal(err)
	}
	p.restartHub()
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("old address still blocks unpairing after downgrade")
	}
	s := p.hub.server()
	s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.168.10.42:54321"
		p.hub.ServeHTTP(w, r)
	})
	addr, _ := serveFixture(t, s, "127.0.0.1:0")
	_, other := pairFixture(t)
	// Trust this server, but send an unpaired client certificate.
	bad := p.readerPeer.config.Clone()
	bad.Certificates = other.config.Certificates
	for _, paired := range []bool{false, true} {
		cfg := bad
		if paired {
			cfg = p.readerPeer.config
		}
		client := http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 3 * time.Second}
		req, _ := http.NewRequest("POST", "https://"+addr+"/v2/sync", strings.NewReader("{}"))
		req.Host = macName
		req.Header.Set("X-Forwarded-For", "192.168.10.10")
		resp, err := client.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		client.CloseIdleConnections()
		got, e := os.ReadFile(path)
		if !paired {
			if err == nil || !os.IsNotExist(e) {
				t.Fatal("learned from unpaired connection", err, e)
			}
		} else if err != nil || e != nil || strings.TrimSpace(string(got)) != "192.168.10.42" {
			t.Fatal("missing verified address", err, e, string(got))
		}
	}
	if forgetPeer(p.macPeer.home) != nil {
		t.Fatal("failed to remove address on unpair")
	}
	for _, file := range []string{path, legacy} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("address left after unpair", file, err)
		}
	}
}
