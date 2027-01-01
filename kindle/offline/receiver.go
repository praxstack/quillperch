package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

var errFeedDenied = errors.New("feed access denied")

type acknowledgement struct {
	Lineage  string `json:"lineage"`
	Revision string `json:"revision"`
	Digest   string `json:"digest"`
}
type receiver struct {
	onAvailability func(bool)
	peer           *peer
	backups        string
	feed           func(context.Context, string) ([]byte, error)
	busy, timer    bool
}

var backupPath = regexp.MustCompile("^/v2/backups/([0-9a-f]{48})/([1-9][0-9]{0,19})$")
var errUntrusted = errors.New("certificate not enrolled")
var errDifferent = errors.New("different contents already stored for this revision")
var errUnread = errors.New("the paired Mac could not read this backup")

// Publish a fully synced file by creating a hard link. Never replace the
// destination. A verified retry also syncs the containing directory.
func receive(dir string, ack acknowledgement, data []byte) error {
	if !privateHome(dir) || !identityPattern.MatchString(ack.Lineage) || fingerprint(data) != ack.Digest {
		return errPeer
	}
	rev, err := strconv.ParseUint(ack.Revision, 10, 64)
	if err != nil || rev == 0 || decimal(rev) != ack.Revision {
		return errPeer
	}
	dest := filepath.Join(dir, ack.Lineage+"-"+ack.Revision+".json")
	tmp, err := os.CreateTemp(dir, ".upload-")
	if err != nil {
		return errPeer
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return errPeer
	}
	if err = os.Link(tmp.Name(), dest); err != nil && !os.IsExist(err) {
		return errPeer
	}
	saved, err := readTransfer(dest)
	if err != nil {
		return errPeer
	}
	if !bytes.Equal(saved, data) {
		return errDifferent
	}
	d, err := os.Open(dir)
	if err != nil {
		return errPeer
	}
	return errors.Join(syncFolder(d), d.Close())
}

func (s *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || !s.peer.usable() || r.Host != macName || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
		w.WriteHeader(403)
		return
	}
	if r.Method == "GET" && r.ContentLength == 0 {
		switch r.URL.Path {
		case "/v2/clock":
			now := time.Now()
			_, offset := now.Zone()
			reply := map[string]any{"epoch": now.Unix(), "offset": offset}
			if r.Header.Get("X-Desk-Sharing") == "1" {
				reply["sharing"] = sharingOptions{Backups: s.backups != "", Calendar: s.busy && s.feed != nil, Timer: s.timer && s.feed != nil}
			}
			json.NewEncoder(w).Encode(reply)
			return
		case "/v2/timer", "/v2/busy":
			if !feedAllowed(r.URL.Path) || s.feed == nil || (r.URL.Path == "/v2/timer" && !s.timer) || (r.URL.Path == "/v2/busy" && !s.busy) {
				w.WriteHeader(403)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			defer cancel()
			raw, err := s.feed(ctx, r.URL.Path)
			if err != nil || !validFeed(r.URL.Path, raw, time.Now().Unix()) || !s.peer.active() {
				w.WriteHeader(503)
				return
			}
			// Earlier clients accept until only on saved snapshots.
			if r.URL.Path == "/v2/busy" && r.Header.Get("X-Desk-Coverage") != "1" {
				var m fields
				if deskDecode(raw, &m) && deskEnum(m["status"], "ok") {
					delete(m, "until")
					raw = encoded(m)
				}
			}
			w.Write(raw)
			return
		}
	}
	parts := backupPath.FindStringSubmatch(r.URL.Path)
	if r.Method != "PUT" || parts == nil {
		w.WriteHeader(404)
		return
	}
	if s.backups == "" {
		w.WriteHeader(403)
		return
	}
	if r.Header.Get("Content-Type") != "application/json" || r.ContentLength <= 0 || r.ContentLength > 8<<20 {
		w.WriteHeader(422)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	p, _, err := inspectBytes(data)
	if err != nil || p.Legacy || !s.peer.active() {
		w.WriteHeader(422)
		return
	}
	ack := acknowledgement{parts[1], parts[2], fingerprint(data)}
	if err = receive(s.backups, ack, data); err != nil {
		if errors.Is(err, errDifferent) {
			w.WriteHeader(409)
		} else {
			w.WriteHeader(503)
		}
		return
	}
	json.NewEncoder(w).Encode(ack)
}

func (s *receiver) server() *http.Server {
	return &http.Server{Handler: s, TLSConfig: s.peer.config.Clone(), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 25 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 8192,
		ErrorLog: log.New(io.Discard, "", 0)}
}

func localEndpoint(address string) bool {
	ep, err := netip.ParseAddrPort(address)
	return err == nil && ep.Port() != 0 && ep.Addr().Is4() && (ep.Addr().IsPrivate() || ep.Addr().IsLoopback())
}

var dialReceiver = (&net.Dialer{}).DialContext

func (p *peer) request(ctx context.Context, address, path string, body []byte) ([]byte, error) {
	if !p.usable() || !feedAllowed(path) || !localEndpoint(address) {
		return nil, errPeer
	}
	method := "GET"
	timeout := 5 * time.Second
	if body != nil {
		if !backupPath.MatchString(path) {
			return nil, errPeer
		}
		method = "PUT"
		timeout = 30 * time.Second
	} else if path != "/v2/clock" && path != "/v2/busy" && path != "/v2/timer" {
		return nil, errPeer
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+macName+path, bytes.NewReader(body))
	if err != nil {
		return nil, errPeer
	}
	if path == "/v2/clock" {
		req.Header.Set("X-Desk-Sharing", "1")
	}
	if path == "/v2/busy" {
		req.Header.Set("X-Desk-Coverage", "1")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	t := &http.Transport{TLSClientConfig: p.config.Clone(), DisableCompression: true, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, ignored string) (net.Conn, error) {
			return dialReceiver(ctx, "tcp4", address)
		}}
	client := http.Client{Transport: t, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		var certError *tls.CertificateVerificationError
		if errors.As(err, &certError) {
			return nil, errUntrusted
		}
		return nil, errPeer
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && (path == "/v2/busy" || path == "/v2/timer") {
		return nil, errFeedDenied
	}
	if resp.StatusCode == 409 {
		return nil, errDifferent
	}
	// An earlier version cannot read a look or a field that is newer than it.
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return nil, errUnread
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		return nil, errPeer
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil || len(raw) > 256<<10 || !p.active() {
		return nil, errPeer
	}
	return raw, nil
}

func (p *peer) upload(ctx context.Context, address string, r record) (acknowledgement, error) {
	if !identityPattern.MatchString(r.LineageID) || r.CapturedMs <= 0 || r.Revision == 0 || !validDesk(r.State) {
		return acknowledgement{}, errPeer
	}
	data, err := portableBytes(r.State, time.UnixMilli(r.CapturedMs))
	if err != nil {
		return acknowledgement{}, errPeer
	}
	expected := acknowledgement{r.LineageID, decimal(r.Revision), fingerprint(data)}
	raw, err := p.request(ctx, address, "/v2/backups/"+expected.Lineage+"/"+expected.Revision, data)
	if err != nil {
		return acknowledgement{}, err
	}
	canonical, _ := json.Marshal(expected)
	if !bytes.Equal(append(canonical, '\n'), raw) {
		return acknowledgement{}, errPeer
	}
	return expected, nil
}
