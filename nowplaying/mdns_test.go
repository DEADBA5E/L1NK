package nowplaying

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/grandcat/zeroconf"
)

func TestMDNS(t *testing.T) {
	t.Run("Follow", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			peers []string
			want  []string
		}{
			{name: "new-peers", peers: []string{"127.0.0.1:1", "127.0.0.1:2"}, want: []string{"127.0.0.1:1", "127.0.0.1:2"}},
			{name: "same-address", peers: []string{"127.0.0.1:1", "127.0.0.1:1"}, want: []string{"127.0.0.1:1"}},
			{name: "gone-peer-dropped", peers: []string{"127.0.0.1:1"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				w := &Watcher{Store: &Store{Name: "self"}, giveUp: time.Hour}
				if tc.want == nil {
					w.giveUp = time.Nanosecond
				}
				for _, p := range tc.peers {
					w.follow(ctx, p, w.giveUp)
				}
				deadline := time.Now().Add(time.Second)
				for !slices.Equal(w.upstreams(), tc.want) && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if got := w.upstreams(); !slices.Equal(got, tc.want) && (len(got) != 0 || len(tc.want) != 0) {
					t.Fatalf("upstreams %v, want %v", got, tc.want)
				}
			})
		}
	})
	t.Run("Instance", func(t *testing.T) {
		for _, tc := range []struct {
			ifaces []net.Interface
			name   string
			port   int
			want   string
		}{
			{ifaces: []net.Interface{{Flags: net.FlagLoopback, HardwareAddr: net.HardwareAddr{0, 0, 0, 0, 0, 1}}, {HardwareAddr: net.HardwareAddr{2, 0, 0, 0x9c, 0xcc, 0}}}, name: "mac-suffix", port: DefaultPort, want: "duo-9ccc00"},
			{ifaces: []net.Interface{{Flags: net.FlagLoopback}}, name: "no-mac", port: DefaultPort, want: "duo"},
			{ifaces: []net.Interface{{Flags: net.FlagLoopback}}, name: "other-port", port: 9000, want: "duo-9000"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := Instance("duo", tc.port, tc.ifaces); got != tc.want {
					t.Fatalf("instance %q, want %q", got, tc.want)
				}
			})
		}
	})
	t.Run("Host", func(t *testing.T) {
		mac := []net.Interface{{HardwareAddr: net.HardwareAddr{2, 0, 0, 0x9c, 0xcc, 0}}}
		for _, tc := range []struct {
			host   string
			ifaces []net.Interface
			name   string
			port   int
			want   string
		}{
			{host: "mini.local", ifaces: mac, name: "name-and-mac", port: DefaultPort, want: "mini-9ccc00-l1nk"},
			{ifaces: mac, name: "no-hostname", port: DefaultPort, want: "9ccc00-l1nk"},
			{ifaces: []net.Interface{{Flags: net.FlagLoopback}}, name: "nothing", port: DefaultPort, want: "l1nk"},
			{host: "duo", ifaces: mac, name: "other-port", port: 9000, want: "duo-9ccc00-9000-l1nk"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := Host(tc.host, tc.port, tc.ifaces); got != tc.want {
					t.Fatalf("host %q, want %q", got, tc.want)
				}
			})
		}
	})
	t.Run("Peer", func(t *testing.T) {
		for _, tc := range []struct {
			entry  zeroconf.ServiceEntry
			name   string
			want   Peer
			wantOK bool
		}{
			{entry: zeroconf.ServiceEntry{AddrIPv4: []net.IP{net.IPv4(10, 0, 0, 61)}, Port: DefaultPort, Text: TXT("duo", "v1")}, name: "ipv4",
				want: Peer{API: APIPath, Addr: "10.0.0.61:8791", Name: "duo", Role: Role, Version: "v1"}, wantOK: true},
			{entry: zeroconf.ServiceEntry{AddrIPv6: []net.IP{net.ParseIP("fe80::1"), net.ParseIP("fd00::2")}, Port: 9000, Text: TXT("mac", "dev")}, name: "ipv6",
				want: Peer{API: APIPath, Addr: "[fd00::2]:9000", Name: "mac", Role: Role, Version: "dev"}, wantOK: true},
			{entry: zeroconf.ServiceEntry{Port: 1, Text: []string{"role=other"}}, name: "no-address", want: Peer{Role: "other"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := peer(&tc.entry)
				if ok != tc.wantOK || got != tc.want {
					t.Fatalf("peer %+v %v, want %+v %v", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})
}
