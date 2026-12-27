package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAwakePreference(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	if _, ok := applyEdits(newDesk(time.Now()), []fields{set("awake", "never")}); ok {
		t.Fatal("invalid preference")
	}
	edit(t, p.mac, set("awake", "always"))
	expect(t, p.meet().State, map[string]string{"awake": `"always"`})
	edit(t, p.reader, set("awake", "auto"))
	if !readableBy6b4d9c7(p.meet().State) {
		t.Fatal("Auto did not sync as an absent field")
	}
}

func TestAwakeOlderPeer(t *testing.T) {
	for _, mac := range []bool{true, false} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		p.meet()
		p.oldLink()
		a, b := p.mac, p.reader
		if !mac {
			a, b = b, a
		}
		edit(t, a, set("awake", "always"), set("pet", "owl"))
		p.rounds(2)
		edit(t, b, set("theme", "press"))
		p.rounds(2)
		expect(t, stateOf(t, a), map[string]string{"awake": `"always"`, "theme": `"press"`})
		if strings.Contains(string(stateOf(t, b)), `"awake"`) {
			t.Fatal("old peer received awake")
		}
		expect(t, stateOf(t, b), map[string]string{"pet": `"owl"`})
	}
}

// Simulate the screen saver replacing Home, including a page that cannot
// renew during sleep. Pipe EOF must still release everything we owned.
type powerFixture struct {
	*fixture
	state, charging string
	events          chan string
	changes         chan string
}

func (d *powerFixture) read(ctx context.Context, key string) (string, error) {
	if key == "state" {
		select {
		case change := <-d.changes:
			switch change {
			case "sleep":
				d.state = "Screen Saver"
				d.app = "saver"
			case "wake":
				d.state = "active"
				d.app = "com.lab126.KPPMainApp"
			case "low":
				d.level = "15"
			case "charge":
				d.charging = "1"
			}
		default:
		}
		return d.state, nil
	}
	if key == "isCharging" {
		return d.charging, nil
	}
	return d.fixture.read(ctx, key)
}
func (d *powerFixture) write(ctx context.Context, v string) error {
	d.flag = v
	d.events <- v
	return nil
}
func (d *powerFixture) sleep(ctx context.Context) error {
	d.state = "Screen Saver"
	d.app = "saver"
	d.events <- "sleep"
	return nil
}
func TestPowerTransitions(t *testing.T) {
	for _, mode := range []string{"idle", "button", "low", "charging", "crash"} {
		t.Run(mode, func(t *testing.T) {
			d := &powerFixture{fake(), "active", "0", make(chan string, 16), make(chan string, 1)}
			if mode == "charging" {
				d.charging = "1"
				d.level = "0"
			}
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			result := make(chan error, 1)
			marker := filepath.Join(t.TempDir(), "display.pending")
			const ttl = 120 * time.Millisecond
			go func() { result <- supervise(r, d, marker, ttl, 4*time.Millisecond, time.Millisecond) }()
			pulse := func(v byte) {
				if _, err := w.Write([]byte{v}); err != nil {
					t.Fatal(err)
				}
			}
			event := func(want string) {
				select {
				case got := <-d.events:
					if got != want {
						t.Fatalf("got %q want %q", got, want)
					}
				case err := <-result:
					t.Fatal("ended early", err)
				case <-time.After(time.Second):
					t.Fatal("missing", want)
				}
			}
			pulse(1)
			event("1")
			switch mode {
			case "low":
				d.changes <- "low"
				event("0")
				d.changes <- "charge"
				event("1")
			case "charging":
				pulse(2)
				time.Sleep(30 * time.Millisecond)
			case "idle", "button", "crash":
				if mode == "idle" {
					pulse(2)
				} else {
					d.changes <- "sleep"
				}
				event("0")
				if mode == "idle" {
					event("sleep")
				}
				time.Sleep(ttl * 2)
				select {
				case e := <-result:
					t.Fatal("sleep expired", e)
				case v := <-d.events:
					t.Fatal("fought sleep", v)
				default:
				}
				if mode != "crash" {
					d.changes <- "wake"
					event("1")
					pulse(1)
				}
			}
			w.Close()
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("ignored EOF")
			}
			if d.flag != "0" || strings.Join(d.log, " ") != "enter leave" {
				t.Fatal(d.flag, d.log)
			}
			if mode != "crash" {
				select {
				case v := <-d.events:
					if v != "0" {
						t.Fatal(v)
					}
				default:
					t.Fatal("missing restore")
				}
			}
		})
	}
}

