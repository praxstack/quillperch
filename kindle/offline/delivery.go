package main

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"os"
	"sync"
	"time"

	"kindle-desk/panel/internal/store"
)

type linkStatus struct {
	AdapterOffline bool            `json:"adapterOffline,omitempty"`
	Sharing        *sharingOptions `json:"sharing,omitempty"`
	Legacy         bool            `json:"legacy,omitempty"`
	Searching      bool            `json:"searching"`
	Mode           string          `json:"mode"`
	Backup         bool            `json:"backup"`
	Busy           json.RawMessage `json:"busy,omitempty"`
	Timer          json.RawMessage `json:"timer,omitempty"`
	Confirmed      string          `json:"confirmed"`
	Pending        string          `json:"pending"`
	Conflict       bool            `json:"conflict"`
	Refused        bool            `json:"refused,omitempty"`
	Running        bool            `json:"running"`
	Unavailable    bool            `json:"unavailable"`
}
type retryDelay struct {
	attempts int
	after    time.Time
}

func (r *retryDelay) fail() {
	steps := []int{5, 15, 30, 60}
	r.after = time.Now().Add(time.Duration(steps[min(r.attempts, 3)]+rand.IntN(6)) * time.Second)
	if r.attempts < 3 {
		r.attempts++
	}
}

type delivery struct {
	confirmation                acknowledgement
	refusedLineage              string
	refusedRevision             uint64
	browse                      discovery
	blocked                     map[string]bool
	lookup                      func(string) scope
	transportRetry, backupRetry retryDelay
	timerRetry, busyRetry       retryDelay
	mu                          sync.Mutex
	client                      *peer
	endpointFile                string
	network                     *os.File
	db                          *store.Store
	state                       linkStatus
	epoch                       uint64
	cancel                      context.CancelFunc
	nextTimer, nextBusy         time.Time
	lastEndpoint                string
}

func newDelivery(p *peer, file string, db *store.Store) *delivery {
	return &delivery{blocked: map[string]bool{}, lookup: localScope, client: p, endpointFile: file, db: db, state: linkStatus{Mode: "paused"}}
}

func (d *delivery) change() {
	d.clearBrowse()
	d.state.AdapterOffline = false
	d.epoch++
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.state.Sharing, d.state.Legacy = nil, false
	d.state.Running = false
	d.state.Busy = nil
	d.timerRetry, d.busyRetry = retryDelay{}, retryDelay{}
	d.state.Timer = nil
	d.state.Unavailable = false
	d.nextBusy = time.Time{}
	d.nextTimer = time.Time{}
}
func (d *delivery) pause() {
	d.change()
	d.state.Mode = "paused"
	if d.network != nil {
		d.network.Close()
		d.network = nil
	}
}
func (d *delivery) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pause()
}
func (d *delivery) control(w http.ResponseWriter, action string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	loadReceipt := false
	switch action {
	case "manual", "automatic", "paused":
		if action == "paused" {
			d.pause()
		} else if action != d.state.Mode {
			if d.network == nil {
				lease, err := networkLease(d.client.home, false)
				if err != nil {
					w.WriteHeader(409)
					return
				}
				d.network = lease
			}
			d.change()
			d.state.Mode = action
		}
	case "enable-backups", "disable-backups":
		enable := action == "enable-backups"
		if enable != d.state.Backup {
			d.change()
			d.state.Backup = enable
			loadReceipt = enable
			d.state.Pending = ""
		}
	case "sync":
		if d.state.Mode != "manual" || d.state.Running {
			w.WriteHeader(409)
			return
		}
	case "status":
	default:
		w.WriteHeader(422)
		return
	}
	if !d.client.active() {
		d.pause()
		d.state.Backup = false
		d.state.Pending = ""
		d.state.Unavailable = true
	}
	d.refreshPending(loadReceipt)
	if (action == "sync" && d.state.Mode == "manual") || d.state.Mode == "automatic" {
		if !d.state.Running {
			d.start(action == "sync")
		} else if d.browse.expiry != nil && d.state.Mode == "automatic" {
			d.browse.expiry.Reset(13 * time.Second)
		}
	}
	status := d.state
	status.Searching = d.browse.cancel != nil && (d.browse.manual || (status.Unavailable && len(d.browse.candidates) == 0))
	json.NewEncoder(w).Encode(status)
}

// Called only for explicit sync or a visible automatic page. Each pass
// captures consent, endpoint and revision before starting any remote work.
func (d *delivery) start(manual bool) {
	addr := d.candidate(manual)
	if addr == "" {
		d.clearRemote()
		d.lastEndpoint = ""
		if d.browse.manual {
			d.state.Running = true
			d.state.Unavailable = false
			return
		}
		d.state.Unavailable = true
		return
	}
	d.launch(manual, addr)
}
func (d *delivery) clearRemote() {
	d.state.Sharing, d.state.Legacy = nil, false
	d.state.Timer, d.state.Busy = nil, nil
}

