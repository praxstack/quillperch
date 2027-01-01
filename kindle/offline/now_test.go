package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOldLinkLook(t *testing.T) {
	const features = "captures,pins,cardSources,step0,step1,step2,step3,restartDay,nowIndex,keepGoing,view.now,theme.shelf,theme.type,slot,dial,digits,hide,pet.fox,pet.bear,pet.penguin,pet.frog,agendaMore"
	for _, role := range []string{"hub", "reader"} {
		for _, tc := range [][2]string{{"shelf"}, {"type"}, {"shelf", "edited"}, {"type", "full"}} {
			theme, since := tc[0], tc[1]
			t.Run(role+"/"+theme+since, func(t *testing.T) {
				p := &syncPair{t: t, macDir: filepath.Join(privateRoot(t), "mac"), rDir: filepath.Join(privateRoot(t), "reader")}
				p.macPeer, p.readerPeer = pairFixture(t)
				open := func(initial []byte, header string) {
					p.mac, p.reader = openDesk(t, p.macDir, initial), openDesk(t, p.rDir, initial)
					h := newHub(p.mac, p.macPeer, &syncStatus{a: p.mac, state: "away"})
					p.hub = h
					p.startTwin()
					server := h.server()
					if role == "hub" {
						server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							r.Header.Set(featuresHeader, header)
							h.ServeHTTP(w, r)
						})
					}
					tr := &http.Transport{DialContext: pipeDial(t, server), TLSClientConfig: p.readerPeer.config.Clone()}
					t.Cleanup(tr.CloseIdleConnections)
					p.twin.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
						resp, err := tr.RoundTrip(r)
						if err == nil && role == "reader" {
							resp.Header.Set(featuresHeader, header)
						}
						return resp, err
					})
				}
				var thoughts []fields
				if since == "full" {
					for i := range 99 {
						thoughts = append(thoughts, captureAdd(i+1, "thought"))
					}
				}
				open(deskWith(t, newDesk(mergeDay), thoughts...), announced)
				edit(t, p.mac, set("theme", "quiet"))
				p.meet()
				edit(t, p.mac, set("theme", theme))
				if since == "full" {
					// Each keeps its own hundredth, so neither desk is the agreed one.
					edit(t, p.mac, captureAdd(100, "Mac"))
					edit(t, p.reader, captureAdd(101, "reader"))
					p.rounds(3)
				} else {
					p.meet()
				}
				m := parts(t, stateOf(t, p.reader))
				if !same(m["theme"], encoded(theme)) {
					t.Fatal("no agreement on the look")
				}
				if since == "edited" {
					edit(t, p.reader, setTask(1, "Offline", "2024-01-01"))
					p.twin.s.observe()
				}
				// 31da4dd kept only ordinary choices. Keep the actual save
				// marks and IDs. Only the hub stored Sent and Seen.
				for _, s := range []*syncState{p.hub.s, p.twin.s} {
					s.remember()
					link := s.file.Link
					link.Last, link.Choices = fields{"theme": encoded("quiet"), "pet": m["pet"]}, ""
					if err := replaceFile(s.path("sync.json"), encoded(syncFile{Version: 1, Link: link})); err != nil {
						t.Fatal(err)
					}
				}
				open(nil, features)
				holder, older := p.mac, p.reader
				if role == "reader" {
					holder, older = older, holder
				}
				edit(t, holder, set("theme", "blueprint"), setTask(0, "Shared", "2024-01-01"))
				p.rounds(2)
				expect(t, stateOf(t, holder), map[string]string{"theme": `"blueprint"`})
				tasks := `["Shared","","",""]`
				if since == "edited" {
					tasks = `["Shared","Offline","",""]`
				}
				expect(t, stateOf(t, older), map[string]string{"theme": string(encoded(theme)), "tasks": tasks})
			})
		}
	}
}

