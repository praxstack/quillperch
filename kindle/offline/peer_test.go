package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

func privateRoot(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}
func pairFixture(t *testing.T) (*peer, *peer) {
	t.Helper()
	root := privateRoot(t)
	macDir := filepath.Join(root, "Sync")
	readerDir := filepath.Join(root, "client")
	a, e := createIdentity(macDir, macName)
	if e != nil {
		t.Fatal("desktop identity", e)
	}
	b, e := createIdentity(readerDir, readerName)
	if e != nil {
		t.Fatal("reader identity", e)
	}
	if enroll(macDir, macName, filepath.Join(readerDir, "public.pem"), a) == nil ||
		enroll(macDir, macName, filepath.Join(macDir, "public.pem"), a) == nil {
		t.Fatal("wrong enrollment")
	}
	if enroll(macDir, macName, filepath.Join(readerDir, "public.pem"), b) != nil ||
		enroll(readerDir, readerName, filepath.Join(macDir, "public.pem"), a) != nil {
		t.Fatal("enroll")
	}
	if enroll(readerDir, readerName, filepath.Join(macDir, "public.pem"), a) == nil {
		t.Fatal("replaced trust")
	}
	mac, e := loadPeer(macDir, macName)
	if e != nil {
		t.Fatal(e)
	}
	client, e := loadPeer(readerDir, readerName)
	if e != nil {
		t.Fatal(e)
	}
	return mac, client
}
func serveFixture(t *testing.T, s *http.Server, address string) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.ServeTLS(ln, "", "") }()
	closeServer := sync.OnceFunc(func() {
		s.Close()
		if e := <-done; !errors.Is(e, http.ErrServerClosed) {
			t.Error(e)
		}
	})
	t.Cleanup(closeServer)
	return ln.Addr().String(), closeServer
}

// Run the paired TLS server without binding a port.
type peerPipe struct {
	in   chan net.Conn
	done chan struct{}
}

func (p *peerPipe) Addr() net.Addr { return &net.TCPAddr{} }
func (p *peerPipe) Close() error   { close(p.done); return nil }
func (p *peerPipe) Accept() (net.Conn, error) {
	select {
	case c := <-p.in:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}

func pipeDial(t *testing.T, server *http.Server) func(context.Context, string, string) (net.Conn, error) {
	p := &peerPipe{make(chan net.Conn), make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(p, "", "") }()
	t.Cleanup(func() {
		server.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Error(err)
		}
	})
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		client, server := net.Pipe()
		select {
		case p.in <- server:
			return client, nil
		case <-ctx.Done():
			client.Close()
			server.Close()
			return nil, ctx.Err()
		}
	}
}

