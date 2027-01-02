// The desk always binds loopback. Only the separate opt-in link service can bind a private LAN address.
package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"kindle-desk/panel/internal/store"
)

const host = "127.0.0.1:8788"
const origin = "http://" + host
const buildVersion = "0.29.1"

//go:embed web
var assets embed.FS

func secret() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("system random source unavailable")
	}
	return hex.EncodeToString(b[:])
}

func deskNow() time.Time { return time.Now().In(deskZone()) }

func newDesk(t time.Time) []byte {
	return []byte(`{"day":"` + t.Format("2006-01-02") + `","tasks":["","","",""],"done":[],"duration":25,"left":1500,"count":0,"history":{},"journal":{},"events":[],"reviews":{},"extra":[],"theme":"pixel","pet":"cat","pixelDefaultApplied":true,"face":"both","format":"12","rotation":"portrait","quote":"start"}`)
}

type app struct {
	cookieMu             sync.Mutex
	connectors           *registry
	readerConnectors     atomic.Pointer[map[string]string]
	notesMu              sync.Mutex
	dailyWait, inboxWait noteWait
	ownWaits             map[string]*noteWait // notesMu guards all three waits
	marks                highlightBox
	replaced             replacedPriorities
	notesProblem         atomic.Pointer[string]
	usb                  string
	rebuilt              atomic.Bool // in this launch, and not told yet
	restart              bool
	native               chan string // private requests for the supervising Mac app
	clockBase            time.Time
	wallBase             int64
	uptimeBase           int64
	listenHost           string
	delivery             *delivery
	uncertain            *store.Snapshot
	recovery             *recoveryNotice
	display              displayLease
	drafts               draftFile
	finishDisplay        func() error
	light                func(context.Context, string) (int, error)
	finger               *finger
	mu                   sync.Mutex
	db                   *store.Store
	grant, cookie, write string
	previousWriter       string
	expires              time.Time
	done                 chan struct{}
	exiting              atomic.Bool // Exit was accepted and is cleaning up
	dir                  string      // holds the pictures beside the desk
	noticeMu             sync.Mutex
	notice               chan struct{}
	keptMu               sync.Mutex    // held while a kept file is renamed or rewritten
	calendars            atomic.Uint64 // counts calendar copies taken or removed
	capturesFull         atomic.Bool   // open thoughts do not fit together
	years                yearCache
	yearsEdited          bool                                  // a year file has an edit that the revision does not show yet
	tidyNow              chan struct{}                         // the other device turned out to know the archive
	peerArchives         atomic.Bool                           // both hold one desk, and the other device can read a trimmed one
	timerHeld            atomic.Bool                           // a peer cannot read this timer
	looked               atomic.Pointer[time.Time]             // when the page last asked for news
	linkMu               sync.RWMutex                          // guards the four fields that sync sets
	stopSync             func()                                // set while sync runs
	pairing              *macPairing                           // Mac only: shows a pairing code
	dialing              *readerPairing                        // reader only: takes one
	peerStatus           func() (state string, lastSync int64) // set by sync, read by the control socket
	sendScreen           func(context.Context) bool            // reader only
	syncNow              func(context.Context) bool            // exchange the whole desk at once
	pairEnds             time.Time                             // when the pairing used by sync runs out
	headless             bool                                  // no app around this helper, see headless.go
	closing              chan struct{}                         // closes when pixel asks a headless helper to stop
	closeOnce            sync.Once
	leaving              chan struct{} // closes before a graceful shutdown, to end waiting requests
}

func newApp(db *store.Store) *app {
	a := &app{listenHost: host, db: db, grant: secret(), cookie: secret(), write: secret(), expires: time.Now().Add(5 * time.Minute), done: make(chan struct{}), leaving: make(chan struct{}), closing: make(chan struct{}), tidyNow: make(chan struct{}, 1)}
	a.display.onWake = a.look
	return a
}