func TestOldLinkEvidence(t *testing.T) {
	_, reader := pairFixture(t)
	desk := func(theme string) deskCopy {
		return shared(deskWith(t, newDesk(mergeDay), set("theme", theme)))
	}
	for _, tc := range []struct{ base, saved, logged, more, want string }{
		{"shelf", "shelf", "type", "", "shelf"}, // only the saved desk agrees
		{"type", "shelf", "type", "", "type"},   // only the log agrees
		{"shelf", "type", "type", "", "shelf"},  // rebuilt from a look that was dropped
		{"shelf", "quiet", "quiet", "", "shelf"},
		{"shelf", "month", "month", "", "shelf"},
		{"quiet", "type", "type", "", "quiet"},
		{"press", "type", "type", "", "type"}, // no proof, so the last look chosen here
		{"press", "month", "month", "", "quiet"},
		{"press", "shelf", "shelf", "type", "type"}, // a guess never replaces a remembered look
		{"month", "month", "month", "", "quiet"},
		{"shelf", "shelf", "shelf", "type", "shelf"}, // proof does
	} {
		a := openDesk(t, filepath.Join(privateRoot(t), "desk"), newDesk(mergeDay))
		edit(t, a, set("theme", tc.saved))
		link := syncLink{Peer: fingerprint(reader.pinned), N: 1, Base: desk(tc.base).ID, Last: fields{"theme": encoded("quiet")}}
		if tc.more != "" {
			link.Last["theme.more"] = encoded(tc.more)
		}
		for name, data := range map[string]any{"sync.json": syncFile{Version: 1, Link: link}, "edited.json": editLog{Desk: desk(tc.logged)}} {
			if err := replaceFile(filepath.Join(a.dir, name), encoded(data)); err != nil {
				t.Fatal(err)
			}
		}
		c := newTwin(a, reader, &syncStatus{a: a})
		var h withheld
		h.limit("theme.shelf,theme.type", c.s.file.Link.Last)
		if !deskEnum(parts(t, h.outgoing(desk("blueprint").State))["theme"], tc.want) {
			t.Errorf("wrong fallback for %+v", tc)
		}
	}
}

// A look tried while apart and dropped again must not reach the older Mac.
func TestOldLinkDroppedLook(t *testing.T) {
	_, reader := pairFixture(t)
	for _, full := range []bool{false, true} {
		var ops []fields
		if full {
			ops = append(ops, captureAdd(1, "thought"))
		}
		a := openDesk(t, filepath.Join(privateRoot(t), "desk"), deskWith(t, newDesk(mergeDay), append(ops, set("theme", "quiet"))...))
		agreed := shared(a.db.View().Payload)
		if full {
			agreed = withoutCaptures(agreed) // each side kept its own full list
		}
		link := syncLink{Peer: fingerprint(reader.pinned), N: 1, Base: agreed.ID, Last: fields{"theme": encoded("quiet")}}
		edit(t, a, set("theme", "shelf"))
		tried := editLog{Desk: shared(a.db.View().Payload)}
		for name, data := range map[string]any{"sync.json": syncFile{Version: 1, Link: link}, "edited.json": tried} {
			if err := replaceFile(filepath.Join(a.dir, name), encoded(data)); err != nil {
				t.Fatal(err)
			}
		}
		newTwin(a, reader, &syncStatus{a: a})
		edit(t, a, set("theme", "quiet"))
		a = openDesk(t, a.dir, nil)
		c := newTwin(a, reader, &syncStatus{a: a})
		edit(t, a, set("theme", "blueprint"))
		var h withheld
		h.limit("theme.shelf,theme.type", c.s.file.Link.Last)
		expect(t, h.outgoing(stateOf(t, a)), map[string]string{"theme": `"quiet"`})
	}
}