func freshRevision(t *testing.T) record {
	db, err := store.Create(filepath.Join(privateRoot(t), "desk"), newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if submit(newApp(db), example(1, 1, "owl")).Code != 200 {
		t.Fatal("fixture edit")
	}
	rec, ok := readRecord(db.View())
	if !ok {
		t.Fatal("record")
	}
	return rec
}
func TestAddressChangeAndScopes(t *testing.T) {
	mac, client := pairFixture(t)
	other, stranger := pairFixture(t)
	ctx := context.Background()
	var calls atomic.Int32
	adapter := func(_ context.Context, path string) ([]byte, error) {
		calls.Add(1)
		return []byte(fmt.Sprintf(`{"kind":"focus","remaining":1200,"status":"running","asof":%d}`, time.Now().Unix())), nil
	}
	s := &receiver{peer: mac, feed: adapter, timer: true}
	first, stop := serveFixture(t, s.server(), "127.0.0.1:0")
	if client.clock(ctx, first) != nil {
		t.Fatal("valid pair")
	}
	if _, e := client.request(ctx, first, "/v2/busy", nil); e == nil || calls.Load() != 0 {
		t.Fatal("calendar consent")
	}
	if _, e := client.request(ctx, first, "/v2/timer", nil); e != nil || calls.Load() != 1 {
		t.Fatal("missing timer")
	}
	if _, e := client.upload(ctx, first, freshRevision(t)); e == nil {
		t.Fatal("backup consent")
	}
	if stranger.clock(ctx, first) == nil {
		t.Fatal("unpaired reader")
	}
	// Present the correct server trust but a different local client identity.
	wrong := peer{home: client.home, pinned: client.pinned, expires: client.expires, config: client.config.Clone()}
	wrong.config.Certificates = stranger.config.Certificates
	if wrong.clock(ctx, first) == nil {
		t.Fatal("wrong client certificate")
	}
	missing := peer{home: client.home, pinned: client.pinned, expires: client.expires, config: client.config.Clone()}
	missing.config.Certificates = nil
	if missing.clock(ctx, first) == nil {
		t.Fatal("missing client certificate")
	}
	stop()
	var leaked atomic.Int32
	impostor := (&receiver{peer: other}).server()
	impostor.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) })
	// Wrong peer knows the reader's public certificate, but is not its enrolled Mac.
	impostor.TLSConfig.ClientCAs = mac.config.ClientCAs
	impostor.TLSConfig.VerifyConnection = mac.config.VerifyConnection
	old, _ := serveFixture(t, impostor, first)
	if _, e := client.upload(ctx, old, freshRevision(t)); e == nil || leaked.Load() != 0 {
		t.Fatal("application request to impostor")
	}
	next, _ := serveFixture(t, s.server(), "127.0.0.1:0")
	if first == next || client.clock(ctx, next) != nil {
		t.Fatal("changed endpoint")
	}
	if err := exclusive(filepath.Join(mac.home, "revoked"), []byte("revoked")); err != nil {
		t.Fatal(err)
	}
	if client.clock(ctx, next) == nil || mac.active() {
		t.Fatal("revoked server")
	}
	if _, e := loadPeer(mac.home, macName); e == nil {
		t.Fatal("revocation lost after restart")
	}
}
func TestImmutableBackupDelivery(t *testing.T) {
	mac, client := pairFixture(t)
	dest := privateRoot(t)
	if os.Chmod(dest, 0700) != nil {
		t.Fatal("permissions")
	}
	s := &receiver{peer: mac, backups: dest}
	live := s.server()
	var lost atomic.Bool
	live.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lost.CompareAndSwap(false, true) {
			capture := &discardResponse{header: http.Header{}}
			s.ServeHTTP(capture, r)
			if capture.status != 200 {
				t.Error("upload failed", capture.status)
			}
			// Disconnect after the receiver has published the complete file.
			panic(http.ErrAbortHandler)
		}
		s.ServeHTTP(w, r)
	})
	addr, _ := serveFixture(t, live, "127.0.0.1:0")
	r := freshRevision(t)
	ctx := context.Background()
	if _, e := client.upload(ctx, addr, r); e == nil {
		t.Fatal("lost reply reported success")
	}
	ack, e := client.upload(ctx, addr, r)
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			x, e := client.upload(ctx, addr, r)
			if e != nil || x != ack {
				t.Error("retry changed acknowledgement")
			}
		}()
	}
	wg.Wait()
	r.State = bytes.Replace(r.State, []byte(`"owl"`), []byte(`"rabbit"`), 1)
	if _, e = client.upload(ctx, addr, r); !errors.Is(e, errDifferent) {
		t.Fatal("conflict overwritten", e)
	}
	files, e := os.ReadDir(dest)
	if e != nil || len(files) != 1 {
		t.Fatal("duplicate backups")
	}
	file := filepath.Join(dest, files[0].Name())
	p, data, e := inspectDesk(file)
	if e != nil || p.Digest != ack.Digest || !bytes.Contains(data, []byte("owl")) {
		t.Fatal("incorrect restore")
	}
	if restoreDesk(file, filepath.Join(privateRoot(t), "restored"), p.Digest) != nil {
		t.Fatal("unrestorable backup")
	}
	raw, _ := os.ReadFile(file)
	for _, k := range []string{"receipts", "storeId", "lineageId", "peer.pem", "identity.key"} {
		if bytes.Contains(raw, []byte(k)) {
			t.Fatal("transport data exported")
		}
	}
}

type discardResponse struct {
	header http.Header
	status int
}

func (d *discardResponse) Header() http.Header    { return d.header }
func (d *discardResponse) WriteHeader(status int) { d.status = status }
func (d *discardResponse) Write(data []byte) (int, error) {
	if d.status == 0 {
		d.status = 200
	}
	return len(data), nil
}

