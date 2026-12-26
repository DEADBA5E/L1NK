package l1nk

import (
	"context"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cockroachdb/errors"
)

type packet struct {
	data []byte
	from netip.AddrPort
}

type network struct {
	mu    sync.Mutex
	nodes []*node
}

type node struct {
	addr     netip.Addr
	deadline time.Time
	in       chan packet
	mu       sync.Mutex
	net      *network
	wake     chan struct{}
}

func (n *network) join(addr string) *node {
	n.mu.Lock()
	defer n.mu.Unlock()
	d := &node{addr: netip.MustParseAddr(addr), in: make(chan packet, 256), net: n, wake: make(chan struct{})}
	n.nodes = append(n.nodes, d)
	return d
}

func (d *node) broadcast(b []byte) {
	d.net.mu.Lock()
	defer d.net.mu.Unlock()
	for _, other := range d.net.nodes {
		select {
		case other.in <- packet{data: b, from: netip.AddrPortFrom(d.addr, MediaPort)}:
		default:
		}
	}
}

func (d *node) SetReadDeadline(t time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deadline = t
	close(d.wake)
	d.wake = make(chan struct{})
	return nil
}

func (d *node) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		d.mu.Lock()
		deadline, wake := d.deadline, d.wake
		d.mu.Unlock()
		if !time.Now().Before(deadline) {
			return 0, netip.AddrPort{}, &net.OpError{Err: os.ErrDeadlineExceeded, Op: "read"}
		}
		select {
		case p := <-d.in:
			return copy(b, p.data), p.from, nil
		case <-wake:
		case <-time.After(time.Until(deadline)):
		}
	}
}

func (d *node) announcer(number byte) *Announcer {
	return &Announcer{Addr: d.addr, Number: number}
}

func (d *node) keepAlive(ctx context.Context, a *Announcer) {
	for ctx.Err() == nil {
		d.broadcast(a.keepAlivePacket(1))
		select {
		case <-ctx.Done():
		case <-time.After(KeepAlive):
		}
	}
}

func (d *node) pick(ctx context.Context, mode Mode) (byte, error) {
	a := d.announcer(0)
	p := numberPicker{addr: d.addr, conn: d, pool: automaticNumbers(mode, 0), send: func(number, count byte) error {
		a.Number = number
		d.broadcast(a.numberPacket(count))
		return nil
	}, trace: func(string) {}}
	return p.pick(ctx)
}

func (d *node) claimLikeRekordbox(ctx context.Context, number byte) {
	a := d.announcer(number)
	for c := byte(1); c <= 6; c++ {
		for _, n := range rekordboxClaimDevices {
			d.broadcast(a.rbClaim2(n, c))
			time.Sleep(200 * time.Millisecond)
		}
	}
	d.keepAlive(ctx, a)
}

