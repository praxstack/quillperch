package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (p *syncPair) running(t *testing.T) func() {
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.twin.run(ctx); close(done) }()
	return func() { stop(); <-done }
}

func says(status *syncStatus, want string) func() bool {
	return func() bool { state, _ := status.get(); return state == want }
}

// A device with no room left used to be shown as an absent Mac.
func TestAFailedSaveIsNotAnAbsentMac(t *testing.T) {
	for _, side := range []string{"Kindle", "Mac"} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		p.meet()
		full, other := p.rDir, p.mac
		if side == "Mac" {
			full, other = p.macDir, p.reader
		}
		edit(t, other, set("pet", "owl"))
		if err := os.Chmod(full, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(full, 0700) })
		stop := p.running(t)
		eventually(t, 5*time.Second, side+" is full, on the Kindle", says(p.twin.status, "copy"))
		// The Mac answers a Kindle that cannot save. It must not say all is well.
		p.twin.sync.a.announce()
		eventually(t, 20*time.Second, side+" is full, on the Mac", says(p.hub.status, "copy"))
		os.Chmod(full, 0700)
		eventually(t, 20*time.Second, "sharing again", says(p.twin.status, "connected"))
		eventually(t, 5*time.Second, "sharing again on the Mac", says(p.hub.status, "connected"))
		eventually(t, 5*time.Second, "the edit", func() bool { return p.desk(p.mac).ID == p.desk(p.reader).ID })
		stop()
	}
}

type refusing struct {
	http.RoundTripper
	code int
	body string
}

func (r refusing) RoundTrip(q *http.Request) (*http.Response, error) {
	resp, err := r.RoundTripper.RoundTrip(q)
	if err == nil && q.URL.Path == "/v2/sync" {
		resp.Body.Close()
		resp.StatusCode, resp.Body = r.code, io.NopCloser(bytes.NewReader([]byte(r.body)))
	}
	return resp, err
}

// A desk that one side cannot read is not an absent Mac either.
func TestADeskTheOtherCannotReadSaysUpdate(t *testing.T) {
	for _, c := range []refusing{{code: 422}, {code: 200, body: `{"id":"x","state":{"pet":"dragon"}}`}, {code: 200, body: "<html>"}} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		p.meet()
		c.RoundTripper = p.twin.client.Transport
		p.twin.client.Transport = c
		stop := p.running(t)
		eventually(t, 5*time.Second, "a refused desk", says(p.twin.status, "update"))
		p.twin.sync.a.announce()
		stop()
	}
	// The Mac refuses the Kindle's desk and says so too.
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	odd := syncRequest{Session: p.twin.session, Began: p.twin.began, Turn: 1000, Now: time.Now().UnixMilli(), State: []byte(`{"pet":"dog"}`), ID: "x"}
	if _, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(odd), syncBody); err != nil || code != 422 {
		t.Fatal(code, err)
	}
	if !says(p.hub.status, "update")() {
		t.Fatal(p.hub.status.get())
	}
	// Only those two words are taken from the Kindle.
	p.twin.turn = 1000
	odd = syncRequest{Session: p.twin.session, Began: p.twin.began, Turn: 2000, Now: time.Now().UnixMilli(), Trouble: "pair"}
	p.meet()
	odd.ID, odd.N, odd.Base = p.twin.s.file.Link.Base, p.twin.s.file.Link.N, p.twin.s.file.Link.Base
	if _, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(odd), syncBody); err != nil || code != 200 {
		t.Fatal(code, err)
	}
	if !says(p.hub.status, "connected")() {
		t.Fatal(p.hub.status.get())
	}
}

// datedPair is a pairing whose certificates cover only the given time.
func datedPair(t *testing.T, from, to time.Time) (string, string) {
	t.Helper()
	root := privateRoot(t)
	homes, cards := map[string]string{}, map[string][]byte{}
	for i, role := range []string{macName, readerName} {
		pub, key, _ := ed25519.GenerateKey(rand.Reader)
		usage := x509.ExtKeyUsageClientAuth
		if role == macName {
			usage = x509.ExtKeyUsageServerAuth
		}
		c := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: role}, DNSNames: []string{role},
			NotBefore: from, NotAfter: to, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, BasicConstraintsValid: true}
		der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		secret, _ := x509.MarshalPKCS8PrivateKey(key)
		homes[role] = filepath.Join(root, role)
		cards[role] = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		os.Mkdir(homes[role], 0700)
		os.WriteFile(filepath.Join(homes[role], "identity.key"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret}), 0600)
		os.WriteFile(filepath.Join(homes[role], "public.pem"), cards[role], 0600)
	}
	os.WriteFile(filepath.Join(homes[macName], "peer.pem"), cards[readerName], 0600)
	os.WriteFile(filepath.Join(homes[readerName], "peer.pem"), cards[macName], 0600)
	return homes[macName], homes[readerName]
}