func TestFeedBoundariesAndPermissions(t *testing.T) {
	const now = 200000
	for _, age := range []int{-6, -5, 39, 40, 41} {
		raw := []byte(fmt.Sprintf(`{"status":"running","kind":"focus","remaining":500,"asof":%d}`, now-age))
		if validFeed("/v2/timer", raw, now) != (age >= -5 && age < 40) {
			t.Fatal(age)
		}
	}
	valid := `{"status":"snapshot","asof":199900,"checked":199999,"source":"Google Calendar","until":200100,"intervals":[[200020,200030]]}`
	if !validFeed("/v2/busy", []byte(valid), now) {
		t.Fatal("valid busy")
	}
	for _, bad := range []string{strings.Replace(valid, "200100", "200000", 1), strings.Replace(valid, "200020", "200040", 1), strings.Replace(valid, "200020", "null", 1), strings.Replace(valid, "Google Calendar", "Private title", 1), strings.Replace(valid, "{", `{"title":"Test",`, 1)} {
		if validFeed("/v2/busy", []byte(bad), now) {
			t.Fatal("unexpected busy content")
		}
	}
	if !validFeed("/v2/busy", []byte(`{"status":"unavailable","checked":199999,"intervals":[]}`), now) {
		t.Fatal("unavailable")
	}
	for _, address := range []string{"example.invalid:80", "0.0.0.0:80", "127.0.0.1:0", "203.0.113.7:443"} {
		if localEndpoint(address) {
			t.Fatal("invalid candidate")
		}
	}
	mac, client := pairFixture(t)
	if os.Chmod(filepath.Join(client.home, "identity.key"), 0644) != nil {
		t.Fatal("chmod")
	}
	if _, e := loadPeer(client.home, readerName); e == nil || client.active() {
		t.Fatal("unsafe key permissions")
	}
	if os.Chmod(mac.home, 0755) != nil || mac.active() {
		t.Fatal("unsafe home")
	}
}

func deliveryCall(t *testing.T, d *delivery, action string) linkStatus {
	t.Helper()
	w := httptest.NewRecorder()
	d.control(w, action)
	var status linkStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil {
		t.Fatal("delivery action", action, w.Code)
	}
	return status
}
func waitPass(t *testing.T, d *delivery) linkStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		current := d.state
		d.mu.Unlock()
		if !current.Running {
			return current
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sync pass did not finish")
	return linkStatus{}
}

// Use the normal receiver and the theme check from 31da4dd. A retry
// can also meet an upgraded receiver or a temporary service failure.
func oldBackup(t *testing.T, reply func() int) (*app, *delivery, string) {
	t.Helper()
	mac, client := pairFixture(t)
	root := privateRoot(t)
	dest := filepath.Join(root, "archive")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	a := openDesk(t, filepath.Join(root, "desk"), newDesk(time.Now()))
	edit(t, a, set("theme", "blueprint"), set("pet", "owl"))
	s := &receiver{peer: mac, backups: dest}
	server := s.server()
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			data, err := io.ReadAll(r.Body)
			p, raw, check := inspectBytes(data)
			var m fields
			if err != nil || check != nil || p.Legacy || !deskDecode(raw, &m) {
				t.Error("invalid backup")
				w.WriteHeader(400)
				return
			}
			switch reply() {
			case 503:
				w.WriteHeader(503)
				return
			case 0:
				if !deskEnum(m["theme"], "pixel", "quiet", "press", "clean", "auto", "shelf", "type") {
					w.WriteHeader(422)
					return
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		s.ServeHTTP(w, r)
	})
	before := dialReceiver
	dialReceiver = pipeDial(t, server)
	t.Cleanup(func() { dialReceiver = before })
	file := filepath.Join(root, "candidate")
	if exclusive(file, []byte("127.0.0.1:1")) != nil {
		t.Fatal("candidate")
	}
	d := newDelivery(client, file, a.db)
	t.Cleanup(d.stop)
	deliveryCall(t, d, "enable-backups")
	deliveryCall(t, d, "manual")
	return a, d, dest
}

func backupPass(t *testing.T, d *delivery) linkStatus {
	t.Helper()
	deliveryCall(t, d, "sync")
	waitPass(t, d)
	return deliveryCall(t, d, "status")
}