func sameSecret(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// ownPage reports whether a program of this user, or of the system, asks.
func (a *app) ownPage(from string) bool {
	user, ok := pageUser(from, a.listenHost)
	return ok && (user == uint32(os.Getuid()) || user == 0)
}

// newCookie ends every page that is open.
func (a *app) newCookie() {
	a.cookieMu.Lock()
	defer a.cookieMu.Unlock()
	a.cookie = secret()
}

func (a *app) hasCookie(r *http.Request) bool {
	c, err := r.Cookie("pixel_session")
	a.cookieMu.Lock() // not a.mu, which a slow save holds
	defer a.cookieMu.Unlock()
	return err == nil && sameSecret(c.Value, a.cookie)
}

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Host != a.listenHost || r.URL.RawQuery != "" {
		w.WriteHeader(403)
		return
	}
	path := r.URL.Path
	if a.live(w, r, path) {
		return
	}
	if r.Method == "GET" {
		switch path {
		case "/v2/health":
			w.Header().Set("Content-Type", "application/json")
			health := map[string]any{"build": buildVersion, "ready": a.recovery == nil && !a.exiting.Load() && a.display.ready()}
			if a.usb != "" && a.recovery != nil && a.recovery.Reason == "first" && !a.exiting.Load() {
				health["first"] = true
			}
			// Only one word, and only on the Kindle, where a file alone cannot tell
			// whether the pairing is accepted.
			if a.usb != "" && a.recovery == nil {
				health["syncState"] = cmp.Or(a.peerNews(), "off")
			}
			json.NewEncoder(w).Encode(health)
			return
		case "/":
			path = "/index.html"
		case "/screens.js", "/desk.js", "/desk.css", "/views.css", "/quotes.js", "/faces.js", "/wallpapers.js", "/views.js", "/now.js", "/pets.js", "/sync.js", "/offline.js", "/display.js":
		default:
			w.WriteHeader(404)
			return
		}
		data, err := assets.ReadFile("web" + path)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		if a.headless && path == "/index.html" {
			data = bytes.Replace(data, []byte("<body "), []byte("<body data-helper "), 1)
		}
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(data))
		return
	}
	if r.Method != "POST" || r.Header.Get("Origin") != "http://"+a.listenHost {
		w.WriteHeader(403)
		return
	}
	key := r.Header.Get("X-Pixel")
	limit := int64(128)
	if path == "/v2/commands" {
		limit = 4 << 20
	} else if path == "/v2/drafts" {
		limit = maxDraftBytes
	} else if path == "/v2/kept" {
		limit = 16 << 10
	}
	// Only the page holds the cookie. Look before keeping a body in memory.
	if path != "/v2/session" && !a.hasCookie(r) {
		w.WriteHeader(403)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	if path == "/v2/lease" || path == "/v2/drafts" {
		select {
		case <-a.done:
			w.WriteHeader(403)
			return
		default:
		}
		if path == "/v2/drafts" {
			a.drafts.save(w, key, r.Header.Get("X-Pixel-Draft"), body)
		} else {
			a.display.heartbeat(w, key, string(body))
		}
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	select {
	case <-a.done:
		w.WriteHeader(403)
		return
	default:
	}
	// Another page can have taken over while the body was on its way.
	if path != "/v2/session" && !a.hasCookie(r) {
		w.WriteHeader(403)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if path == "/v2/session" {
		if key != "open" || a.grant == "" || !sameSecret(string(body), a.grant) || !time.Now().Before(a.expires) {
			w.WriteHeader(403)
			return
		}
		if a.headless && !a.ownPage(r.RemoteAddr) {
			w.WriteHeader(403)
			return
		}
		a.grant = ""
		if a.headless { // the page before this one is locked now
			a.newCookie()
		}
		http.SetCookie(w, &http.Cookie{Name: "pixel_session", Value: a.cookie, Path: "/v2/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		a.view(w)
		return
	}
	if a.grant != "" && !a.headless {
		w.WriteHeader(403)
		return
	}
	if path == "/v2/newer" {
		a.useNewer(w, key, body)
		return
	}
	if path == "/v2/start" {
		a.startDesk(w, key, body)
		return
	}
	if path == "/v2/view" && key == "view" {
		a.view(w)
		return
	}
	if path == "/v2/exit" {
		if len(body) != 0 || !a.display.accepts(key, false, time.Now()) {
			w.WriteHeader(403)
			return
		}
	} else if path == "/v2/commands" && key != "" && key == a.previousWriter {
		w.WriteHeader(401)
		return
	} else if a.recovery != nil || key != a.write {
		w.WriteHeader(403)
		return
	}
	switch path {
	case "/v2/delivery":
		if a.delivery == nil {
			w.WriteHeader(403)
			return
		}
		a.delivery.control(w, string(body))
	case "/v2/clock":
		now := deskNow()
		json.NewEncoder(w).Encode(map[string]any{"epoch": now.UnixMilli(), "trusted": !a.clockChanged(now), "uptime": readerUptime()})
	case "/v2/light":
		a.serveLight(w, r, string(body))
	case "/v2/finger":
		a.serveFinger(w)
	case "/v2/commands":
		a.command(w, body)
	case "/v2/kept":
		a.serveKept(w, string(body))
	case "/v2/archive":
		a.serveArchive(w, string(body))
	case "/v2/refresh":
		a.refresh(w)
	case "/v2/exit":
		http.SetCookie(w, &http.Cookie{Name: "pixel_session", Path: "/v2/", HttpOnly: true, MaxAge: -1})
		if a.headless { // the page ends, the desk keeps syncing
			a.newCookie()
			a.write = secret()
			a.drafts.close()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// A closing desk must not look ready to pixel kindle open.
		a.exiting.Store(true)
		if a.finishDisplay != nil {
			// All saves have drained under mu. Do not acknowledge shutdown
			// until the watchdog has restored its own display changes.
			controller := http.NewResponseController(w)
			_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if err := a.finishDisplay(); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"display": "uncertain"})
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
		// All mutations finish under mu before exit. Flush the acknowledgement
		// before closing speculative browser sockets that never sent a request.
		// An authorized Exit is final even if the browser disconnects
		// during the response. Recovery has no watchdog to reap the server.
		_ = http.NewResponseController(w).Flush()
		close(a.done)
	default:
		w.WriteHeader(404)
	}
}

func (a *app) view(w http.ResponseWriter) {
	if a.recovery != nil {
		a.recoveryView(w)
		return
	}
	if !a.recheck() {
		w.WriteHeader(503)
		return
	}
	writer := secret()
	pending, draftErr := a.drafts.open(a.dir, writer)
	a.previousWriter, a.write = a.write, writer
	v := a.db.View()
	r, ok := readRecord(v)
	if !ok {
		w.WriteHeader(503)
		return
	}
	if changed, err := a.moveLocalDrafts(r.State, &pending); err != nil {
		w.WriteHeader(503)
		return
	} else if changed {
		v = a.db.View()
		r, ok = readRecord(v)
		if !ok {
			w.WriteHeader(503)
			return
		}
	}
	now := deskNow()
	a.anchorClock(now)
	_, offset := now.Zone()
	_, e := os.Lstat(filepath.Join(a.dir, rebuiltMark))
	json.NewEncoder(w).Encode(map[string]any{
		"usb": a.usb != "", "previous": a.hasPrevious(), "repaired": e == nil || a.rebuilt.Load(),
		"generation": decimal(v.Generation), "revision": decimal(r.Revision),
		"sequence": decimal(r.Sequence), "prefix": secret()[:32],
		"state": r.State, "pendingDrafts": pending, "draftNotice": draftErr != nil, "token": a.write, "display": a.display.rotate(), "watch": a.display.pipe != nil,
		"epoch": now.Unix(), "uptime": a.uptimeBase, "offset": offset, "delivery": a.delivery != nil,
	})
}

// A read-only reader warning has no display watchdog. Keep its instructions
// visible but release the port and launcher even if the browser goes away.
const readerRecoveryLimit = 2 * time.Minute
const readerRecoveryStartup = lifetime

func run(dir string, create, supervised, watch, recoveryUI, isolated bool, peerHome, endpointFile, syncHome, syncListen, control string) (result error) {
	if _, err := assets.ReadFile("web/index.html"); err != nil {
		return errors.New("use the offline bundle builder")
	}
	headless := control != "" && headlessTarget() && !supervised
	if info, err := os.Stdout.Stat(); !headless && (err != nil || info.Mode()&os.ModeNamedPipe == 0) {
		return errors.New("launch via the private desktop wrapper")
	}
	addr := host
	if isolated {
		addr = "127.0.0.1:0"
	}
	patience := 8 * time.Second
	if watch {
		patience = 0 // the tile's lock already keeps a second copy out
	}
	ln, err := listenSoon(addr, patience)
	if err != nil {
		return errors.New("offline port in use")
	}
	defer ln.Close()
	var usb string
	if watch {
		closeOnExec(9) // Keep the tile lock out of the display watchdog.
		usb = os.Getenv("PIXEL_USB")
	}
	conflict := usb != "" && bothDesks(usb)
	var db *store.Store
	rebuilt := false
	if conflict {
		err = store.ErrRecovery
	} else if create {
		db, err = store.Create(dir, newDesk(time.Now()))
	} else if watch {
		// On the Kindle the only other way out is a USB cable and a Mac.
		db, rebuilt, err = openStore(dir)
	} else {
		db, err = store.Open(dir)
	}
	var warning *recoveryNotice
	valid := false
	if err == nil && db != nil {
		_, valid = readRecord(db.View())
	}
	if !valid {
		if !recoveryUI || create {
			return errors.New("cannot open desk safely; preserve the directory and check both copies")
		}
		warning = notice(db, err)
		// A missing folder can also indicate disconnected storage. Only
		// explain provisioning here. Never create data on a failed launch.
		if watch {
			if _, e := os.Lstat(dir); os.IsNotExist(e) {
				warning = &recoveryNotice{Reason: "missing"}
				if usb != "" {
					warning = usbNotice(usb, dir)
				}
			}
		}
	}
	if conflict {
		warning = &recoveryNotice{Reason: "both"}
	} else if watch {
		if displayPending(filepath.Join(dir, "display.pending")) {
			if !recoveryUI {
				return recoveryNeeded
			}
			warning = &recoveryNotice{Reason: "display"}
		}
	}
	if usb != "" && !conflict {
		if _, e := os.Lstat(dir); e == nil && rememberDesk(usb) != nil && warning == nil {
			return errSave
		}
	}
	readerRecovery := watch && warning != nil
	if warning != nil {
		db = nil
		watch = false
	}
	a := newApp(db)
	a.listenHost = ln.Addr().String()
	a.dir = dir
	if a.headless = headless; headless {
		a.grant = "" // pixel open asks for a page
	}
	a.recovery = warning
	a.usb = usb
	a.rebuilt.Store(rebuilt)
	if warning != nil && warning.Reason != "first" {
		a.recordStatus(warning.Reason, 0)
	}
	var recoveryDeadline <-chan time.Time
	if readerRecovery {
		a.expires = time.Now().Add(readerRecoveryStartup)
		timer := time.NewTimer(readerRecoveryLimit)
		defer timer.Stop()
		recoveryDeadline = timer.C
	}
	if warning == nil && peerHome != "" && endpointFile != "" {
		if client, err := loadPeer(peerHome, readerName); err == nil {
			a.delivery = newDelivery(client, endpointFile, db)
			defer a.delivery.stop()
		}
	}
	if warning == nil {
		syncHome = a.offerPairing(control, syncHome, syncListen)
	}
	if control != "" {
		if warning == nil {
			a.connectors = newConnectors(a)
			a.connectors.native = nativeClient(control)
			index, _ := assets.ReadFile("web/index.html")
			a.connectors.desktop = !isolated && bytes.Contains(index, []byte("data-native-mac"))
		}
		a.native = make(chan string)
		// The desk works without its control socket, so only report a failure.
		// The app's own window shows it. Nobody reads its error output.
		if stop, err := a.serveControl(control); err != nil && headless {
			return err // nobody could reach it
		} else if err != nil {
			fmt.Fprintln(os.Stderr, err)
			go func() {
				select {
				case a.native <- "control failed":
				case <-a.leaving:
				}
			}()
		} else {
			defer stop()
		}
		if a.connectors != nil {
			if a.connectors.desktop || headless {
				a.connectors.start()
			} else {
				go a.runNotes()
			}
		}
	}
	if warning == nil {
		a.followPair(syncHome, syncListen)
		defer func() { a.pairing.close(); a.dialing.close(); a.endSync() }()
	}
	if warning == nil {
		go a.keepTidy()
	}
	var watchDone <-chan struct{}
	var watchdog *watchResult
	var watchPipe io.WriteCloser
	if watch {
		defer func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			// Without a page there was no heartbeat, so the display was never
			// touched. The launcher has the words for this.
			if result != nil && a.grant != "" {
				result = neverOpened
			}
		}()
		pipe, wait, err := startWatch(dir, &a.display)
		if err != nil {
			return err
		}
		watchPipe = pipe
		a.display.pipe = pipe
		watchdog = wait
		watchDone = wait.done
		a.light = readerLight
		a.finger = &finger{open: openTouch, rest: 2 * time.Minute}
		a.finishDisplay = func() error {
			pipe.Close()
			select {
			case <-wait.done:
				return wait.err
			case <-time.After(26 * time.Second):
				return recoveryNeeded
			}
		}
		defer func() {
			pipe.Close()
			<-wait.done
			if wait.err != nil {
				result = recoveryNeeded
			}
		}()
	}
	// A browser may preconnect without sending a request. Bound header wait
	// below the shutdown grace period while allowing longer bodies and saves.
	server := &http.Server{Handler: a, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	stopped := make(chan error, 1)
	// The parent consumes the one-time launch URL on a private pipe. Never log it.
	if !headless {
		if _, err := fmt.Println("http://" + a.listenHost + "/#" + a.grant); err != nil {
			return err
		}
	}
	// Keep the launch URL first, even if a request arrived during startup.
	if a.native != nil && !headless {
		go func() {
			for {
				select {
				case request := <-a.native:
					if _, err := fmt.Println(request); err != nil {
						return
					}
				case <-a.leaving:
					return
				}
			}
		}()
	}
	var parentGone chan struct{}
	if supervised {
		parentGone = make(chan struct{})
		go func() { io.Copy(io.Discard, os.Stdin); close(parentGone) }()
	} else if headless {
		parentGone = a.closing
		stop := onStop()
		go func() { <-stop; a.closeOnce.Do(func() { close(a.closing) }) }()
	}
	go func() { stopped <- server.Serve(ln) }()
	defer server.Close()
	leave := sync.OnceFunc(func() { close(a.leaving) })
	expiry := time.NewTimer(time.Until(a.expires))
	defer expiry.Stop()
	for {
		select {
		case <-watchDone:
			// Stop accepting new requests but let an acknowledged edit finish.
			leave()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if shutdownErr := server.Shutdown(ctx); shutdownErr != nil {
				return shutdownErr
			}
			if watchdog.err != nil {
				return recoveryNeeded
			}
			select {
			case <-a.done:
				return nil
			default:
				return errors.New("display lease ended; reopen from the launcher")
			}
		case <-parentGone:
			leave()
			if watch {
				watchPipe.Close()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return server.Shutdown(ctx)
		case <-a.done:
			if a.restart {
				return restartDesk
			}
			return server.Close()
		case err := <-stopped:
			return err
		case <-recoveryDeadline:
			leave()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return server.Shutdown(ctx)
		case <-expiry.C:
			a.mu.Lock()
			unused := a.grant != "" && !a.headless
			a.mu.Unlock()
			if unused {
				return errors.New("unused launch grant expired")
			}
		}
	}
}

// listenSoon waits for a port. A copy that was just stopped by force holds it
// for a few seconds more.
func listenSoon(addr string, patience time.Duration) (net.Listener, error) {
	for end := time.Now().Add(patience); ; time.Sleep(200 * time.Millisecond) {
		ln, err := net.Listen("tcp4", addr)
		if err == nil || !time.Now().Before(end) {
			return ln, err
		}
	}
}

var neverOpened = errors.New("the page never opened this desk")

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-check-display" && readerTarget() {
		if bothDesks("/mnt/us") || displayPending("/mnt/us/pixel-data/desk/display.pending") ||
			displayPending("/mnt/us/pixel-offline/desk/display.pending") {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-doctor" && readerTarget() {
		json.NewEncoder(os.Stdout).Encode((&app{usb: "/mnt/us"}).report())
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "-new-reader-copy" {
		if readerTarget() || emptyReaderCopy(os.Args[2], deskNow()) != nil {
			fmt.Fprintln(os.Stderr, "Could not prepare a separate reader copy. Preserve existing folders.")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "-link" {
		if err := linkTool(os.Args[2:]); err != nil {
			if errors.Is(err, errDifferent) {
				fmt.Fprintln(os.Stderr, "Backup conflict. Keep both copies. Stop uploads.")
			} else {
				fmt.Fprintln(os.Stderr, "Link operation failed. Check enrollment, permissions and the selected endpoint.")
			}
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "-display-child" {
		if err := readerWatch(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	peerHome := flag.String("peer-home", "", "optional enrolled private directory")
	endpoint := flag.String("mac-address-file", "", "private candidate file for opt-in delivery")
	syncHome := flag.String("sync-home", "", "paired private directory: keep this desk and its twin alike")
	syncListen := flag.String("sync-listen", "", "listen for the reader on one private address instead of all of them")
	recoveryUI := flag.Bool("recovery-ui", false, "allow a read-only startup explanation on supervised launches")
	watch := flag.Bool("display-watch", false, "reader display watchdog (requires supervision)")
	dir := flag.String("store", "", "dedicated local directory")
	create := flag.Bool("create", false, "explicitly create a new desk")
	supervised := flag.Bool("supervised", false, "stop when the parent pipe closes")
	action := flag.String("transfer", "", "export, preview or restore")
	file := flag.String("file", "", "portable desk file")
	digest := flag.String("expected", "", "previewed file checksum")
	isolated := flag.Bool("isolated-port", false, "use a private test listener for supervised desktop fixtures")
	control := flag.String("control", "", "absolute path of the local control socket (supervised, not on a Kindle)")
	headless := flag.Bool("headless", false, "run the desk and its sync without the Mac app (not on a Mac or Kindle)")
	flag.Parse()
	if *headless {
		if !headlessTarget() || flag.NArg() != 0 || flag.NFlag() > 2 || flag.NFlag() == 2 && *syncListen == "" {
			flag.Usage()
			os.Exit(2)
		}
		if err := runHeadless(*syncListen); err != nil {
			complain(err)
			os.Exit(1)
		}
		return
	}
	if *control != "" && (!*supervised || *watch || readerTarget() || *action != "") {
		flag.Usage()
		os.Exit(2)
	}
	if *isolated && (!*supervised || *watch || readerTarget() || *action != "") {
		flag.Usage()
		os.Exit(2)
	}
	if *recoveryUI && (!*supervised || *action != "") {
		flag.Usage()
		os.Exit(2)
	}
	if *watch {
		if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			fmt.Fprintln(os.Stderr, "reader supervisor pipe required")
			os.Exit(2)
		}
	}
	if *watch && (!*supervised || *action != "" || !readerTarget()) {
		flag.Usage()
		os.Exit(2)
	}
	if *action != "" {
		if *file == "" || (*dir == "" && *action != "preview") || *create || *supervised || flag.NArg() != 0 || transfer(*action, *dir, *file, *digest) != nil {
			fmt.Fprintln(os.Stderr, "Transfer failed. Preserve the original files and check the destination.")
			os.Exit(1)
		}
		return
	}
	if *dir == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dir, *create, *supervised, *watch, *recoveryUI, *isolated, *peerHome, *endpoint, *syncHome, *syncListen, *control); err != nil {
		if errors.Is(err, restartDesk) {
			os.Exit(20)
		}
		if errors.Is(err, neverOpened) {
			os.Exit(21)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