// Agreed on one newer look, tried another while apart and went back.
func TestOldLinkTriedAnother(t *testing.T) {
	_, reader := pairFixture(t)
	for _, tc := range [][2]string{{"shelf", "type"}, {"type", "shelf"}, {"shelf", "quiet"}, {"shelf", "clean"}} {
		for _, guess := range []bool{false, true} {
			a := openDesk(t, filepath.Join(privateRoot(t), "desk"), deskWith(t, newDesk(mergeDay), set("theme", tc[0])))
			agreed := shared(a.db.View().Payload)
			link := syncLink{Peer: fingerprint(reader.pinned), N: 1, Base: agreed.ID, Last: fields{"theme": encoded("quiet"), "pet": parts(t, agreed.State)["pet"]}}
			if guess {
				link.Last["theme.more"] = encoded(tc[1]) // saved by a build that guessed
			}
			edit(t, a, set("theme", tc[1]))
			tried := editLog{Desk: shared(a.db.View().Payload)}
			for name, data := range map[string]any{"sync.json": syncFile{Version: 1, Link: link}, "edited.json": tried} {
				if err := replaceFile(filepath.Join(a.dir, name), encoded(data)); err != nil {
					t.Fatal(err)
				}
			}
			sends := func(c *twin) {
				t.Helper()
				var h withheld
				h.limit("theme.shelf,theme.type", c.s.file.Link.Last)
				expect(t, h.outgoing(deskWith(t, stateOf(t, a), set("theme", "blueprint"))), map[string]string{"theme": string(encoded(tc[0]))})
			}
			sends(newTwin(a, reader, &syncStatus{a: a}))
			edit(t, a, set("theme", tc[0]))
			a = openDesk(t, a.dir, nil)
			sends(newTwin(a, reader, &syncStatus{a: a}))
		}
	}
}

// A link made by this build has forgotten nothing, so it never guesses. An
// older link guesses once. A look tried later was not agreed either.
func TestLinkGuessesOnce(t *testing.T) {
	for _, old := range []bool{false, true} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		edit(t, p.mac, set("theme", "quiet"))
		p.meet()
		if old {
			link := p.twin.s.file.Link
			link.Choices = ""
			if err := p.twin.s.save(syncFile{Link: link}); err != nil {
				t.Fatal(err)
			}
		}
		want := `"quiet"`
		for i, theme := range []string{"shelf", "type"} {
			edit(t, p.reader, set("theme", theme), setTask(i, "Offline", "2024-01-01"))
			p.twin.s.observe()
			p.twin.s.remember()
			p.restartTwin()
			if old {
				want = `"shelf"` // the older build would have sent this one
			}
			var h withheld
			h.limit("theme.shelf,theme.type", p.twin.s.file.Link.Last)
			expect(t, h.outgoing(deskWith(t, stateOf(t, p.reader), set("theme", "blueprint"))), map[string]string{"theme": want})
		}
		p.stopHub()
	}
}

// Trying a newer pet while apart must not hide the look that was agreed.
func TestOldLinkOtherChoice(t *testing.T) {
	_, reader := pairFixture(t)
	for _, tc := range []struct {
		agreed, tried string // the look on both sides, then the look here
		want          string
	}{{"shelf", "shelf", "shelf"}, {"type", "type", "type"}, {"quiet", "shelf", "quiet"}} {
		a := openDesk(t, filepath.Join(privateRoot(t), "desk"), deskWith(t, newDesk(mergeDay), set("theme", tc.agreed)))
		agreed := shared(a.db.View().Payload)
		link := syncLink{Peer: fingerprint(reader.pinned), N: 1, Base: agreed.ID, Last: fields{"theme": encoded("quiet"), "pet": parts(t, agreed.State)["pet"]}}
		edit(t, a, set("pet", "fox"), set("theme", tc.tried))
		tried := editLog{Desk: shared(a.db.View().Payload)}
		for name, data := range map[string]any{"sync.json": syncFile{Version: 1, Link: link}, "edited.json": tried} {
			if err := replaceFile(filepath.Join(a.dir, name), encoded(data)); err != nil {
				t.Fatal(err)
			}
		}
		c := newTwin(a, reader, &syncStatus{a: a})
		edit(t, a, set("theme", "blueprint"))
		var h withheld
		h.limit("theme.shelf,theme.type", c.s.file.Link.Last)
		expect(t, h.outgoing(stateOf(t, a)), map[string]string{"theme": string(encoded(tc.want)), "pet": string(link.Last["pet"])})
	}
}