func TestRefusedBackupIsNamed(t *testing.T) {
	a, d, dest := oldBackup(t, func() int { return 0 })
	before := a.db.View()
	if got := backupPass(t, d); !got.Refused || got.Pending != "2" || got.Conflict || got.Confirmed != "" {
		t.Fatal("missing refusal for revision 2")
	}
	if files, err := os.ReadDir(dest); err != nil || len(files) != 0 || !bytes.Equal(a.db.View().Payload, before.Payload) {
		t.Fatal("refused desk was changed or archived")
	}
	expect(t, stateOf(t, a), map[string]string{"theme": `"blueprint"`, "pet": `"owl"`})
	edit(t, a, set("theme", "shelf"))
	if got := deliveryCall(t, d, "status"); got.Refused || got.Pending != "3" {
		t.Error("revision 3 still marked refused")
	}
	if got := backupPass(t, d); got.Refused || got.Confirmed != "3" || got.Pending != "" {
		t.Fatal("older look did not get through")
	}
	r, _ := a.current()
	_, raw, err := inspectDesk(filepath.Join(dest, r.LineageID+"-3.json"))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, raw, map[string]string{"theme": `"shelf"`, "pet": `"owl"`})
}

func TestRefusedBackupRetry(t *testing.T) {
	var status atomic.Int32
	_, d, _ := oldBackup(t, func() int { return int(status.Load()) })
	if !backupPass(t, d).Refused {
		t.Fatal("missing refusal")
	}
	status.Store(503)
	if !backupPass(t, d).Refused {
		t.Error("transport failure erased the refusal")
	}
	status.Store(200)
	if got := backupPass(t, d); got.Refused || got.Confirmed != "2" {
		t.Fatal("successful retry still marked refused")
	}
}

func TestRefusedBackupLate(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	a, d, _ := oldBackup(t, func() int {
		close(started)
		<-release
		return 0
	})
	deliveryCall(t, d, "sync")
	select {
	case <-started:
		edit(t, a, set("theme", "type"))
		close(release)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("backup never started")
	}
	waitPass(t, d)
	if got := deliveryCall(t, d, "status"); got.Refused || got.Pending != "3" {
		t.Fatal("late refusal for 2 marked 3")
	}
}

func TestRefusedBackupRestart(t *testing.T) {
	a, d, _ := oldBackup(t, func() int { return 0 })
	if !backupPass(t, d).Refused {
		t.Fatal("missing refusal")
	}
	d.stop()
	reopened := openDesk(t, a.dir, nil)
	next := newDelivery(d.client, d.endpointFile, reopened.db)
	defer next.stop()
	if got := deliveryCall(t, next, "enable-backups"); got.Refused || got.Pending != "2" {
		t.Fatal("restart carried a refusal without a new attempt")
	}
}

func TestRefusedBackupLineage(t *testing.T) {
	_, d, _ := oldBackup(t, func() int { return 0 })
	if !backupPass(t, d).Refused {
		t.Fatal("missing refusal")
	}
	other := openDesk(t, filepath.Join(privateRoot(t), "other"), newDesk(time.Now()))
	edit(t, other, set("theme", "shelf"))
	d.mu.Lock()
	d.db = other.db
	d.mu.Unlock()
	if got := deliveryCall(t, d, "status"); got.Refused || got.Pending != "2" {
		t.Fatal("refusal followed a revision into another lineage")
	}
}