func TestSleepingLease(t *testing.T) {
	var pipe strings.Builder
	l := displayLease{pipe: &pipe}
	key := l.rotate()
	start := time.Now()
	if !l.renew(key, 2, start) {
		t.Fatal("idle heartbeat")
	}
	l.Write([]byte{15, screenAsleep})
	if !l.renew(key, 2, start.Add(time.Hour)) {
		t.Fatal("expired during sleep")
	}
	l.Write([]byte{screenAwake})
	if !l.renew(key, 1, time.Now().Add(2*time.Second)) || l.renew(key, 1, time.Now().Add(time.Minute)) {
		t.Fatal("wake did not restore deadline")
	}
	if pipe.String() != "\x02\x02\x01" {
		t.Fatal("wrong page intent")
	}
}

func TestHeartbeatAndHealth(t *testing.T) {
	a := newApp(nil)
	var pipe strings.Builder
	a.display.pipe = &pipe
	key := a.display.rotate()
	health := func() bool {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", origin+"/v2/health", nil))
		return strings.Contains(w.Body.String(), `"ready":true`)
	}
	if health() {
		t.Fatal("no visible frame")
	}
	a.display.Write([]byte{0, screenAsleep, screenAwake})
	w := httptest.NewRecorder()
	a.display.heartbeat(w, key, "idle")
	header := w.Header().Get("X-Pixel-Power")
	if w.Code != 204 || !strings.Contains(header, `"battery":0`) || !strings.Contains(header, `"wake":1`) || !health() {
		t.Fatal(w.Code, header)
	}
}

func TestClosingDeskIsNotReady(t *testing.T) {
	a := newApp(nil)
	a.grant = ""
	health := func() bool {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", origin+"/v2/health", nil))
		return strings.Contains(w.Body.String(), `"ready":true`)
	}
	if !health() {
		t.Fatal("open desk was not ready")
	}
	cleaned := false
	a.finishDisplay = func() error {
		cleaned = true
		if health() {
			t.Error("desk looked ready while closing")
		}
		return nil
	}
	r := httptest.NewRequest("POST", origin+"/v2/exit", nil)
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Pixel", a.display.rotate())
	r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 204 || !cleaned || health() {
		t.Fatal(w.Code, cleaned)
	}
}

func TestSuspendBetweenPolls(t *testing.T) {
	if !resumed(10000, 70000, 10*time.Second) || resumed(10000, 20000, 10*time.Second) || resumed(0, 70000, time.Second) {
		t.Fatal("missed suspend or fabricated a wake")
	}
}

func TestIdleLowBatteryNeverToggles(t *testing.T) {
	f := fake()
	f.level = "0"
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	go w.Write([]byte{2})
	started := time.Now()
	err := supervise(r, f, filepath.Join(t.TempDir(), "pending"), 100*time.Millisecond, 5*time.Millisecond, time.Millisecond)
	if err != nil || time.Since(started) < 100*time.Millisecond || strings.Join(f.log, " ") != "enter leave" {
		t.Fatal("closed early or forced sleep", err, f.log)
	}
}