func TestNowSteps(t *testing.T) {
	base := deskWith(t, newDesk(mergeDay), set("view", "now"), set("nowIndex", 1))
	task := func(i int, title string) fields {
		return fields{"kind": encoded("SetPriority"), "index": encoded(i), "value": encoded(title), "day": encoded("2024-01-01")}
	}
	step := func(i int, title, text string) fields {
		return fields{"kind": encoded("SetNext"), "index": encoded(i), "task": encoded(title), "value": encoded(text), "day": encoded("2024-01-01")}
	}
	base = deskWith(t, base, task(0, "A"), task(1, "B"))
	one := deskWith(t, base, step(0, "A", strings.Repeat("a", 80)))
	two := deskWith(t, base, step(1, "B", "open"))
	m := parts(t, merge3(base, one, two, 2, 1))
	if m["step0"] == nil || m["step1"] == nil {
		t.Fatal("lost step")
	}
	for _, op := range []fields{step(0, "A", strings.Repeat("a", 81)), step(0, "B", "wrong"), step(2, "", "empty"), set("nowIndex", 4)} {
		if _, ok := applyEdits(base, []fields{op}); ok {
			t.Error("accepted stale or invalid step")
		}
	}
	conflict := mergeDesks(base, one, deskWith(t, base, step(0, "A", "new")), at(1), at(2))
	if len(conflict.Left) != 1 || conflict.Left[0].Text != strings.Repeat("a", 80) {
		t.Fatal("lost conflicting step")
	}
}

func TestNowFocusChoice(t *testing.T) {
	end := time.Now().UnixMilli() - 1
	five := func(k string, end int64, left int, selected bool, day string) fields {
		return with(timerOp(k, end, left, 5, selected, day), "rest", false)
	}
	base := deskWith(t, newDesk(time.Now()), five("Reset", 0, 300, true, ""), five("Start", end, 300, true, ""), sampleNow(), five("Finish", 0, 0, false, deskDay(end)))
	expect(t, base, map[string]string{"keepGoing": "true", "count": "1", "history": string(encoded(map[string]int{deskDay(end): 5}))})
	next := deskWith(t, base, timerOp("Reset", 0, 1200, 20, true, ""), timerOp("Start", end, 1200, 20, true, ""), sampleNow(), timerOp("Finish", 0, 0, 20, false, deskDay(end)))
	if parts(t, next)["keepGoing"] != nil {
		t.Fatal("stale offer")
	}
	expect(t, next, map[string]string{"count": "2", "history": string(encoded(map[string]int{deskDay(end): 25}))})
}