func TestDeliveryEpochAndNewerRevision(t *testing.T) {
	mac, client := pairFixture(t)
	root := privateRoot(t)
	dest := filepath.Join(root, "archive")
	if os.Mkdir(dest, 0700) != nil {
		t.Fatal("archive")
	}
	db, e := store.Create(filepath.Join(root, "desk"), newDesk(time.Now()))
	if e != nil {
		t.Fatal(e)
	}
	a := newApp(db)
	for i := 1; i <= 11; i++ {
		if submit(a, example(i, i, []string{"cat", "owl"}[i%2])).Code != 200 {
			t.Fatal(i)
		}
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	s := &receiver{peer: mac, backups: dest}
	server := s.server()
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "/12") {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		s.ServeHTTP(w, r)
	})
	addr, _ := serveFixture(t, server, "127.0.0.1:0")
	file := filepath.Join(root, "candidate")
	if exclusive(file, []byte(addr)) != nil {
		t.Fatal("candidate")
	}
	d := newDelivery(client, file, db)
	defer d.stop()
	for _, action := range []string{"status", "enable-backups", "manual", "status"} {
		deliveryCall(t, d, action)
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected automatic traffic")
	}
	deliveryCall(t, d, "sync")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no backup")
	}
	if submit(a, example(12, 12, "cat")).Code != 200 {
		t.Fatal("local edit blocked")
	}
	close(release)
	state := waitPass(t, d)
	if state.Confirmed != "12" || state.Pending != "13" {
		t.Fatal("older reply cleared newer revision")
	}
	deliveryCall(t, d, "sync")
	state = waitPass(t, d)
	if state.Confirmed != "13" || state.Pending != "" {
		t.Fatal("latest revision missing")
	}
	deliveryCall(t, d, "paused")
	before := calls.Load()
	w := httptest.NewRecorder()
	d.control(w, "sync")
	if w.Code != 409 || calls.Load() != before {
		t.Fatal("sync while paused")
	}
	deliveryCall(t, d, "disable-backups")
	if files, err := os.ReadDir(dest); err != nil || len(files) != 2 {
		t.Fatal("disabling backups removed copies")
	}
}

func TestPauseCancelsInFlightFeed(t *testing.T) {
	mac, client := pairFixture(t)
	started, ended := make(chan struct{}), make(chan struct{})
	s := &receiver{peer: mac, timer: true, feed: func(ctx context.Context, _ string) ([]byte, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return []byte(fmt.Sprintf(`{"kind":"focus","status":"running","asof":%d,"remaining":42}`, time.Now().Unix())), nil
	}}
	addr, _ := serveFixture(t, s.server(), "127.0.0.1:0")
	file := filepath.Join(privateRoot(t), "candidate")
	if exclusive(file, []byte(addr)) != nil {
		t.Fatal("fixture")
	}
	d := newDelivery(client, file, nil)
	defer d.stop()
	deliveryCall(t, d, "automatic")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("not started")
	}
	deliveryCall(t, d, "paused")
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("request not cancelled")
	}
	status := deliveryCall(t, d, "status")
	if status.Mode != "paused" || status.Timer != nil || status.Busy != nil || status.Running {
		t.Fatal("old feed survived pause")
	}
}

func TestRefuseRedirectAndUnexpectedInput(t *testing.T) {
	mac, client := pairFixture(t)
	var followed atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed.Add(1) }))
	defer dest.Close()
	s := (&receiver{peer: mac}).server()
	s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
	})
	addr, _ := serveFixture(t, s, "127.0.0.1:0")
	if _, err := client.upload(context.Background(), addr, freshRevision(t)); err == nil || followed.Load() != 0 {
		t.Fatal("redirect followed")
	}
	for _, path := range []string{"/v2/clock?redirect=1", "/v2/commands", "/v2/exit", "/v2/backups/../../foo"} {
		if _, err := client.request(context.Background(), addr, path, nil); err == nil {
			t.Fatal("unknown route")
		}
	}
}