func TestSuspendClocks(t *testing.T) {
	const sleep = 8 * time.Hour
	a := newApp(nil)
	a.grant = ""
	a.anchorClock(time.Now())
	if a.uptimeBase == 0 {
		t.Fatal("missing continuous clock")
	}
	// Move the two baselines back together, leaving Go's active time unchanged.
	a.wallBase -= sleep.Milliseconds()
	a.uptimeBase -= sleep.Milliseconds()
	now := time.Now()
	raw := encoded(fields{"end": encoded(now.Add(-7 * time.Hour).UnixMilli())})
	ops := []fields{{"kind": encoded("Finish"), "day": encoded(now.Add(-7 * time.Hour).Format(time.DateOnly))}}
	for _, skew := range []time.Duration{0, -time.Hour, time.Hour} {
		a.wallBase -= skew.Milliseconds()
		r := httptest.NewRequest("POST", origin+"/v2/clock", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Pixel", a.write)
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		var info struct {
			Trusted bool
			Epoch   int64
		}
		if w.Code != 200 || !deskDecode(w.Body.Bytes(), &info) || info.Epoch < now.UnixMilli() || info.Trusted != (skew == 0) ||
			a.plausibleClock(raw, ops, time.Now()) != (skew == 0) {
			t.Errorf("%s: %d %s", skew, w.Code, w.Body.String())
		}
		a.wallBase += skew.Milliseconds()
	}
	a.anchorClock(time.Now())
	a.wallBase -= 61000
	if a.plausibleClock(raw, ops, time.Now()) {
		t.Fatal("forward jump without sleep")
	}
}

func TestLeaseBeforeWakeReport(t *testing.T) {
	var pipe strings.Builder
	l := displayLease{pipe: &pipe}
	key := l.rotate()
	start := time.Now()
	if !l.renew(key, 1, start) {
		t.Fatal("first lease")
	}
	// A lease can race the watchdog's next power poll.
	up := l.lastUp + (8 * time.Hour).Milliseconds()
	if !l.renewAt(key, 1, start.Add(8*time.Hour), up) {
		t.Fatal("wake mistaken for a dead page")
	}
	if l.renewAt(key, 1, start.Add(8*time.Hour+lifetime), up) {
		t.Fatal("dead page revived")
	}
}

func TestWakeRenewsPagePresence(t *testing.T) {
	a := newApp(nil)
	before := time.Now().Add(-8 * time.Hour)
	a.looked.Store(&before)
	a.display.Write([]byte{screenAsleep, screenAwake})
	if !a.onScreen() {
		t.Fatal("sync sees a dead page on wake")
	}
}

func TestChangedIntentIsImmediate(t *testing.T) {
	var pipe strings.Builder
	l := displayLease{pipe: &pipe}
	key, now := l.rotate(), time.Now()
	for _, intent := range []byte{2, 2, 1, 1, 2} {
		if !l.renewAt(key, intent, now, 1000) {
			t.Fatal("refused pulse")
		}
	}
	if pipe.String() != "\x02\x01\x02" {
		t.Fatalf("forwarded %v", []byte(pipe.String()))
	}
}

type pollFixture struct {
	*fixture
	poll, failures int
	property       string
	readings       []byte
	pressed        int
	cancel         context.CancelFunc
}

func (d *pollFixture) write(ctx context.Context, v string) error {
	if v == "1" {
		d.ready = make(chan struct{})
	}
	return d.fixture.write(ctx, v)
}
func (d *pollFixture) sleep(context.Context) error { d.pressed = d.poll; d.cancel(); return nil }
func (d *pollFixture) report(v byte)               { d.readings = append(d.readings, v) }
func (d *pollFixture) read(ctx context.Context, key string) (string, error) {
	if key == "state" {
		d.poll++
		if d.poll == 7 {
			d.cancel()
		}
	}
	if key == d.property && d.poll > 1 && d.poll <= 1+d.failures {
		return "", io.ErrUnexpectedEOF
	}
	if key == "state" && d.property == "wake" && d.poll == 2 {
		return "Screen Saver", nil
	}
	if key == "isCharging" && d.property == "unplug" && d.poll <= 2 {
		return "1", nil
	}
	return d.fixture.read(ctx, key)
}
func TestMissedPowerPolls(t *testing.T) {
	for _, key := range []string{"state", "battLevel", "isCharging", "activeApp"} {
		for _, misses := range []int{2, 3} {
			ctx, cancel := context.WithCancel(context.Background())
			d := &pollFixture{fixture: fake(), property: key, failures: misses, cancel: cancel}
			err := hold(ctx, d, filepath.Join(t.TempDir(), "pending"), time.Millisecond, time.Millisecond, &policy{})
			cancel()
			if (misses == 2 && (err != nil || d.poll != 7)) || (misses == 3 && (err != unsafeDisplay || d.poll != 4)) || strings.Join(d.log, " ") != "enter 1 0 leave" {
				t.Errorf("%s missed %d: poll %d, %v, %v", key, misses, d.poll, err, d.log)
			}
		}
	}
}

func TestHoldRestartsIdleWindow(t *testing.T) {
	for _, mode := range []string{"unplug", "suspend", "wake"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &pollFixture{fixture: fake(), property: mode, cancel: cancel}
			p := &policy{transitions: make(chan bool, 4)}
			start := time.Now()
			p.clock = func() (time.Time, int64) {
				elapsed := []time.Duration{0, 0, 1, 2, 601, 602, 603, 604}[d.poll] * time.Second
				up := int64(10000) + elapsed.Milliseconds()
				if d.poll >= 3 {
					p.idle.Store(true)
					if mode == "suspend" {
						up += 3600000
					}
				}
				return start.Add(elapsed), up
			}
			if err := hold(ctx, d, filepath.Join(t.TempDir(), "pending"), time.Millisecond, time.Millisecond, p); err != nil {
				t.Fatal(err)
			}
			// The sixth read confirms active state before pressing the button.
			if d.pressed != 6 || d.flag != "0" {
				t.Fatal("wrong sleep poll or override", d.pressed, d.flag)
			}
			if mode != "unplug" && d.readings[len(d.readings)-1] != screenAwake {
				t.Fatal("missing wake", d.readings)
			}
		})
	}
}