func TestNowOlderPeer(t *testing.T) {
	for _, mac := range []bool{true, false} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		p.meet()
		holder, other := p.mac, p.reader
		if !mac {
			holder, other = other, holder
		}
		p.legacyDesk("")
		if err := holder.updateNotes(func(s fields) error {
			s["pins"] = encoded([]pinnedNote{{"Study", "Read"}})
			s["extra"] = encoded([][]string{{"Study", "Q", "A"}})
			s["cardSources"] = encoded(map[string]int{strings.Repeat("a", 32): 0})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		edit(t, holder, set("view", "now"), captureAdd(1, "remember"), set("pet", "owl"))
		p.rounds(2)
		edit(t, other, set("theme", "press"))
		p.rounds(2)
		expect(t, stateOf(t, holder), map[string]string{"theme": `"press"`, "view": `"now"`})
		old := parts(t, stateOf(t, other))
		for _, key := range []string{"pins", "cardSources"} {
			if old[key] != nil || parts(t, stateOf(t, holder))[key] == nil {
				t.Fatal("old peer", key)
			}
		}
		if old["captures"] != nil || deskEnum(old["view"], "now") || !deskEnum(old["pet"], "owl") || !strings.Contains(string(stateOf(t, holder)), "remember") {
			t.Fatal("old peer sync")
		}
		p.restartHub()
		p.restartTwin()
		if !strings.Contains(string(p.meet().State), "remember") {
			t.Fatal("capture missing after upgrade")
		}
	}
}

// Strip advertisements in both directions and check the actual request and
// reply, including the hash. An older validator rejects the entire document.
func (p *syncPair) legacyDesk(features string) {
	p.stopHub()
	server := p.hub.server()
	check := func(raw []byte) {
		var msg struct {
			State json.RawMessage
			Edits edits
			ID    string
		}
		if json.Unmarshal(raw, &msg) != nil {
			return
		}
		for _, key := range []string{"awake", "captures", "pins", "cardSources", "step0", "step1", "step2", "step3", "nowIndex", "keepGoing", "restartDay"} {
			if _, exists := msg.Edits.Ms[key]; exists && features != key {
				p.t.Errorf("%s edit time leaked to older peer", key)
			}
		}
		if msg.State == nil {
			return
		}
		var m fields
		if !deskDecode(msg.State, &m) || shared(msg.State).ID != msg.ID {
			p.t.Error("wrong wire hash")
		}
		if features == "" && !readableBy6b4d9c7(msg.State) {
			p.t.Error("desk rejected by 6b4d9c7")
		}
		if theme, _ := deskString(m["theme"]); !slices.Contains(baseChoices["theme"], theme) && !slices.Contains(strings.Split(features, ","), "theme."+theme) {
			p.t.Error("unsupported theme on wire", theme)
		}

		if deskEnum(m["view"], "now") {
			p.t.Error("unsupported view on wire")
		}
		for _, key := range []string{"awake", "captures", "pins", "cardSources", "step0", "step1", "step2", "step3", "nowIndex", "keepGoing", "restartDay"} {
			if m[key] != nil && features != key {
				p.t.Errorf("%s leaked to older peer", key)
			}
		}
	}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(awakeHeader)
		r.Header.Del("X-Pixel-Now")
		r.Header.Set("X-Pixel-Features", features)
		body, _ := io.ReadAll(r.Body)
		check(body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		seen := httptest.NewRecorder()
		p.hub.ServeHTTP(seen, r)
		check(seen.Body.Bytes())
		seen.Header().Del(awakeHeader)
		seen.Header().Del("X-Pixel-Now")
		seen.Header().Set("X-Pixel-Features", features)
		for k, v := range seen.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(seen.Code)
		w.Write(seen.Body.Bytes())
	})
	p.address, p.stopHub = serveFixture(p.t, server, p.address)
	p.twin.link.CloseIdleConnections()
}

