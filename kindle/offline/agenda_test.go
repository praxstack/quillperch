package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func agendaEvent(id string, start, end int64, allDay bool) string {
	return fmt.Sprintf(`{"id":%q,"calendar":"home","title":"Synthetic","start":%d,"end":%d,"allDay":%t}`, id, start, end, allDay)
}

func agendaDoc(asof int64, events ...string) string {
	return fmt.Sprintf(`{"asof":%d,"calendars":[{"id":"home","name":"Home","account":"Example"}],"events":[%s]}`, asof, strings.Join(events, ","))
}

func TestAgendaStoresOnlyACompleteCopy(t *testing.T) {
	dir := t.TempDir()
	now := deskNow().Unix()
	midnight := now - now%daySeconds
	if _, err := loadAgenda(dir); err == nil {
		t.Fatal("no copy exists yet")
	}
	good := agendaDoc(now, agendaEvent("a", now, now+3600, false), agendaEvent("a:2", now+daySeconds, now+daySeconds, false),
		agendaEvent("b", midnight, midnight+2*daySeconds, true), agendaEvent("long", now-30*daySeconds, now+60*daySeconds, false))
	if err := acceptAgenda(dir, []byte(good)); err != nil {
		t.Fatal(err)
	}
	one := agendaEvent("a", now, now+60, false)
	many := make([]string, maxAgendaEvents+1)
	for i := range many {
		many[i] = agendaEvent(fmt.Sprint(i), now, now+60, false)
	}
	if err := acceptAgenda(t.TempDir(), []byte(agendaDoc(now, many[1:]...))); err != nil {
		t.Fatal("300 events are allowed")
	}
	for name, bad := range map[string]string{
		"empty":            "",
		"list":             "[]",
		"null lists":       fmt.Sprintf(`{"asof":%d,"calendars":null,"events":null}`, now),
		"null event":       agendaDoc(now, "null"),
		"extra key":        strings.Replace(agendaDoc(now, one), `"allDay"`, `"notes":"x","allDay"`, 1),
		"duplicate key":    strings.Replace(agendaDoc(now, one), `"allDay"`, `"title":"x","allDay"`, 1),
		"duplicate event":  agendaDoc(now, one, one),
		"unknown calendar": strings.Replace(agendaDoc(now, one), `"calendar":"home"`, `"calendar":"work"`, 1),
		"blank title":      strings.Replace(agendaDoc(now, one), "Synthetic", " ", 1),
		"two lines":        strings.Replace(agendaDoc(now, one), "Synthetic", `a\nb`, 1),
		"long title":       strings.Replace(agendaDoc(now, one), "Synthetic", strings.Repeat("x", 241), 1),
		"bad id":           agendaDoc(now, agendaEvent("a b", now, now+60, false)),
		"backwards":        agendaDoc(now, agendaEvent("a", now+60, now, false)),
		"text time":        strings.Replace(agendaDoc(now, one), `"start":`, `"start":"1","x":`, 1),
		"too far ahead":    agendaDoc(now, agendaEvent("a", now+16*daySeconds, now+17*daySeconds, false)),
		"long over":        agendaDoc(now, agendaEvent("a", now-3*daySeconds, now-2*daySeconds, false)),
		"all day by hour":  agendaDoc(now, agendaEvent("a", midnight+3600, midnight+daySeconds, true)),
		"all day no days":  agendaDoc(now, agendaEvent("a", midnight, midnight, true)),
		"from the future":  agendaDoc(now + 3600),
		"too many":         agendaDoc(now, many...),
		"too large":        agendaDoc(now, one) + strings.Repeat(" ", maxAgenda),
	} {
		if acceptAgenda(dir, []byte(bad)) == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if held, err := loadAgenda(dir); err != nil || string(held) != good {
		t.Fatal("a refused copy changed the stored one")
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 1 {
		t.Fatal("temporary files remain")
	}
}

func TestAgendaKeepsTheNewestCopy(t *testing.T) {
	dir := t.TempDir()
	now := deskNow().Unix()
	put := func(data string) error { return acceptAgenda(dir, []byte(data)) }
	if put(agendaDoc(now, agendaEvent("a", now, now+60, false))) != nil || put(agendaDoc(now-60)) == nil {
		t.Fatal("an older copy must not win")
	}
	// Unticking every calendar removes the titles.
	empty := fmt.Sprintf(`{"asof":%d,"calendars":[],"events":[]}`, now+1)
	if put(empty) != nil {
		t.Fatal("an empty copy is valid")
	}
	// A week without the Mac keeps the last copy readable.
	old := agendaDoc(now-7*daySeconds, agendaEvent("a", now, now+60, false))
	if os.WriteFile(agendaPath(dir), []byte(old), 0600) != nil {
		t.Fatal("write")
	}
	if held, err := loadAgenda(dir); err != nil || string(held) != old {
		t.Fatal("an old copy stays readable")
	}
	// A copy stamped by a wrong clock cannot block later ones.
	if os.WriteFile(agendaPath(dir), []byte(agendaDoc(now+9*daySeconds)), 0600) != nil || put(agendaDoc(now)) != nil {
		t.Fatal("a future copy blocked the current one")
	}
	if os.WriteFile(agendaPath(dir), []byte("damaged"), 0600) != nil {
		t.Fatal("write")
	}
	if _, err := loadAgenda(dir); err == nil {
		t.Fatal("damaged copy read")
	}
	if put(agendaDoc(now)) != nil {
		t.Fatal("a damaged copy must be replaceable")
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	os.WriteFile(target, []byte(agendaDoc(now)), 0600)
	os.Remove(agendaPath(dir))
	if os.Symlink(target, agendaPath(dir)) != nil {
		t.Fatal("link")
	}
	if _, err := loadAgenda(dir); err == nil {
		t.Fatal("followed a link")
	}
}

func TestAgendaNeedsThePageSession(t *testing.T) {
	a := liveApp(t)
	if w := call(a, "POST", "/v2/agenda", a.write, nil); w.Code != 204 {
		t.Fatal(w.Code)
	}
	doc := agendaDoc(deskNow().Unix())
	if err := acceptAgenda(a.dir, []byte(doc)); err != nil {
		t.Fatal(err)
	}
	var sent, stored map[string]any
	w := call(a, "POST", "/v2/agenda", a.write, nil)
	if json.Unmarshal(w.Body.Bytes(), &sent) != nil || json.Unmarshal([]byte(doc), &stored) != nil || w.Code != 200 || sent["offsets"] == nil {
		t.Fatal(w.Code)
	}
	// The page gets the stored copy whole, with only the offsets added.
	if delete(sent, "offsets"); !reflect.DeepEqual(sent, stored) {
		t.Fatal(w.Body.String())
	}
	if w := call(a, "POST", "/v2/agenda", "wrong", nil); w.Code != 403 || w.Body.Len() != 0 {
		t.Fatal(w.Code)
	}
	if w := call(a, "GET", "/v2/agenda", a.write, nil); w.Code == 200 {
		t.Fatal("agenda must not be readable by a plain link")
	}
	a.grant = "unused"
	if w := call(a, "POST", "/v2/agenda", a.write, nil); w.Code != 403 {
		t.Fatal(w.Code)
	}
}

func TestReviewClock(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Mac exporter requires CryptoKit")
	}
	dir := t.TempDir()
	now := deskNow().Unix()
	main := filepath.Join(dir, "main.swift")
	source := fmt.Sprintf(`
import Foundation
let now = Date(timeIntervalSince1970: %d)
for skew in [270, 299, 300, 3600] {
  let data = Agenda.document(now: now, zone: .current, calendars: [], ticked: [], events: [],
                             after: Int(now.timeIntervalSince1970) + skew)!
  print(String(decoding: data, as: UTF8.self))
}`, now)
	if err := os.WriteFile(main, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "export")
	if out, err := exec.Command("swiftc", "-module-cache-path", filepath.Join(dir, "modules"), "../../mac/Agenda.swift", main, "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	out, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, skew := range []int64{270, 299, 300, 3600} {
		last := now + skew
		if err := os.WriteFile(agendaPath(dir), []byte(agendaDoc(last, agendaEvent("a", last, last+60, false))), 0600); err != nil {
			t.Fatal(err)
		}
		data := []byte(lines[i])
		if err := acceptAgenda(dir, data); err != nil {
			t.Errorf("rollback %d: withdrawal rejected: %v", skew, err)
			continue
		}
		held, err := loadAgenda(dir)
		stamp, ok := parseAgenda(held)
		if err != nil || !ok || string(held) != lines[i] || (skew < 300 && stamp <= last) || stamp > now+300 || (skew > 300 && stamp != now) {
			t.Errorf("rollback %d: got %s", skew, held)
		}
	}
}
