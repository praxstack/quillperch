package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"kindle-desk/panel/internal/store"
)

// The local control socket. Only the Mac app asks for it, with -control. The
// folder and socket modes keep other accounts out and every connection is
// checked against this user as well. There is no token to leak.
const maxSocketPath = 103 // sun_path holds 104 bytes with its terminator
const maxControlConns = 32
const maxControlWaits = 16
const maxOps = 1 << 20
const maxAgendaBody = 256 << 10

var errControl = errors.New("control socket unavailable")
var errControlLive = errors.New("control socket belongs to a running desk")

// serveControl starts the socket and returns a function that stops it. A
// failure leaves the desk itself untouched.
func (a *app) serveControl(path string) (func(), error) {
	ln, held, err := listenControl(path)
	if err != nil {
		return nil, err
	}
	mine, err := os.Lstat(path)
	if err != nil {
		ln.Close()
		held.Close()
		return nil, errControl
	}
	guarded := &userListener{UnixListener: ln, uid: uint32(os.Getuid()), slots: make(chan struct{}, maxControlConns), closed: make(chan struct{})}
	server := &http.Server{Handler: a.controlRoutes(), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	// One request per connection. Idle clients would otherwise hold every slot.
	server.SetKeepAlivesEnabled(false)
	go server.Serve(guarded)
	return func() {
		server.Close()
		// Let an edit that already holds the desk finish.
		a.mu.Lock()
		a.mu.Unlock()
		// Remove only our own socket, then let the next desk have the name.
		if now, err := os.Lstat(path); err == nil && os.SameFile(mine, now) {
			os.Remove(path)
		}
		held.Close()
	}, nil
}

// listenControl also returns the lock file. Keep it open while serving. The
// folder itself stays unlocked, because creating or restoring a desk locks it.
// The lock is what says a desk is alive: the system drops it when a process
// dies, while a busy socket can refuse connections just like a dead one.
func listenControl(path string) (_ *net.UnixListener, _ *os.File, err error) {
	if runtime.GOOS != "darwin" || !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > maxSocketPath {
		return nil, nil, errControl
	}
	// O_NOFOLLOW refuses a linked folder.
	folder, err := os.OpenFile(filepath.Dir(path), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, nil, errControl
	}
	defer folder.Close()
	info, err := folder.Stat()
	if err != nil || info.Mode().Perm()&0077 != 0 || !ownedByUser(info) {
		return nil, nil, errControl
	}
	lock, err := os.OpenFile(filepath.Join(filepath.Dir(path), "control.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, nil, errControl
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if info, err = lock.Stat(); err != nil || !info.Mode().IsRegular() || !ownedByUser(info) {
		return nil, nil, errControl
	}
	locked := false
	for i := 0; i < 40 && !locked; i++ { // a closing desk needs a moment
		if locked = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil; !locked {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !locked {
		return nil, nil, errControlLive
	}
	if old, err := os.Lstat(path); err == nil {
		if old.Mode().Type() != os.ModeSocket || !ownedByUser(old) {
			return nil, nil, errControl
		}
		if os.Remove(path) != nil {
			return nil, nil, errControl
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, errControl
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, nil, errControl
	}
	ln.SetUnlinkOnClose(false)
	if os.Chmod(path, 0600) != nil {
		ln.Close()
		os.Remove(path)
		return nil, nil, errControl
	}
	return ln, lock, nil
}

func ownedByUser(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Uid == uint32(os.Getuid())
}

// userListener drops connections from other users and bounds how many can be
// open, so a stuck client cannot use up the desk's file handles.
type userListener struct {
	*net.UnixListener
	uid    uint32
	slots  chan struct{}
	closed chan struct{}
	once   sync.Once
}

type slotConn struct {
	*net.UnixConn
	once    sync.Once
	release func()
}

func (c *slotConn) Close() error {
	c.once.Do(c.release)
	return c.UnixConn.Close()
}

func (l *userListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.UnixListener.Close()
}

func (l *userListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			<-l.slots
			return nil, err
		}
		if uid, ok := peerUser(conn); !ok || uid != l.uid {
			conn.Close()
			continue
		}
		return &slotConn{UnixConn: conn, release: func() { <-l.slots }}, nil
	}
}

// peerUser asks the kernel who is connected: getsockopt(SOL_LOCAL,
// LOCAL_PEERCRED) into struct xucred. The standard library has no wrapper.
func peerUser(conn *net.UnixConn) (uint32, bool) {
	var cred struct {
		Version, UID uint32
		Count        int16
		Groups       [16]uint32
	}
	raw, err := conn.SyscallConn()
	if err != nil || runtime.GOOS != "darwin" {
		return 0, false
	}
	size := uint32(unsafe.Sizeof(cred))
	var failed syscall.Errno
	err = raw.Control(func(fd uintptr) {
		_, _, failed = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, 0, 1, uintptr(unsafe.Pointer(&cred)), uintptr(unsafe.Pointer(&size)), 0)
	})
	return cred.UID, err == nil && failed == 0 && cred.Version == 0 && size >= 8
}

func (a *app) controlRoutes() http.Handler {
	waits := make(chan struct{}, maxControlWaits)
	mux := http.NewServeMux()
	a.nativeRoutes(mux)
	mux.HandleFunc("POST /connect", a.serveConnect)
	mux.HandleFunc("POST /notes", a.serveNotes)
	mux.HandleFunc("POST /pair", a.servePairing)
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		now, err := a.current()
		if err != nil {
			controlFail(w, 503, "recovery")
			return
		}
		state, last := "off", int64(0)
		if status := a.link().status; status != nil {
			state, last = status()
		}
		peer := map[string]any{"state": state, "lastSync": last}
		if a.timerHeld.Load() {
			peer["held"] = []string{"timer"}
		}
		features := []string{}
		if a.timerAllowed() {
			features = append(features, "follow")
		} else {
			// Without a word KiteString takes this for an older desk, and still
			// starts and stops the lengths such a desk knows.
			features = append(features, "timer-off")
		}
		controlReply(w, a.withNotesStatus(map[string]any{"version": buildVersion, "revision": decimal(now.Revision), "features": features, "peer": peer}))
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		now, err := a.current()
		if err != nil {
			controlFail(w, 503, "recovery")
			return
		}
		_, offset := deskNow().Zone()
		controlReply(w, map[string]any{"revision": decimal(now.Revision), "state": now.State, "offset": offset})
	})
	mux.HandleFunc("POST /ops", func(w http.ResponseWriter, r *http.Request) {
		body, ok := controlBody(w, r, maxOps)
		if !ok {
			return
		}
		base := uint64(0)
		if raw := r.URL.Query()["base"]; raw != nil {
			var err error
			if base, err = strconv.ParseUint(raw[0], 10, 64); err != nil || base == 0 || len(raw) != 1 {
				controlFail(w, 422, "invalid")
				return
			}
		}
		var ops []fields
		// The wrapper lets the store's checks for duplicate keys, nesting and
		// text encoding cover a list. The second decode rejects trailing data.
		if !store.ValidDocument([]byte(`{"ops":`+string(body)+`}`)) || !deskDecode(body, &ops) {
			controlFail(w, 422, "invalid")
			return
		}
		if !a.timerAllowed() {
			for _, op := range ops {
				if deskEnum(op["kind"], "Follow", "Finish") {
					controlFail(w, 422, "invalid")
					return
				}
			}
		}
		if !a.picturesHeld(ops) {
			controlFail(w, 422, "picture")
			return
		}
		rev, err := a.applyTo(base, ops)
		switch {
		case errors.Is(err, errMoved):
			controlFail(w, 409, "moved")
		case errors.Is(err, errEdit):
			controlFail(w, 422, "invalid")
		case err != nil:
			controlFail(w, 503, "unsaved")
		default:
			controlReply(w, map[string]string{"revision": decimal(rev)})
		}
	})
	mux.HandleFunc("GET /changes", func(w http.ResponseWriter, r *http.Request) {
		after, err := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		if err != nil {
			controlFail(w, 422, "invalid")
			return
		}
		select {
		case waits <- struct{}{}:
			defer func() { <-waits }()
		default:
			controlFail(w, 503, "busy")
			return
		}
		// The read limit covers the request, not the wait that follows it.
		c := http.NewResponseController(w)
		_ = c.SetReadDeadline(time.Time{})
		_ = c.SetWriteDeadline(time.Now().Add(35 * time.Second))
		controlReply(w, map[string]string{"revision": decimal(a.waitChange(r, after, 25*time.Second))})
	})
	mux.HandleFunc("GET /agenda", func(w http.ResponseWriter, r *http.Request) {
		data, err := loadAgenda(a.dir)
		if err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	})
	mux.HandleFunc("PUT /agenda", func(w http.ResponseWriter, r *http.Request) {
		body, ok := controlBody(w, r, maxAgendaBody)
		if !ok {
			return
		}
		if a.recovery != nil {
			controlFail(w, 503, "recovery")
		} else if a.acceptNativeAgenda(body) != nil {
			controlFail(w, 422, "invalid")
		} else {
			a.calendars.Add(1)
			a.announce()
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("POST /asset", func(w http.ResponseWriter, r *http.Request) {
		body, ok := controlBody(w, r, maxAsset)
		if !ok {
			return
		}
		if a.recovery != nil {
			controlFail(w, 503, "recovery")
			return
		}
		id, err := putAsset(a.dir, body)
		if err != nil {
			controlFail(w, 422, "invalid")
			return
		}
		controlReply(w, map[string]string{"id": id})
	})
	return mux
}

// picturesHeld refuses a wallpaper whose picture is not on this Mac. Sync does
// not come through here: there the picture may follow the desk.
func (a *app) picturesHeld(ops []fields) bool {
	for _, op := range ops {
		id := ""
		if deskEnum(op["kind"], "AddWallpaper") {
			id = rowID(op["value"])
		} else if deskEnum(op["kind"], "SetPreference") && deskEnum(op["name"], "wallpaper") {
			id, _ = deskString(op["value"])
		}
		if _, err := getAsset(a.dir, id); assetID.MatchString(id) && err != nil {
			return false
		}
	}
	return true
}

func controlBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		controlFail(w, 413, "too large")
	}
	return body, err == nil
}

func controlReply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func controlFail(w http.ResponseWriter, code int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": reason})
}

// The parent reads one line per request after the launch URL. A late WebKit
// reply must never satisfy a later request, even after a client disconnects.
func (a *app) nativeRoutes(mux *http.ServeMux) {
	request := func(w http.ResponseWriter, r *http.Request, line string) bool {
		select {
		case a.native <- line:
			return true
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
		controlFail(w, 503, "window")
		return false
	}
	mux.HandleFunc("POST /close", func(w http.ResponseWriter, r *http.Request) {
		if request(w, r, "close") {
			w.WriteHeader(204)
		}
	})
	// Each kind has one slot and its own reply namespace.
	pair := func(route, name, mime string, limit int64, args func(http.ResponseWriter, *http.Request) (string, bool)) {
		var pending sync.Map
		slot := make(chan struct{}, 1)
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			suffix, ok := args(w, r)
			if !ok {
				return
			}
			select {
			case slot <- struct{}{}:
				defer func() { <-slot }()
			default:
				controlFail(w, 503, "window")
				return
			}
			id, reply := secret(), make(chan []byte, 1)
			pending.Store(id, reply)
			defer pending.Delete(id)
			if !request(w, r, name+" "+id+suffix) {
				return
			}
			select {
			case data := <-reply:
				if len(data) > 0 {
					w.Header().Set("Content-Type", mime)
					w.Header().Set("Cache-Control", "no-store")
					w.Write(data)
					return
				}
			case <-r.Context().Done():
				return
			case <-time.After(10 * time.Second):
			}
			controlFail(w, 503, "window")
		})
		mux.HandleFunc("PUT /"+name+"/{id}", func(w http.ResponseWriter, r *http.Request) {
			ch, ok := pending.LoadAndDelete(r.PathValue("id"))
			if !ok {
				w.WriteHeader(404)
				return
			}
			data, ok := controlBody(w, r, limit)
			if !ok {
				data = nil
			}
			ch.(chan []byte) <- data
			if ok {
				w.WriteHeader(204)
			}
		})
	}

	pair("GET /screenshot", "snapshot", "image/png", 8<<20, func(http.ResponseWriter, *http.Request) (string, bool) { return "", true })
	pair("POST /reminders", "reminders", "application/json", 1<<20, calendarArgs)
	pair("POST /calendar", "calendar", "application/json", 1<<20, calendarArgs)
}

func calendarArgs(w http.ResponseWriter, r *http.Request) (string, bool) {
	body, ok := controlBody(w, r, 4096)
	if !ok {
		return "", false
	}
	var q map[string]string
	if store.ValidDocument(body) && json.Unmarshal(body, &q) == nil {
		target := q["target"]
		reminders := r.URL.Path == "/reminders"
		switch q["action"] {
		case "status", "account", "disconnect":
			ok = !reminders && len(q) == 1
		case "list", "allow":
			ok = len(q) == 1
		case "share", "unshare", "items", "complete":
			ok = reminders == (q["action"] == "items" || q["action"] == "complete") && len(q) == 2 && strings.TrimSpace(target) != "" && strings.IndexFunc(target, unicode.IsControl) < 0
		default:
			ok = false
		}
		if ok {
			// Queued pipe lines may outlive the caller. Expire changes and
			// permission prompts before the helper stops waiting for a reply.
			q["until"] = strconv.FormatInt(time.Now().Add(9*time.Second).UnixMilli(), 10)
			return " " + base64.StdEncoding.EncodeToString(encoded(q)), true
		}
	}
	controlFail(w, 422, "invalid")
	return "", false
}