func TestNowViewRollback(t *testing.T) {
	for _, mac := range []bool{true, false} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		edit(t, p.mac, set("view", "clock"))
		p.meet()
		holder, other := p.mac, p.reader
		if !mac {
			holder, other = other, holder
		}
		edit(t, holder, set("view", "now"), captureAdd(1, "before"), fields{"kind": encoded("RestartShown"), "value": encoded("2024-01-01")})
		p.meet()
		// Reopen the other desk with only values its old build could save.
		_, err := other.update(func(raw json.RawMessage) (json.RawMessage, error) {
			m := parts(t, raw)
			delete(m, "captures")
			delete(m, "restartDay")
			m["view"] = encoded("clock")
			return encoded(m), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		p.legacyDesk("")
		// No local edit to force a full send on the first round.
		p.rounds(1)
		edit(t, holder, set("pet", "owl"))
		p.rounds(2)
		expect(t, stateOf(t, other), map[string]string{"view": `"clock"`, "pet": `"owl"`})
		edit(t, other, set("view", "simple"), set("theme", "press"))
		p.rounds(2)
		expect(t, stateOf(t, holder), map[string]string{"view": `"now"`, "theme": `"press"`})
		p.restartHub()
		p.restartTwin()
		p.legacyDesk("")
		p.rounds(2)
		if mac {
			holder, other = p.mac, p.reader
		} else {
			holder, other = p.reader, p.mac
		}
		expect(t, stateOf(t, other), map[string]string{"view": `"simple"`})
		expect(t, stateOf(t, holder), map[string]string{"view": `"now"`})
		p.restartHub()
		p.restartTwin()
		got := p.meet().State
		expect(t, got, map[string]string{"view": `"now"`, "theme": `"press"`})
		expect(t, got, map[string]string{"restartDay": `"2024-01-01"`})
		if !strings.Contains(string(got), "before") {
			t.Error("lost capture on rollback")
		}
		p.stopHub()
	}
}

func TestNowFieldsAcrossUpgrade(t *testing.T) {
	for _, mac := range []bool{true, false} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.meet()
		p.legacyDesk("")
		holder, other := p.mac, p.reader
		if !mac {
			holder, other = other, holder
		}
		day := "2024-01-01"
		step := fields{"kind": encoded("SetNext"), "index": encoded(0), "day": encoded(day), "task": encoded("Read"), "value": encoded("Open book")}
		restart := fields{"kind": encoded("RestartShown"), "value": encoded(day)}
		edit(t, holder, setTask(0, "Read", day), step, restart, set("view", "now"), set("nowIndex", 2), captureAdd(1, "one"))
		p.rounds(2)
		expect(t, stateOf(t, other), map[string]string{"view": `"desk"`})
		p.restartHub()
		p.restartTwin()
		p.legacyDesk("captures")
		if mac {
			holder, other = p.mac, p.reader
		} else {
			holder, other = p.reader, p.mac
		}
		edit(t, holder, captureAdd(2, "two"), set("pet", "owl"))
		edit(t, other, setTask(2, "Write", day), set("theme", "press"))
		p.rounds(2)
		if len(rowsOf(parts(t, stateOf(t, other))["captures"])) != 2 {
			t.Error("supported field withheld")
		}
		edit(t, other, captureAdd(3, "three"))
		p.restartHub()
		p.restartTwin()
		got := p.meet().State
		expect(t, got, map[string]string{"restartDay": string(encoded(day)), "step0": `{"task":"Read","text":"Open book"}`, "nowIndex": "2", "view": `"now"`, "pet": `"owl"`, "theme": `"press"`, "tasks": `["Read","","Write",""]`})
		if len(rowsOf(parts(t, got)["captures"])) != 3 {
			t.Fatal("lost captures", string(got))
		}
		p.stopHub()
	}
}

func TestRestartDayMovesOnlyForward(t *testing.T) {
	day := "2024-01-01"
	mark := func(d string) fields { return fields{"kind": encoded("RestartShown"), "value": encoded(d)} }
	base := newDesk(mergeDay)
	if _, ok := applyEdits(base, []fields{mark("2024-01-02")}); ok {
		t.Fatal("marked tomorrow")
	}
	early := deskWith(t, base, mark(day))
	late := deskWith(t, base, rollTo("2024-01-04"), mark("2024-01-04"))
	expect(t, merge3(nil, early, late, 9, 1), map[string]string{"restartDay": `"2024-01-04"`})
}

