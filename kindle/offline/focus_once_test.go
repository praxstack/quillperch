package main

import (
	"fmt"
	"testing"
	"time"
)

// One device stops the block early. The other never heard and lets it run
// out. The person did not finish the block, so no minutes are earned for it.
func TestAStoppedBlockIsNotEarnedByTheOtherDevice(t *testing.T) {
	for _, stop := range []string{"Pause", "Reset"} {
		for _, macStops := range []bool{true, false} {
			for _, lost := range []bool{false, true} {
				t.Run(fmt.Sprint(stop, " mac=", macStops, " lost=", lost), func(t *testing.T) {
					now := time.Now().UTC()
					end := now.Add(time.Minute).UnixMilli()
					day := time.UnixMilli(end).UTC().Format(time.DateOnly)
					p := newSyncPair(t, newDesk(now), newDesk(now))
					p.meet()
					// Ten minutes were earned earlier. They stay.
					p.put(p.mac, timerOp("Reset", 0, 600, 10, true, ""), timerOp("Start", end-1, 600, 10, true, ""))
					p.put(p.mac, tickAt(end-1), timerOp("Finish", 0, 0, 10, false, day))
					p.put(p.mac, timerOp("Reset", 0, 1500, 25, true, ""), timerOp("Start", end, 1500, 25, true, ""))
					p.meet()
					stopper, sleeper := p.mac, p.reader
					if !macStops {
						stopper, sleeper = p.reader, p.mac
					}
					left := 600
					if stop == "Reset" {
						left = 1500
					}
					p.put(stopper, timerOp(stop, 0, left, 25, true, ""))
					p.put(sleeper, tickAt(end), timerOp("Finish", 0, 0, 25, false, day))
					if lost {
						p.lose()
					}
					want := map[string]string{"history": `{"` + day + `":10}`, "left": fmt.Sprint(left), "end": "0"}
					expect(t, p.meet().State, want)
					// It stays gone after more syncs.
					p.put(p.mac, set("theme", "press"))
					p.meet()
					expect(t, p.desk(p.reader).State, want)
					expect(t, p.desk(p.mac).State, want)
					if stop == "Pause" {
						later := end + 600000
						p.put(stopper, timerOp("Start", later, 600, 25, true, ""))
						p.meet()
						p.put(stopper, tickAt(later), timerOp("Finish", 0, 0, 25, false, day))
						expect(t, p.meet().State, map[string]string{"history": `{"` + day + `":35}`})
					}
				})
			}
		}
	}
}

// The block was paused, resumed and finished on one device while the other
// one, out of touch, let the first deadline pass. It is still one block.
func TestAPausedBlockFinishedWhileApartCountsOnce(t *testing.T) {
	now := time.Now().UTC()
	end := now.Add(time.Minute).UnixMilli()
	day := time.UnixMilli(end).UTC().Format(time.DateOnly)
	p := newSyncPair(t, newDesk(now), newDesk(now))
	p.meet()
	p.put(p.mac, timerOp("Start", end, 1500, 25, true, ""))
	p.meet()
	p.put(p.reader, timerOp("Pause", 0, 600, 25, true, ""))
	p.put(p.reader, timerOp("Start", end+600000, 600, 25, true, ""))
	p.put(p.reader, tickAt(end+600000), timerOp("Finish", 0, 0, 25, false, day))
	p.put(p.mac, tickAt(end), timerOp("Finish", 0, 0, 25, false, day))
	expect(t, p.meet().State, map[string]string{"history": `{"` + day + `":25}`, "count": "1"})
	expect(t, p.desk(p.reader).State, map[string]string{"history": `{"` + day + `":25}`, "count": "1"})
}

// A block both let run out, and one cleared only after it was over, are kept.
func TestAFinishedBlockIsKept(t *testing.T) {
	now := time.Now().UTC()
	past := now.Add(-time.Second).UnixMilli()
	day := time.UnixMilli(past).UTC().Format(time.DateOnly)
	p := newSyncPair(t, newDesk(now), newDesk(now))
	p.meet()
	p.put(p.mac, timerOp("Start", past, 1500, 25, true, ""))
	p.meet()
	p.put(p.reader, timerOp("Reset", 0, 1500, 25, true, "")) // after the end
	p.put(p.mac, tickAt(past), timerOp("Finish", 0, 0, 25, false, day))
	expect(t, p.meet().State, map[string]string{"history": `{"` + day + `":25}`})
	expect(t, p.desk(p.reader).State, map[string]string{"history": `{"` + day + `":25}`})
}