func TestReceiptRestartAndOfflineEdits(t *testing.T) {
	mac, client := pairFixture(t)
	root := privateRoot(t)
	dest := filepath.Join(root, "copies")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Create(filepath.Join(root, "desk"), newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	if submit(a, example(1, 1, "owl")).Code != 200 {
		t.Fatal("first save")
	}
	s := &receiver{peer: mac, backups: dest}
	server := s.server()
	var uploads atomic.Int32
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && uploads.Add(1) == 1 {
			capture := &discardResponse{header: http.Header{}}
			s.ServeHTTP(capture, r)
			if capture.status != 200 {
				t.Error("missing receiver copy")
			}
			panic(http.ErrAbortHandler)
		}
		s.ServeHTTP(w, r)
	})
	addr, _ := serveFixture(t, server, "127.0.0.1:0")
	file := filepath.Join(root, "candidate")
	if exclusive(file, []byte(addr)) != nil {
		t.Fatal("candidate")
	}
	start := func() *delivery {
		reopened, e := store.Open(filepath.Join(root, "desk"))
		if e != nil {
			t.Fatal(e)
		}
		d := newDelivery(client, file, reopened)
		t.Cleanup(d.stop)
		if st := deliveryCall(t, d, "status"); st.Mode != "paused" || st.Backup || st.Pending != "" || st.Confirmed != "" {
			t.Fatal("consent carried over")
		}
		return d
	}
	d := start()
	if st := deliveryCall(t, d, "enable-backups"); st.Pending != "2" || st.Confirmed != "" {
		t.Fatal("pending edit invisible while paused")
	}
	deliveryCall(t, d, "manual")
	deliveryCall(t, d, "sync")
	if st := waitPass(t, d); st.Confirmed != "" || st.Pending != "2" {
		t.Fatal("lost reply acknowledged")
	}
	d.stop()
	d = start()
	if st := deliveryCall(t, d, "enable-backups"); st.Pending != "2" || st.Confirmed != "" {
		t.Fatal("lost pending revision")
	}
	deliveryCall(t, d, "manual")
	deliveryCall(t, d, "sync")
	if st := waitPass(t, d); st.Confirmed != "2" || st.Pending != "" {
		t.Fatal("retry failed")
	}
	d.stop()
	d = start()
	if st := deliveryCall(t, d, "enable-backups"); st.Confirmed != "2" || st.Pending != "" {
		t.Fatal("verified receipt lost on restart")
	}
	deliveryCall(t, d, "manual")
	deliveryCall(t, d, "sync")
	waitPass(t, d)
	if uploads.Load() != 2 {
		t.Fatal("resent confirmed revision")
	}
	r, ok := readRecord(d.db.View())
	if !ok || !client.loadConfirmation(r).matches(r) {
		t.Fatal("missing saved receipt")
	}
	other := r
	other.CapturedMs++
	if client.loadConfirmation(other).Revision != "" || d.confirmation.matches(other) {
		t.Fatal("receipt matched different bytes at same revision")
	}
	other = r
	other.LineageID = secret()
	if client.loadConfirmation(other).Revision != "" || d.confirmation.matches(other) {
		t.Fatal("receipt crossed restore boundary")
	}
	another := &peer{home: client.home, pinned: []byte("different enrolled peer")}
	if another.loadConfirmation(r).Revision != "" {
		t.Fatal("receipt crossed peer boundary")
	}
	if err := os.WriteFile(client.receiptPath(r.LineageID), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	d.stop()
	d = start()
	if st := deliveryCall(t, d, "enable-backups"); st.Pending != "2" || st.Confirmed != "" {
		t.Fatal("damaged receipt treated as verified")
	}
	deliveryCall(t, d, "manual")
	deliveryCall(t, d, "sync")
	if st := waitPass(t, d); st.Confirmed != "2" || st.Pending != "" {
		t.Fatal("receipt repair failed")
	}
	if files, err := os.ReadDir(dest); err != nil || len(files) != 1 {
		t.Fatal("retry created another copy")
	}
	if submit(newApp(d.db), example(2, 2, "cat")).Code != 200 {
		t.Fatal("second save")
	}
	for _, action := range []string{"status", "paused", "status"} {
		if st := deliveryCall(t, d, action); st.Pending != "3" || st.Confirmed != "2" {
			t.Fatal("stale confirmation after edit", action)
		}
	}
	d.stop()
	d = start()
	if st := deliveryCall(t, d, "enable-backups"); st.Pending != "3" || st.Confirmed != "" {
		t.Fatal("newer edit mistaken for receipt")
	}
	if uploads.Load() != 3 {
		t.Fatal("implicit transfer")
	}
}