// A restored older desk may already have been upgraded before its first
// exchange. It cannot have deliberately cleared a field it never stored.
func TestUpgradeBeforeReconnect(t *testing.T) {
	day := "2024-01-01"
	old := deskWith(t, newDesk(mergeDay), setTask(0, "Read", day))
	base := deskWith(t, old, set("nowIndex", 2), captureAdd(1, "remember"),
		fields{"kind": encoded("SetNext"), "index": encoded(0), "day": encoded(day), "task": encoded("Read"), "value": encoded("Open book")},
		fields{"kind": encoded("RestartShown"), "value": encoded(day)})
	a, b := deskWith(t, base, set("pet", "owl")), deskWith(t, old, set("theme", "press"))
	for _, got := range [][]byte{merge3(base, a, b, 1, 2), merge3(base, b, a, 2, 1)} {
		expect(t, got, map[string]string{"theme": `"press"`, "pet": `"owl"`, "nowIndex": "2", "step0": `{"task":"Read","text":"Open book"}`, "restartDay": `"2024-01-01"`})
		if !strings.Contains(string(got), "remember") {
			t.Error("lost thought")
		}
	}
}

func TestHeldOfferAndLostAnswer(t *testing.T) {
	for _, mac := range []bool{false, true} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.meet()
		p.legacyDesk("")
		holder, other := p.mac, p.reader
		if !mac {
			holder, other = other, holder
		}
		_, err := holder.update(func(raw json.RawMessage) (json.RawMessage, error) {
			m := parts(t, raw)
			m["duration"], m["left"], m["keepGoing"] = encoded(5), encoded(0), encoded(true)
			return encoded(m), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		edit(t, holder, captureAdd(1, "still here"), set("view", "now"))
		edit(t, other, set("pet", "owl"))
		p.lose()
		p.rounds(2)
		expect(t, stateOf(t, holder), map[string]string{"keepGoing": "true", "view": `"now"`, "pet": `"owl"`})
		edit(t, other, timerOp("Reset", 0, 3000, 50, true, ""))
		p.rounds(2)
		if parts(t, stateOf(t, holder))["keepGoing"] != nil {
			t.Error("offer survived timer replacement")
		}
		p.restartHub()
		p.restartTwin()
		if !strings.Contains(string(p.meet().State), "still here") {
			t.Error("lost thought")
		}
		p.stopHub()
	}
}

func TestChoiceProjection(t *testing.T) {
	// Register a test theme through the same feature list as view.now.
	original := deskFeatures
	deskFeatures = append(deskFeatures, "theme.future")
	defer func() { deskFeatures = original }()
	own := deskFrom(t, map[string]any{"view": "now", "theme": "future"})
	h := withheld{}
	h.limit("", fields{"theme": encoded("quiet"), "view": encoded("now")})
	shown := h.outgoing(own)
	expect(t, shown, map[string]string{"theme": `"quiet"`, "view": `"desk"`})
	result := h.restore(own, merged{State: shown, Edits: at(2)}, at(1), at(2))
	if !same(result.State, own) || result.Edits.at("theme") != 1 || result.Edits.at("view") != 1 {
		t.Fatal("lost local choice")
	}
	// A device that knows Bookshelf keeps it. One that does not gets the look before it.
	last := syncLink{Last: fields{"theme": encoded("quiet")}}.rememberChoices(deskFrom(t, map[string]any{"theme": "shelf"}))
	for header, want := range map[string]string{"theme.shelf": `"shelf"`, "": `"quiet"`} {
		h = withheld{}
		h.limit(header, last)
		expect(t, h.outgoing(own), map[string]string{"theme": want})
	}
}

func TestSharedFiveMinutesFinishOffline(t *testing.T) {
	end := time.Now().UnixMilli() - 1
	running := deskWith(t, newDesk(time.Now()), with(timerOp("Reset", 0, 300, 5, true, ""), "rest", false), with(timerOp("Start", end, 300, 5, true, ""), "rest", false))
	p := newSyncPair(t, running, running)
	defer p.stopHub()
	p.meet()
	p.put(p.mac, sampleNow(), plainFinish(5, false, deskDay(end)), set("pet", "owl"))
	p.put(p.reader, sampleNow(), plainFinish(5, false, deskDay(end)), set("theme", "press"))
	p.lose()
	expect(t, p.meet().State, map[string]string{"keepGoing": "true", "count": "1", "history": today(5), "pet": `"owl"`, "theme": `"press"`})
}

func TestRetryWhenPeerSupportChanges(t *testing.T) {
	for _, header := range []string{featuresHeader, timerHeader} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.meet()
		base := p.twin.s.file.Link.Base
		edit(t, p.reader, captureAdd(1, "mine"))
		edit(t, p.mac, set("theme", "press"))
		p.twin.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			resp, err := p.twin.link.RoundTrip(r)
			if err == nil && r.Method == "POST" {
				resp.Header.Del(header)
			}
			return resp, err
		})
		p.rounds(1)
		if p.twin.met || p.twin.s.file.Link.Base != base {
			t.Error("adopted a reply with changed support", header)
		}
		p.twin.client.Transport = p.twin.link
		got := p.meet()
		if !strings.Contains(string(got.State), "mine") {
			t.Fatal("lost thought on retry")
		}
		expect(t, got.State, map[string]string{"theme": `"press"`})
		p.stopHub()
	}
}