func (d *delivery) launch(manual bool, addr string) {
	now := time.Now()
	moved := addr != d.lastEndpoint
	if d.blocked[addr] || len(d.blocked) >= 64 {
		d.clearRemote()
		d.state.Unavailable = true
		return
	}
	if moved {
		d.clearRemote()
		d.timerRetry, d.busyRetry = retryDelay{}, retryDelay{}
		d.transportRetry = retryDelay{}
		d.backupRetry = retryDelay{}
	}
	if !manual && now.Before(d.transportRetry.after) {
		return
	}
	timer := manual || moved || !now.Before(d.nextTimer)
	busy := manual || moved || !now.Before(d.nextBusy)
	var snapshot record
	if d.state.Backup && !d.state.Conflict {
		r, ok := readRecord(d.db.View())
		if ok && r.CapturedMs > 0 && !d.confirmation.matches(r) {
			// Recheck declined backups with the regular clock poll.
			waiting := d.state.Legacy || (d.state.Sharing != nil && !d.state.Sharing.Backups)
			if manual || (!now.Before(d.backupRetry.after) && (!waiting || timer || busy)) {
				snapshot = r
			}
			d.pending(r)
		}
	}
	if !timer && !busy && snapshot.Revision == 0 {
		return
	}
	if d.browse.attempts != nil {
		d.browse.attempts[addr] = now
	}
	d.lastEndpoint = addr
	if timer {
		d.nextTimer = now.Add(15 * time.Second)
	}
	if busy {
		d.nextBusy = now.Add(240 * time.Second)
	}
	d.state.Running = true
	epoch := d.epoch
	ctx, cancel := context.WithTimeout(context.Background(), 36*time.Second)
	d.cancel = cancel
	go func() {
		defer cancel()
		defer func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.epoch == epoch {
				d.state.Running = false
			}
		}()
		opts, err := d.client.sharing(ctx, addr)
		if err != nil {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.epoch == epoch {
				d.clearRemote()
				d.state.Unavailable = true
				d.browse.verified = ""
				if errors.Is(err, errUntrusted) {
					d.blocked[addr] = true
				} else {
					d.transportRetry.fail()
				}
				d.nextBusy = time.Time{}
				d.nextTimer = time.Time{}
			}
			return
		}
		d.mu.Lock()
		if d.epoch != epoch {
			d.mu.Unlock()
			return
		}
		d.state.Unavailable = false
		if opts == nil || !opts.Backups {
			snapshot = record{}
		}
		if opts != nil {
			if !opts.Timer {
				timer = false
				d.state.Timer = nil
			}
			if !opts.Calendar {
				busy = false
				d.state.Busy = nil
			} else if d.state.Sharing != nil && !d.state.Sharing.Calendar {
				busy = true
				d.nextBusy = time.Now().Add(240 * time.Second)
			}
		}
		d.state.Sharing, d.state.Legacy = opts, opts == nil
		if d.browse.cancel != nil {
			d.browse.verified = addr
		}
		d.transportRetry = retryDelay{}
		d.mu.Unlock()
		var jobs sync.WaitGroup
		for path, fetch := range map[string]bool{"/v2/timer": timer, "/v2/busy": busy} {
			if !fetch {
				continue
			}
			jobs.Add(1)
			go func(path string) {
				defer jobs.Done()
				raw, e := d.client.request(ctx, addr, path, nil)
				if e != nil || !validFeed(path, raw, time.Now().Unix()) {
					raw = nil
				}
				d.mu.Lock()
				defer d.mu.Unlock()
				if d.epoch != epoch {
					return
				}
				retry, next, sample := &d.busyRetry, &d.nextBusy, &d.state.Busy
				if path == "/v2/timer" {
					retry, next, sample = &d.timerRetry, &d.nextTimer, &d.state.Timer
				}
				*sample = raw
				var feed fields
				if !manual && !errors.Is(e, errFeedDenied) && (raw == nil || (deskDecode(raw, &feed) && deskEnum(feed["status"], "unavailable"))) {
					retry.fail()
					*next = retry.after
				} else {
					*retry = retryDelay{}
				}
			}(path)
		}
		if snapshot.Revision != 0 {
			ack, e := d.client.upload(ctx, addr, snapshot)
			staged := ""
			if e == nil {
				staged = d.client.stageReceipt(ack)
			}
			published := false
			d.mu.Lock()
			if d.epoch == epoch {
				// A transport failure says nothing about readability.
				if errors.Is(e, errUnread) {
					d.refusedLineage, d.refusedRevision = snapshot.LineageID, snapshot.Revision
				}
				if errors.Is(e, errDifferent) {
					d.state.Conflict = true
				}
				if e != nil {
					d.backupRetry.fail()
				}
				if e == nil {
					d.backupRetry = retryDelay{}
					d.confirmation = ack
					if staged != "" {
						published = store.Rename(staged, d.client.receiptPath(ack.Lineage)) == nil
					}
				}
				d.refreshPending(false)
			}
			d.mu.Unlock()
			if published {
				if dir, err := os.Open(d.client.home); err == nil {
					// A lost directory update leaves an older or missing receipt.
					_ = dir.Sync()
					_ = dir.Close()
				}
			} else if staged != "" {
				_ = os.Remove(staged)
			}
		}
		jobs.Wait()
	}()
}
