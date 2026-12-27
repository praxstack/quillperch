package main

// A small X server that answers only what the follower asks. Each letter in an
// order is the first letter of a window class, from the bottom window up.

import (
	"encoding/binary"
	"fmt"
	"github.com/jezek/xgb"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

var le = binary.LittleEndian

type win struct {
	id          uint32
	name, class string
	y           int16
	h           uint16
}
type srv struct {
	sync.Mutex
	conn     net.Conn
	wins     []*win
	seq      uint16
	restacks int
	fight    bool
}

func (s *srv) order() (o string) {
	for _, w := range s.wins {
		o += w.class[:1]
	}
	return
}
func (s *srv) idx(id uint32) int {
	for i, w := range s.wins {
		if w.id == id {
			return i
		}
	}
	return -1
}
func (s *srv) event() { e := make([]byte, 32); e[0] = 22; le.PutUint16(e[2:], s.seq); s.conn.Write(e) }
func (s *srv) move(id, sib uint32, above bool) {
	i := s.idx(id)
	w := s.wins[i]
	s.wins = append(s.wins[:i:i], s.wins[i+1:]...)
	j := len(s.wins)
	if sib != 0 {
		j = s.idx(sib)
		if above {
			j++
		}
	}
	n := append([]*win{}, s.wins[:j]...)
	n = append(n, w)
	s.wins = append(n, s.wins[j:]...)
}
func (s *srv) reply(b []byte, extra []byte) {
	for len(extra)%4 != 0 {
		extra = append(extra, 0)
	}
	for len(b) < 32 {
		b = append(b, 0)
	}
	b[0] = 1
	le.PutUint16(b[2:], s.seq)
	le.PutUint32(b[4:], uint32(len(extra)/4))
	s.conn.Write(append(b, extra...))
}
func (s *srv) run() {
	h := make([]byte, 12)
	io.ReadFull(s.conn, h)
	n := (int(le.Uint16(h[6:]))+3)&^3 + (int(le.Uint16(h[8:]))+3)&^3
	io.ReadFull(s.conn, make([]byte, n))
	b := make([]byte, 40+40)
	b[0] = 1
	le.PutUint16(b[2:], 11)
	le.PutUint16(b[6:], uint16((len(b)-8)/4))
	le.PutUint32(b[12:], 0x400000)
	le.PutUint32(b[16:], 0x1fffff)
	le.PutUint16(b[26:], 65535)
	b[28] = 1
	r := b[40:]
	le.PutUint32(r, 1)
	le.PutUint16(r[20:], 600)
	le.PutUint16(r[22:], 800)
	s.conn.Write(b)
	for {
		q := make([]byte, 4)
		if _, e := io.ReadFull(s.conn, q); e != nil {
			return
		}
		d := make([]byte, int(le.Uint16(q[2:]))*4-4)
		io.ReadFull(s.conn, d)
		s.Lock()
		s.seq++
		switch q[0] {
		case 43:
			s.reply(make([]byte, 32), nil) // GetInputFocus sync
		case 15:
			x := []byte{}
			for _, w := range s.wins {
				x = le.AppendUint32(x, w.id)
			}
			p := make([]byte, 32)
			le.PutUint16(p[16:], uint16(len(s.wins)))
			s.reply(p, x)
		case 20:
			w := s.wins[s.idx(le.Uint32(d))]
			v := w.name
			if le.Uint32(d[4:]) == 67 {
				v = w.class
			}
			p := make([]byte, 32)
			p[1] = 8
			le.PutUint32(p[8:], 31)
			le.PutUint32(p[16:], uint32(len(v)))
			s.reply(p, []byte(v))
		case 14:
			w := s.wins[s.idx(le.Uint32(d))]
			p := make([]byte, 32)
			le.PutUint16(p[14:], uint16(w.y))
			le.PutUint16(p[16:], 600)
			le.PutUint16(p[18:], w.h)
			s.reply(p, nil)
		case 3:
			p := make([]byte, 44)
			p[26] = 2
			s.reply(p[:32], p[32:])
		case 2:
		case 12:
			id := le.Uint32(d)
			m := le.Uint16(d[4:])
			v := d[8:]
			var sib, mode uint32
			w := s.wins[s.idx(id)]
			for bit := uint16(1); bit <= 64; bit <<= 1 {
				if m&bit != 0 {
					x := le.Uint32(v)
					v = v[4:]
					switch bit {
					case 2:
						w.y = int16(x)
					case 8:
						w.h = uint16(x)
					case 32:
						sib = x
					case 64:
						mode = x
					}
				}
			}
			if m&64 != 0 {
				s.move(id, sib, mode == 0)
				s.restacks++
			}
			s.event()
			if s.fight {
				s.move(3, 0, true)
				s.event()
			}
		default:
			panic(fmt.Sprint("op ", q[0]))
		}
		s.Unlock()
	}
}
func start(t *testing.T, wins ...*win) *srv {
	a, b := net.Pipe()
	s := &srv{conn: &buf{Conn: b, ch: make(chan []byte, 100000)}, wins: wins}
	go s.conn.(*buf).pump()
	go s.run()
	c, err := xgb.NewConnNet(a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	go follow(c)
	return s
}

type buf struct {
	net.Conn
	ch chan []byte
}

func (b *buf) Write(p []byte) (int, error) { b.ch <- append([]byte{}, p...); return len(p), nil }
func (b *buf) pump() {
	for p := range b.ch {
		if _, e := b.Conn.Write(p); e != nil {
			return
		}
	}
}
func desk() *win {
	return &win{2, "L:A_N:application_PC:TS_ID:org.pixelcompanion.desk", "mesquite\x00M\x00", 0, 800}
}
func bar() *win                   { return &win{3, "L:C_N:titleBar_searchBar_A:kppTopChrome", "bar\x00", 0, 120} }
func home() *win                  { return &win{4, "L:A_N:application_ID:KPPMainApp", "home\x00", 0, 800} }
func other() *win                 { return &win{5, "L:A_N:application_ID:com.lab126.settings", "settings\x00", 0, 800} }
func (s *srv) see() (string, int) { s.Lock(); defer s.Unlock(); return s.order(), s.restacks }
func TestFollowWake(t *testing.T) {
	s := start(t, home(), bar(), desk())
	time.Sleep(200 * time.Millisecond)
	if o, n := s.see(); o != "hbm" || n != 0 {
		t.Fatal(o, n)
	}
	s.Lock()
	s.move(3, 0, true)
	s.event()
	s.Unlock()
	time.Sleep(300 * time.Millisecond)
	if o, n := s.see(); o != "hbm" || n != 1 {
		t.Fatal(o, n)
	}
}
func TestFollowOtherApp(t *testing.T) {
	s := start(t, home(), bar(), desk())
	time.Sleep(200 * time.Millisecond)
	s.Lock()
	s.wins = []*win{s.wins[0], s.wins[2], other(), s.wins[1]}
	s.event()
	s.Unlock()
	time.Sleep(300 * time.Millisecond)
	o, _ := s.see()
	if o != "hmsb" {
		t.Error("desk raised over the other app")
	}
}
func TestFollowFight(t *testing.T) {
	s := start(t, home(), bar(), desk())
	time.Sleep(200 * time.Millisecond)
	s.Lock()
	s.fight = true
	s.move(3, 0, true)
	s.event()
	s.Unlock()
	time.Sleep(time.Second)
	o, n := s.see()
	_ = o
	if n != 3 {
		t.Error("unbounded")
	}
}
func TestFollowLeave(t *testing.T) {
	s := start(t, home(), bar(), desk())
	time.Sleep(200 * time.Millisecond)
	s.Lock()
	s.wins[2].y = 120
	s.wins[2].h = 680
	s.move(2, 3, false)
	s.event()
	s.Unlock()
	time.Sleep(300 * time.Millisecond)
	if o, n := s.see(); o != "hmb" || n != 0 {
		t.Fatal(o, n)
	}
}