func TestOfflineStopAndNewTimer(t *testing.T) {
	const day = "2024-01-01"
	end := mergeDay.UnixMilli()
	priority := fields{"kind": encoded("SetPriority"), "day": encoded(day), "index": encoded(0), "value": encoded("Read")}
	running := deskWith(t, newDesk(mergeDay), priority,
		with(timerOp("Reset", 0, 300, 5, true, ""), "rest", false),
		with(timerOp("Start", end, 300, 5, true, ""), "rest", false))
	finished := deskWith(t, running, tickAt(end), with(timerOp("Finish", 0, 0, 5, false, day), "rest", false))
	enough := deskWith(t, finished, timerOp("Reset", 0, 1500, 25, true, ""))
	done := deskWith(t, running, with(with(priority, "kind", "SetDone"), "value", true),
		with(timerOp("Pause", 0, 120, 5, true, ""), "rest", false))
	start := func(minutes int) []byte {
		return deskWith(t, finished, timerOp("Reset", 0, minutes*60, minutes, true, ""),
			timerOp("Start", end+int64(minutes)*60000, minutes*60, minutes, true, ""))
	}
	focus, rest := start(20), start(5)
	follow := deskWith(t, finished, followOp("external", end+900000, 900, 15, false, 15))
	stop := deskWith(t, focus, timerOp("Pause", 0, 600, 20, true, ""))
	for _, tc := range []struct {
		name             string
		base, a, b, want []byte
	}{
		{"enough", running, enough, focus, focus},
		{"shared offer", finished, enough, focus, focus},
		{"last done", running, done, focus, focus},
		{"break", running, done, rest, rest},
		{"follow", running, enough, follow, follow},
		{"same timer", focus, stop, focus, stop},
		{"two starts", finished, focus, rest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, times := range [][2]int64{{1, 2}, {2, 1}} {
				want := tc.want
				if want == nil {
					want = tc.a
					if times[1] > times[0] {
						want = tc.b
					}
				}
				for _, got := range [][]byte{merge3(tc.base, tc.a, tc.b, times[0], times[1]), merge3(tc.base, tc.b, tc.a, times[1], times[0])} {
					expect(t, got, map[string]string{"history": `{"2024-01-01":5}`, "count": "1"})
					if !same(timerOf(parts(t, got)), timerOf(parts(t, want))) {
						t.Fatalf("times %v: got %s, want %s", times, timerOf(parts(t, got)), timerOf(parts(t, want)))
					}
					if tc.name == "last done" {
						if _, ticks := tasksOf(parts(t, got)); !ticks[0] {
							t.Fatal("lost Done")
						}
					}
				}
			}
		})
	}
}
