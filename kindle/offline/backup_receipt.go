package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// A receipt records a past confirmation, never permission to contact a Mac.
// Keep one per enrolled Mac and desk lineage outside the exportable store.
func (p *peer) receiptPath(lineage string) string {
	return filepath.Join(p.home, "confirmed-"+fingerprint(p.pinned)+"-"+lineage)
}

func (ack acknowledgement) matches(r record) bool {
	if ack.Lineage != r.LineageID || ack.Revision != decimal(r.Revision) {
		return false
	}
	data, err := portableBytes(r.State, time.UnixMilli(r.CapturedMs))
	return err == nil && ack.Digest == fingerprint(data)
}

func (p *peer) loadConfirmation(r record) acknowledgement {
	if !identityPattern.MatchString(r.LineageID) || r.CapturedMs <= 0 {
		return acknowledgement{}
	}
	saved, err := smallFile(p.receiptPath(r.LineageID), true)
	var ack acknowledgement
	if err != nil || json.Unmarshal(saved, &ack) != nil || !ack.matches(r) {
		return acknowledgement{}
	}
	canonical, _ := json.Marshal(ack)
	if !bytes.Equal(saved, canonical) {
		return acknowledgement{}
	}
	return ack
}

// Stage and sync outside the delivery lock. Only a still-current pass may
// publish the receipt. Losing this cache just triggers an idempotent retry.
func (p *peer) stageReceipt(ack acknowledgement) string {
	if !identityPattern.MatchString(ack.Lineage) || !p.active() {
		return ""
	}
	f, err := os.CreateTemp(p.home, ".confirmation-")
	if err != nil {
		return ""
	}
	data, _ := json.Marshal(ack)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		os.Remove(f.Name())
		return ""
	}
	return f.Name()
}

func (d *delivery) pending(r record) {
	d.state.Pending = decimal(r.Revision)
	d.state.Refused = d.refusedLineage == r.LineageID && d.refusedRevision == r.Revision
}

func (d *delivery) refreshPending(loadReceipt bool) {
	d.state.Pending = ""
	d.state.Refused = false
	if !d.state.Backup {
		d.refusedLineage, d.refusedRevision = "", 0
		d.state.Confirmed = ""
		d.confirmation = acknowledgement{}
		return
	}
	current, ok := readRecord(d.db.View())
	if !ok || current.CapturedMs <= 0 {
		d.state.Confirmed = ""
		d.confirmation = acknowledgement{}
		return
	}
	revision := decimal(current.Revision)
	if loadReceipt {
		d.confirmation = d.client.loadConfirmation(current)
	}
	ack := d.confirmation
	if ack.Lineage != current.LineageID || (ack.Revision == revision && !ack.matches(current)) {
		d.confirmation = acknowledgement{}
	}
	d.state.Confirmed = d.confirmation.Revision
	if revision != d.state.Confirmed {
		d.pending(current)
	} else {
		d.refusedLineage, d.refusedRevision = "", 0
	}
}