func TestDesktopConnectionSetup(t *testing.T) {
	root := privateRoot(t)
	home := filepath.Join(root, "sender")
	if _, err := createIdentity(home, readerName); err != nil {
		t.Fatal(err)
	}
	mac := filepath.Join(root, "receiver")
	fp, err := createIdentity(mac, macName)
	if err != nil {
		t.Fatal(err)
	}
	own, err := publicCard(home, readerName, "")
	if err != nil || !bytes.HasPrefix(own, []byte("-----BEGIN CERTIFICATE-----")) || bytes.Contains(own, []byte("PRIVATE")) {
		t.Fatal("public export")
	}
	for _, file := range []string{filepath.Join(home, "public.pem"), filepath.Join(mac, "identity.key")} {
		if _, err := publicCard(home, readerName, file); err == nil {
			t.Fatal("accepted wrong role or private material")
		}
	}
	candidate := filepath.Join(mac, "public.pem")
	data, err := publicCard(home, readerName, candidate)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := certificate(data, macName)
	if err != nil || fingerprint(cert.Raw) != fp {
		t.Fatal("preview mismatch")
	}
	if enroll(home, readerName, candidate, strings.Repeat("0", 64)) == nil {
		t.Fatal("ignored mismatch")
	}
	if err := enroll(home, readerName, candidate, fp); err != nil {
		t.Fatal(err)
	}
	if enroll(home, readerName, candidate, fp) == nil {
		t.Fatal("replaced existing enrollment")
	}
	if err := linkTool([]string{"revoke", "-home", home}); err != nil {
		t.Fatal(err)
	}
	if _, err := publicCard(home, readerName, ""); err == nil {
		t.Fatal("exported revoked identity")
	}
}

func TestCalendarRetryIndependentOfTimer(t *testing.T) {
	mac, client := pairFixture(t)
	var timers, calendars atomic.Int32
	s := &receiver{peer: mac, timer: true, busy: true, feed: func(_ context.Context, path string) ([]byte, error) {
		stamp := time.Now().Unix()
		if path == "/v2/timer" {
			timers.Add(1)
			return []byte(fmt.Sprintf(`{"kind":"focus","status":"idle","asof":%d,"remaining":0}`, stamp)), nil
		}
		switch calendars.Add(1) {
		case 1:
			return nil, errPeer
		case 2:
			return []byte(fmt.Sprintf(`{"status":"unavailable","checked":%d,"intervals":[]}`, stamp)), nil
		}
		return []byte(fmt.Sprintf(`{"status":"ok","asof":%d,"checked":%d,"until":%d,"source":"Mac Calendar","intervals":[]}`, stamp, stamp, stamp+3600)), nil
	}}
	addr, _ := serveFixture(t, s.server(), "127.0.0.1:0")
	file := filepath.Join(privateRoot(t), "candidate")
	if exclusive(file, []byte(addr)) != nil {
		t.Fatal("fixture")
	}
	d := newDelivery(client, file, nil)
	defer d.stop()
	deliveryCall(t, d, "automatic")
	for i, limit := range []time.Duration{11 * time.Second, 21 * time.Second} {
		waitPass(t, d)
		if remaining := time.Until(d.nextBusy); remaining <= 0 || remaining > limit {
			t.Fatalf("calendar retry %d delayed %v", i, remaining)
		}
		deliveryCall(t, d, "status")
		if calendars.Load() != int32(i+1) {
			t.Fatal("early retry")
		}
		d.mu.Lock()
		d.nextBusy = time.Time{}
		d.mu.Unlock()
		deliveryCall(t, d, "status")
	}
	status := waitPass(t, d)
	if calendars.Load() != 3 || timers.Load() != 1 || !bytes.Contains(status.Busy, []byte("until")) || time.Until(d.nextBusy) < 230*time.Second {
		t.Fatal("sources did not recover independently")
	}
	deliveryCall(t, d, "manual")
	deliveryCall(t, d, "status")
	if calendars.Load() != 3 || timers.Load() != 1 {
		t.Fatal("manual mode polled a source")
	}
}