func TestAutoFromEarlierPeerKeepsOldShape(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	edit(t, p.mac, set("awake", "always"))
	p.meet()
	// The first build with this setting wrote an explicit Auto.
	_, err := p.reader.update(func(raw json.RawMessage) (json.RawMessage, error) {
		m := parts(t, raw)
		m["awake"] = encoded("auto")
		return encoded(m), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p.meet()
	if !readableBy6b4d9c7(stateOf(t, p.mac)) {
		t.Fatal("received explicit Auto broke downgrade")
	}
}

func TestAutoKeepsItsEditTime(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	edit(t, p.mac, set("awake", "always"))
	if _, _, err := p.hub.s.observe(); err != nil {
		t.Fatal(err)
	}
	edit(t, p.mac, set("awake", "auto"))
	_, when, err := p.hub.s.observe()
	r, e := p.mac.current()
	if err != nil || e != nil || when.at("awake") != r.CapturedMs {
		t.Fatal("missing Auto edit time", when.at("awake"), r.CapturedMs, err, e)
	}
}

type missedDisplayRead struct {
	*pollFixture
	skip, left int
}

func (d *missedDisplayRead) read(ctx context.Context, key string) (string, error) {
	if key == d.property && d.left > 0 {
		if d.skip == 0 {
			d.left--
			return "", io.ErrUnexpectedEOF
		}
		d.skip--
	}
	return d.pollFixture.read(ctx, key)
}

func TestMissedDisplayReads(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		skip      int
	}{
		{"initial app", "activeApp", 0},
		{"initial setting", "preventScreenSaver", 0},
		{"periodic setting", "preventScreenSaver", 2},
		{"readback", "preventScreenSaver", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, misses := range []int{2, 3} {
				ctx, cancel := context.WithCancel(context.Background())
				d := &missedDisplayRead{&pollFixture{fixture: fake(), property: tc.key, cancel: cancel}, tc.skip, misses}
				err := hold(ctx, d, filepath.Join(t.TempDir(), "pending"), time.Millisecond, time.Millisecond, &policy{})
				cancel()
				if d.left != 0 || d.flag != "0" || (misses == 2 && (err != nil || d.poll != 7 || strings.Join(d.log, " ") != "enter 1 0 leave")) || (misses == 3 && err != unsafeDisplay) {
					t.Errorf("%d misses: %d left, poll %d, %v, %v", misses, d.left, d.poll, err, d.log)
				}
			}
		})
	}
}

func TestAppSwitchWhileReadbackIsPending(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &missedDisplayRead{&pollFixture{fixture: fake(), property: "preventScreenSaver", cancel: cancel}, 3, 2}
	d.failure = "switch"
	err := hold(ctx, d, filepath.Join(t.TempDir(), "pending"), time.Millisecond, time.Millisecond, &policy{})
	// The second poll sees the other app and checks power state once more.
	if err != unsafeDisplay || d.poll != 3 || d.flag != "0" {
		t.Fatal("delayed app switch", err, d.poll, d.log)
	}
}
