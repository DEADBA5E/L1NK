package nowplaying

import (
	"net"
	"testing"

	"github.com/grandcat/zeroconf"
)

func TestMDNS(t *testing.T) {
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