func TestSharingPreflight(t *testing.T) {
	mac, client := pairFixture(t)
	root := privateRoot(t)
	db, err := store.Create(filepath.Join(root, "desk"), newDesk(time.Now()))
	if err != nil || submit(newApp(db), example(1, 1, "owl")).Code != 200 {
		t.Fatal("desk")
	}
	dest := filepath.Join(root, "archive")
	if os.Mkdir(dest, 0700) != nil {
		t.Fatal("archive")
	}
	var phase, puts, feeds atomic.Int32
	s := &receiver{peer: mac}
	server := s.server()
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			puts.Add(1)
		} else if r.URL.Path != "/v2/clock" {
			feeds.Add(1)
		}
		switch phase.Load() {
		case 1:
			r.Header.Del("X-Desk-Sharing")
		case 2:
			fmt.Fprintf(w, `{"epoch":%d,"offset":0,"sharing":{"backups":true,"timer":null,"calendar":false}}`, time.Now().Unix())
			return
		case 3:
			(&receiver{peer: mac, backups: dest}).ServeHTTP(w, r)
			return
		}
		s.ServeHTTP(w, r)
	})
	addr, _ := serveFixture(t, server, "127.0.0.1:0")
	file := filepath.Join(root, "candidate")
	if exclusive(file, []byte(addr)) != nil {
		t.Fatal("candidate")
	}
	d := newDelivery(client, file, db)
	defer d.stop()
	deliveryCall(t, d, "enable-backups")
	deliveryCall(t, d, "manual")
	for i := int32(0); i < 4; i++ {
		phase.Store(i)
		deliveryCall(t, d, "sync")
		status := waitPass(t, d)
		if i < 3 && (puts.Load() != 0 || status.Pending == "" || status.Confirmed != "") {
			t.Fatalf("phase %d: unapproved backup, PUT count %d", i, puts.Load())
		}
		if i == 0 && feeds.Load() != 0 {
			t.Fatal("requested disabled feed")
		}
		if status.Unavailable != (i == 2) {
			t.Fatal("wrong availability", i)
		}
		if i == 3 && (puts.Load() != 1 || status.Confirmed == "" || status.Pending != "") {
			t.Fatal("backup did not resume")
		}
	}
}

// Every start of the Kindle's own software loosens /var/local for a group.
// The pairing has to survive that, or each restart ends it.
func TestPairingSurvivesKindleRestart(t *testing.T) {
	_, client := pairFixture(t)
	home := client.home
	outside := filepath.Join(filepath.Dir(home), "outside")
	if os.WriteFile(outside, nil, 0644) != nil || os.Symlink(outside, filepath.Join(home, "link")) != nil ||
		os.Mkdir(filepath.Join(home, "folder"), 0755) != nil {
		t.Fatal("setup")
	}
	restart := func() {
		t.Helper()
		entries, _ := os.ReadDir(home)
		for _, entry := range entries {
			if entry.Type().IsRegular() && os.Chmod(filepath.Join(home, entry.Name()), 0660) != nil {
				t.Fatal("loosen", entry.Name())
			}
		}
		if os.Chmod(home, 0770|os.ModeSetgid) != nil {
			t.Fatal("loosen folder")
		}
	}
	mode := func(name string) os.FileMode {
		t.Helper()
		info, err := os.Lstat(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode() & (os.ModePerm | os.ModeSetgid)
	}
	old := reclaims
	defer func() { reclaims = old }()

	restart()
	reclaims = false
	if _, err := loadPeer(home, readerName); err == nil || client.usable() {
		t.Fatal("a loosened folder was trusted as it was")
	}
	reclaims = true
	if !client.usable() {
		t.Fatal("the pairing ended with the restart")
	}
	if _, err := loadPeer(home, readerName); err != nil {
		t.Fatal("the pairing could not be loaded after the restart")
	}
	for _, name := range []string{"identity.key", "peer.pem", "public.pem"} {
		if mode(name) != 0600 {
			t.Fatal(name, mode(name))
		}
	}
	if mode("") != 0700 || mode("folder") != 0755 {
		t.Fatal(mode(""), mode("folder"))
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0644 {
		t.Fatal("a link was followed")
	}

	// A power cut after some files: the folder is still loose, so it is finished.
	restart()
	if os.Chmod(filepath.Join(home, "identity.key"), 0600) != nil || !client.usable() || mode("peer.pem") != 0600 {
		t.Fatal("half the work was left")
	}
	// The group bit alone on a private folder is cleared too.
	if os.Chmod(home, 0700|os.ModeSetgid) != nil || !client.usable() || mode("") != 0700 {
		t.Fatal("the group bit stayed", mode(""))
	}
	// A file that is not a plain file of this user is never taken over.
	restart()
	if os.Remove(filepath.Join(home, "peer.pem")) != nil || os.Symlink(outside, filepath.Join(home, "peer.pem")) != nil {
		t.Fatal("swap")
	}
	if client.usable() {
		t.Fatal("a swapped certificate was trusted")
	}
}