func TestDeviceNumber(t *testing.T) {
	t.Run("Automatic", func(t *testing.T) {
		for _, tc := range []struct {
			mode   Mode
			name   string
			number byte
			want   []byte
		}{
			{mode: ModeCDJ, name: "cdj", want: []byte{0x11, 0x12, 0x29, 0x2a, 0x2b, 0x2c}},
			{mode: ModeCDJ, name: "cdj-chosen", number: 0x29},
			{mode: ModeEncrypted, name: "encrypted", want: []byte{0x29, 0x2a, 0x2b, 0x2c}},
			{mode: ModeRekordbox, name: "rekordbox", want: []byte{0x29, 0x2a, 0x2b, 0x2c}},
			{mode: ModeRekordbox, name: "rekordbox-chosen", number: 0x2b},
			{mode: ModeRekordbox, name: "rekordbox-refuses-cdj", number: 0x11, want: []byte{0x29, 0x2a, 0x2b, 0x2c}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := automaticNumbers(tc.mode, tc.number); !slices.Equal(got, tc.want) {
					t.Errorf("numbers % x, want % x", got, tc.want)
				}
			})
		}
	})
	t.Run("Pick", func(t *testing.T) {
		for _, tc := range []struct {
			fails  string
			held   map[string]byte
			mode   Mode
			name   string
			starts []time.Duration
			want   []byte
		}{
			{mode: ModeCDJ, name: "alone", starts: []time.Duration{0}, want: []byte{0x11}},
			{held: map[string]byte{"192.0.2.90": 0x11, "192.0.2.91": 0x29}, mode: ModeCDJ, name: "gap", starts: []time.Duration{0}, want: []byte{0x12}},
			{held: map[string]byte{"192.0.2.90": 0x11, "192.0.2.91": 0x12, "192.0.2.92": 0x29}, mode: ModeCDJ, name: "wired-full", starts: []time.Duration{0}, want: []byte{0x2a}},
			{mode: ModeCDJ, name: "dead-heat", starts: []time.Duration{0, 0, 0, 0}, want: []byte{0x11, 0x12, 0x29, 0x2a}},
			{mode: ModeCDJ, name: "higher-first", starts: []time.Duration{time.Second, 0}, want: []byte{0x12, 0x11}},
			{mode: ModeRekordbox, name: "rekordbox", starts: []time.Duration{0, 100 * time.Millisecond}, want: []byte{0x29, 0x2a}},
			{fails: "17, 18, 41, 42, 43, 44 are all in use", held: map[string]byte{"192.0.2.90": 0x11, "192.0.2.91": 0x12, "192.0.2.92": 0x29, "192.0.2.93": 0x2a, "192.0.2.94": 0x2b, "192.0.2.95": 0x2c}, mode: ModeCDJ, name: "full", starts: []time.Duration{0}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer synctest.Wait()
					defer cancel()
					var lan network
					for addr, number := range tc.held {
						d := lan.join(addr)
						go d.keepAlive(ctx, d.announcer(number))
					}
					got, errs := make([]byte, len(tc.starts)), make([]error, len(tc.starts))
					var wg sync.WaitGroup
					for i, start := range tc.starts {
						d := lan.join(netip.AddrFrom4([4]byte{192, 0, 2, byte(10 + i)}).String())
						wg.Go(func() {
							time.Sleep(start)
							if got[i], errs[i] = d.pick(ctx, tc.mode); errs[i] == nil {
								go d.keepAlive(ctx, d.announcer(got[i]))
							}
						})
					}
					wg.Wait()
					for _, err := range errs {
						if tc.fails == "" && err != nil || tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)) {
							t.Fatalf("error %v, want %q", err, tc.fails)
						}
					}
					if tc.fails == "" && !slices.Equal(got, tc.want) {
						t.Errorf("numbers % x, want % x", got, tc.want)
					}
				})
			})
		}
	})
	t.Run("WaitsForRekordbox", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer synctest.Wait()
			defer cancel()
			var lan network
			go lan.join("192.0.2.90").claimLikeRekordbox(ctx, 0x29)
			got, err := lan.join("192.0.2.10").pick(ctx, ModeRekordbox)
			if err != nil || got != 0x2a {
				t.Errorf("number %x %v, want 2a", got, err)
			}
		})
	})
	t.Run("Goodbye", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var lan network
			leaving := lan.join("192.0.2.90")
			go func() {
				a := leaving.announcer(0x11)
				leaving.broadcast(a.keepAlivePacket(1))
				time.Sleep(time.Second)
				leaving.broadcast(a.rbGoodbye())
			}()
			if got, err := lan.join("192.0.2.10").pick(t.Context(), ModeCDJ); err != nil || got != 0x11 {
				t.Errorf("number %x %v, want 11", got, err)
			}
		})
	})
	t.Run("Cancel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			var lan network
			start := time.Now()
			if _, err := lan.join("192.0.2.10").pick(ctx, ModeCDJ); err == nil || time.Since(start) != time.Second {
				t.Errorf("stopped after %v with %v", time.Since(start), err)
			}
		})
	})
	t.Run("Clash", func(t *testing.T) {
		for _, tc := range []struct {
			fixed  bool
			from   string
			moves  time.Duration
			name   string
			number byte
		}{
			{from: "192.0.2.5", moves: 0, name: "higher-moves", number: 0x11},
			{from: "192.0.2.90", moves: 3 * KeepAlive, name: "lower-moves-later", number: 0x11},
			{fixed: true, from: "192.0.2.5", moves: -1, name: "fixed-stays", number: 0x11},
			{from: "192.0.2.5", moves: -1, name: "other-number", number: 0x12},
			{from: "192.0.2.10", moves: -1, name: "itself", number: 0x11},
		} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c := numberClash{addr: netip.MustParseAddr("192.0.2.10"), fixed: tc.fixed, number: 0x11, trace: func(string) {}}
					moved := time.Duration(-1)
					for start := time.Now(); time.Since(start) < time.Minute && moved < 0; time.Sleep(KeepAlive) {
						if c.move(tc.number, netip.MustParseAddr(tc.from)) {
							moved = time.Since(start)
						}
					}
					if moved != tc.moves {
						t.Errorf("moved after %v, want %v", moved, tc.moves)
					}
				})
			})
		}
	})

	t.Run("SendsFromItsAddress", func(t *testing.T) {
		addr := netip.MustParseAddr("127.0.0.2")
		if probe, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(addr, 0))); err != nil {
			t.Skip("needs a second loopback address: ", err)
		} else {
			_ = probe.Close()
		}
		listen := func(ip net.IP) *net.UDPConn {
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Close() })
			return c
		}
		player := listen(net.IPv4(127, 0, 0, 1))
		a := Announcer{Addr: addr}
		if ok, err := a.send(listen(nil), a.rbGoodbye(), player.LocalAddr().(*net.UDPAddr)); !ok || err != nil {
			t.Fatalf("send = %v, %v", ok, err)
		}
		_ = player.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, from, err := player.ReadFromUDPAddrPort(make([]byte, 64))
		if err != nil || from.Addr().Unmap() != addr {
			t.Errorf("sent from %v, %v, want %v", from.Addr(), err, addr)
		}
	})

	t.Run("KeepsAnnouncing", func(t *testing.T) {
		if testing.Short() {
			t.Skip("waits for the announcer to claim its number")
		}
		testKeepsAnnouncing(t)
	})
	t.Run("Leave", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			rekordbox bool
		}{
			{name: "cdj"},
			{name: "rekordbox", rekordbox: true},
		} {
			t.Run(tc.name, func(t *testing.T) { testStop(t, tc.rekordbox) })
		}
	})
	t.Run("Move", func(t *testing.T) {
		if testing.Short() {
			t.Skip("waits for the announcer to claim its number")
		}
		testMove(t)
	})
}