// A Kindle that lost its time after a restart can believe it is earlier than
// the day it was paired. It said "Mac away", or told the owner to pair again.
func TestAClockFromBeforeThePairingStillReachesTheMac(t *testing.T) {
	now, day := time.Now(), 24*time.Hour
	macHome, readerHome := datedPair(t, now.Add(2*day), now.Add(300*day))
	p := &syncPair{t: t, macDir: filepath.Join(privateRoot(t), "mac"), rDir: filepath.Join(privateRoot(t), "reader")}
	var err error
	if p.macPeer, err = loadPeer(macHome, macName); err != nil {
		t.Fatal("the pairing did not load", err)
	}
	if p.readerPeer, err = loadPeer(readerHome, readerName); err != nil {
		t.Fatal("the pairing did not load", err)
	}
	p.mac, p.reader = openDesk(t, p.macDir, newDesk(now)), openDesk(t, p.rDir, newDesk(now))
	p.startHub()
	p.startTwin()
	p.meet()
	p.twin.now = func() int64 { return time.Now().Add(-2 * day).UnixMilli() }
	if err := p.twin.round(context.Background()); err != errClock {
		t.Fatal("not told about the clock:", err)
	}
	// Its end still counts, on a new connection and on an open one.
	macHome, readerHome = datedPair(t, now.Add(-2*day), now.Add(-day))
	if reader, err := loadPeer(readerHome, readerName); err != nil || reader.usable() {
		t.Fatal("an ended pairing must load as ended", err)
	}
	mac, err := loadPeer(macHome, macName)
	if err != nil || mac.usable() {
		t.Fatal("an ended pairing must load as ended", err)
	}
	address, stop := serveFixture(t, newHub(p.mac, mac, &syncStatus{a: p.mac}).server(), "127.0.0.1:0")
	defer stop()
	reader, _ := loadPeer(readerHome, readerName)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: reader.config}, Timeout: 5 * time.Second}
	if resp, err := client.Get("https://" + address + "/v2/sync/agenda"); err == nil {
		resp.Body.Close()
		t.Fatal("an ended pairing connected")
	}
	// Pairing itself still refuses a card from another time.
	card, _ := os.ReadFile(filepath.Join(readerHome, "public.pem"))
	if _, problem := readCard(string(card), readerName); problem != "clock" {
		t.Fatal("paired with", problem)
	}
}

// With the desk on the screen all night and the Mac asleep, every attempt went
// to every address and the whole network was asked every two minutes.
func TestADeskLeftOnTheScreenAsksLess(t *testing.T) {
	per := func(from, to time.Duration) (tries, whole int) {
		var clock time.Duration
		for misses := 0; clock < to; misses++ {
			wait, all := retryPlan(misses, true)
			if clock >= from {
				tries++
				if all {
					whole++
				}
			}
			clock += wait
		}
		return
	}
	if tries, whole := per(0, 5*time.Minute); whole != tries {
		t.Error("the first five minutes must try everywhere:", tries, whole)
	}
	if _, whole := per(10*time.Minute, time.Hour); whole > 55 {
		t.Error("whole attempts in the first hour:", whole)
	}
	if tries, whole := per(8*time.Hour, 9*time.Hour); whole > 7 || whole < 5 || tries > 361 {
		t.Error("an hour in the night:", tries, whole)
	}
}

// A word inside another one is a word of its own.
func TestAWordInsideAnotherIsKept(t *testing.T) {
	for _, words := range [][2]string{{"paid", "unpaid"}, {"unpaid", "paid"}, {"Room 1", "Room 12"}} {
		p := newSyncPair(t, newDesk(deskNow()), newDesk(deskNow()))
		p.linked()
		edit(t, p.mac, noteOp(oldDay, words[0]))
		edit(t, p.reader, noteOp(oldDay, words[1]))
		p.meet()
		p.meet()
		for _, a := range []*app{p.mac, p.reader} {
			got := strings.Split(everything(t, a)["2019"].Journal[oldDay], "\n\n")
			slices.Sort(got)
			if want := slices.Sorted(slices.Values(words[:])); !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		}
		p.stopHub()
	}
}
