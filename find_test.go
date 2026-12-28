package l1nk

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestHearPlayer(t *testing.T) {
	announce := func(t *testing.T, to *net.UDPConn, kind, number byte) {
		t.Helper()
		sender, err := net.DialUDP("udp4", nil, to.LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer sender.Close()
		packet := make([]byte, 54)
		copy(packet, packetMagic)
		packet[10], packet[36], packet[52] = typeKeepAlive, number, kind
		if _, err := sender.Write(packet); err != nil {
			t.Fatal(err)
		}
	}
	quiet := func(string) {}
	t.Run("Waits", func(t *testing.T) {
		for _, tc := range []struct {
			kind   byte
			name   string
			number byte
		}{
			{kind: 1, name: "cdj", number: 2},
			{kind: 1, name: "omnis-duo", number: 11},
			{kind: 2, name: "mixer", number: 33},
		} {
			t.Run(tc.name, func(t *testing.T) {
				conn := loopback(t, 0)
				announce(t, conn, ComputerType, FirstCDJ)
				announce(t, conn, tc.kind, tc.number)
				asked := 0
				got, _, err := waitForPlayer(t.Context(), conn, func(a netip.Addr) (string, netip.Addr) {
					asked++
					return "to-" + a.String(), a
				}, quiet)
				if err != nil || got != "to-127.0.0.1" || asked != 1 {
					t.Fatalf("interface %q after %d lookups, %v", got, asked, err)
				}
			})
		}
	})
	t.Run("Unmatched", func(t *testing.T) {
		conn := loopback(t, 0)
		for range 3 {
			announce(t, conn, 1, 2)
		}
		traces, asked := 0, 0
		got, _, err := waitForPlayer(t.Context(), conn, func(netip.Addr) (string, netip.Addr) {
			if asked++; asked == 3 {
				return "en0", netip.Addr{}
			}
			return "", netip.Addr{}
		}, func(string) { traces++ })
		if err != nil || got != "en0" || traces != 1 {
			t.Fatalf("interface %q with %d traces, %v", got, traces, err)
		}
	})
	t.Run("Stops", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		if got, _, err := waitForPlayer(ctx, loopback(t, 0), interfaceTo, quiet); err == nil {
			t.Fatalf("interface %q with no players", got)
		}
	})
	t.Run("Address", func(t *testing.T) {
		addrs := []net.Addr{
			&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
			&net.IPNet{IP: net.IPv4(192, 168, 1, 7), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.IPv4(169, 254, 7, 1), Mask: net.CIDRMask(16, 32)},
		}
		for _, tc := range []struct {
			name   string
			player string
			want   netip.Addr
		}{
			{name: "first", player: "192.168.1.5", want: netip.MustParseAddr("192.168.1.7")},
			{name: "second", player: "169.254.200.9", want: netip.MustParseAddr("169.254.7.1")},
			{name: "elsewhere", player: "10.0.0.5"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := addressTo(netip.MustParseAddr(tc.player), addrs); got != tc.want {
					t.Errorf("address %s, want %s", got, tc.want)
				}
			})
		}
	})
}
