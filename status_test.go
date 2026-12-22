package l1nk_test

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"math"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/link/" + name + ".hex")
	if err != nil {
		t.Fatal(err)
	}
	p, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func cdj3000Status(player, source, slot byte, track uint32, bpm uint16, pitch uint32, flags byte, beat uint32) []byte {
	b := query(0x0a, 0x200)
	b = append(b, make([]byte, 0x200-len(b))...)
	copy(b[0x0b:], "CDJ-3000")
	b[0x21], b[0x24], b[0x28], b[0x29], b[0x2a], b[0x7b], b[0x89] = player, player, source, slot, 1, 3, 0x80|flags
	binary.BigEndian.PutUint32(b[0x2c:], track)
	binary.BigEndian.PutUint32(b[0x8c:], pitch)
	binary.BigEndian.PutUint16(b[0x90:], 0x8000)
	binary.BigEndian.PutUint16(b[0x92:], bpm)
	binary.BigEndian.PutUint32(b[0xa0:], beat)
	if beat != 0xffffffff {
		b[0xa6] = byte((beat-1)%4 + 1)
	}
	return b
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestStatus(t *testing.T) {
	t.Run("Parse", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			packet func(t *testing.T) []byte
			tempo  float64
			want   l1nk.PlayerStatus
		}{
			{name: "nxs2-playing-master", packet: func(t *testing.T) []byte { return fixture(t, "nxs2-status-playing-master") }, tempo: 130.56,
				want: l1nk.PlayerStatus{BPM: 128, Beat: 17, BeatInBar: 1, Extended: true, Master: true, Model: "CDJ-2000NXS2", OnAir: true, Pitch: 2, Play: 3, Player: 2, Playing: true}},
			{name: "nxs2-paused", packet: func(t *testing.T) []byte { return fixture(t, "nxs2-status-paused") }, tempo: 122.6325,
				want: l1nk.PlayerStatus{BPM: 124.5, Extended: true, Model: "CDJ-2000NXS2", OnAir: true, Pitch: -1.5, Play: 5, Player: 3}},
			{name: "duo-empty", packet: func(t *testing.T) []byte { return fixture(t, "duo-status-empty") },
				want: l1nk.PlayerStatus{Extended: true, Model: "OMNIS-DUO", OnAir: true, Player: 11}},
			{name: "duo-cued", packet: func(t *testing.T) []byte { return fixture(t, "duo-status-cued") }, tempo: 110.97,
				want: l1nk.PlayerStatus{BPM: 110.97, Extended: true, Model: "OMNIS-DUO", OnAir: true, Play: 6, Player: 11, Slot: 4, Source: 0x29, Track: 21414396, TrackType: 1}},
			{name: "cdj3000-ended", packet: func(t *testing.T) []byte { return fixture(t, "cdj3000-status-ended") }, tempo: 132.37,
				want: l1nk.PlayerStatus{BPM: 132.37, Beat: 44, BeatInBar: 1, Extended: true, Model: "CDJ-3000", Play: 0x11, Player: 1, Slot: 3, Source: 1, Track: 3, TrackType: 2}},
			{name: "omnisduo-emulated-empty", packet: func(t *testing.T) []byte { return fixture(t, "omnisduo-emulated-status-empty") },
				want: l1nk.PlayerStatus{Extended: true, Model: "OMNIS-DUO", OnAir: true, Player: 11}},
			{name: "cdj3000-sync-off-air", packet: func(*testing.T) []byte {
				return cdj3000Status(1, 2, 3, 0xec700d, 12000, 0x100000, 0x40|0x10, 33)
			}, tempo: 120, want: l1nk.PlayerStatus{BPM: 120, Beat: 33, BeatInBar: 1, Extended: true, Model: "CDJ-3000", Play: 3, Player: 1, Playing: true, Slot: 3, Source: 2, Sync: true, Track: 0xec700d, TrackType: 1}},
			{name: "cdj3000-no-track", packet: func(*testing.T) []byte {
				return cdj3000Status(4, 0, 0, 0, 0xffff, 0x100000, 0, 0xffffffff)
			}, want: l1nk.PlayerStatus{Extended: true, Model: "CDJ-3000", Play: 3, Player: 4, TrackType: 1}},
			{name: "short", packet: func(*testing.T) []byte {
				b := query(0x0a, 0x80)
				b = append(b, make([]byte, 0x80-len(b))...)
				b[0x21], b[0x28], b[0x29], b[0x7b] = 2, 2, 2, 3
				binary.BigEndian.PutUint32(b[0x2c:], 9)
				return b
			}, want: l1nk.PlayerStatus{Play: 3, Player: 2, Slot: 2, Source: 2, Track: 9}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := l1nk.ParseStatus(tc.packet(t))
				if !ok {
					t.Fatal("not a status")
				}
				if !near(got.Pitch, tc.want.Pitch) || !near(got.Tempo(), tc.tempo) {
					t.Fatalf("pitch %v tempo %v, want %v %v", got.Pitch, got.Tempo(), tc.want.Pitch, tc.tempo)
				}
				got.Pitch = tc.want.Pitch
				if got != tc.want {
					t.Fatalf("status\n %#v\nwant\n %#v", got, tc.want)
				}
			})
		}
	})
	t.Run("Beat", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			packet func(t *testing.T) []byte
			want   l1nk.Beat
			wantOK bool
		}{
			{name: "nxs2", packet: func(t *testing.T) []byte { return fixture(t, "nxs2-beat") }, want: l1nk.Beat{BPM: 128, BeatInBar: 3, Model: "CDJ-2000NXS2", Next: 469 * time.Millisecond, Pitch: 2, Player: 2},
				wantOK: true},
			{name: "status", packet: func(t *testing.T) []byte { return fixture(t, "nxs2-status-paused") }},
			{name: "short", packet: func(t *testing.T) []byte { return fixture(t, "nxs2-beat")[:0x50] }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := l1nk.ParseBeat(tc.packet(t))
				if ok && near(got.Pitch, tc.want.Pitch) {
					got.Pitch = tc.want.Pitch
				}
				if ok != tc.wantOK || got != tc.want {
					t.Fatalf("beat %+v %v, want %+v %v", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})
}

type recorder struct {
	beats    []l1nk.Beat
	devices  []l1nk.Device
	mu       sync.Mutex
	seen     chan struct{}
	statuses []l1nk.PlayerStatus
}

func (r *recorder) note() {
	select {
	case r.seen <- struct{}{}:
	default:
	}
}

func (r *recorder) Beat(b l1nk.Beat) {
	r.mu.Lock()
	r.beats = append(r.beats, b)
	r.mu.Unlock()
	r.note()
}

func (r *recorder) Device(d l1nk.Device) {
	r.mu.Lock()
	r.devices = append(r.devices, d)
	r.mu.Unlock()
	r.note()
}

func (r *recorder) Status(s l1nk.PlayerStatus) {
	r.mu.Lock()
	r.statuses = append(r.statuses, s)
	r.mu.Unlock()
	r.note()
}

func TestMonitor(t *testing.T) {
	t.Run("Observe", func(t *testing.T) {
		r := &recorder{seen: make(chan struct{}, 1)}
		m := &l1nk.Monitor{Observer: r}
		from := netip.MustParseAddr("192.0.2.2")
		m.Observe(keepAlive("CDJ-2000NXS2", 2, 1, [6]byte{2, 0, 0, 0, 0, 2}), from)
		m.Observe(fixture(t, "nxs2-beat"), from)
		m.Observe(fixture(t, "nxs2-status-playing-master"), from)
		m.Observe([]byte("noise"), from)
		if len(r.devices) != 1 || r.devices[0].Address != from || len(r.beats) != 1 || len(r.statuses) != 1 {
			t.Fatalf("devices %+v beats %+v statuses %+v", r.devices, r.beats, r.statuses)
		}
		if players := m.Discovery.Players(); len(players) != 1 || players[0].Model != "CDJ-2000NXS2" {
			t.Fatalf("players %+v", players)
		}
	})
	t.Run("Serve", func(t *testing.T) {
		r := &recorder{seen: make(chan struct{}, 3)}
		m := &l1nk.Monitor{Observer: r}
		var conns []*net.UDPConn
		for range 3 {
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, c)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- m.Serve(ctx, conns...) }()
		for i, p := range [][]byte{keepAlive("CDJ-3000", 1, 1, [6]byte{2, 1}), fixture(t, "nxs2-beat"), fixture(t, "nxs2-status-paused")} {
			if _, err := conns[i].WriteToUDP(p, conns[i].LocalAddr().(*net.UDPAddr)); err != nil {
				t.Fatal(err)
			}
		}
		for range 3 {
			select {
			case <-r.seen:
			case <-time.After(time.Second):
				t.Fatal("no packet observed")
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.devices) != 1 || len(r.beats) != 1 || len(r.statuses) != 1 {
			t.Fatalf("devices %d beats %d statuses %d", len(r.devices), len(r.beats), len(r.statuses))
		}
	})
}