func loopback(t *testing.T, port int) *net.UDPConn {
	t.Helper()
	c, err := shared.ListenPacket(t.Context(), "udp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.(*net.UDPConn)
}

func testStop(t *testing.T, rekordbox bool) {
	addr := netip.MustParseAddr("127.0.0.1")
	player := loopback(t, DiscoveryPort)
	a := Announcer{Addr: addr, Broadcast: addr, Number: 0x11, Rekordbox: rekordbox, Trace: func(string) {}}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	discovery, media := loopback(t, 0), loopback(t, 0)
	go func() { served <- a.Serve(ctx, discovery, media) }()
	time.AfterFunc(100*time.Millisecond, cancel)
	_ = player.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var buf [2048]byte
		n, err := player.Read(buf[:])
		if err != nil {
			t.Fatal("no goodbye: ", err)
		}
		if typ, number, ok := numberIn(buf[:n]); ok && typ == typeGoodbye && number == a.Number {
			break
		}
	}
	if err := <-served; err != nil {
		t.Error(err)
	}
}

func testKeepsAnnouncing(t *testing.T) {
	online := make(chan struct{})
	a := Announcer{Addr: netip.MustParseAddr("192.0.2.10"), Broadcast: netip.MustParseAddr("127.0.0.1"), Number: 0x29, Rekordbox: true}
	failing := false
	a.Trace = func(event string) {
		switch {
		case strings.Contains(event, "sends failing"):
			failing = true
		case strings.Contains(event, "online"):
			close(online)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	discovery, media := loopback(t, 0), loopback(t, 0)
	go func() { served <- a.Serve(ctx, discovery, media) }()
	select {
	case <-online:
	case <-time.After(20 * time.Second):
		t.Error("stopped announcing after a failed send")
	}
	cancel()
	if err := <-served; err != nil || !failing {
		t.Errorf("Serve = %v, sends failed %v", err, failing)
	}
}

func testMove(t *testing.T) {
	discovery := loopback(t, 0)
	a := Announcer{Addr: netip.MustParseAddr("192.0.2.10"), Broadcast: netip.MustParseAddr("127.0.0.1"), Number: 0x11, moves: true}
	other := loopback(t, 0)
	if _, err := other.WriteTo(a.keepAlivePacket(1), discovery.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	if err := a.Serve(t.Context(), discovery, loopback(t, 0)); !errors.Is(err, errNumberTaken) {
		t.Errorf("Serve = %v, want %v", err, errNumberTaken)
	}
}
