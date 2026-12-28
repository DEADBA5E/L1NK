package l1nk

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestPlayerInterface(t *testing.T) {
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
	t.Run("WaitsForPlayer", func(t *testing.T) {
		conn := loopback(t, 0)
		announce(t, conn, ComputerType, FirstCDJ)
		announce(t, conn, 1, 2)
		asked := 0
		got, err := playerInterface(t.Context(), conn, func(a netip.Addr) string {
			asked++
			return "to-" + a.String()
		})
		if err != nil || got != "to-127.0.0.1" || asked != 1 {
			t.Fatalf("interface %q after %d lookups, %v", got, asked, err)
		}
	})
	t.Run("Stops", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		if got, err := playerInterface(ctx, loopback(t, 0), interfaceTo); err == nil {
			t.Fatalf("interface %q with no players", got)
		}
	})
	t.Run("Reaches", func(t *testing.T) {
		link := Link{Addr: netip.MustParseAddr("169.254.7.1"), Mask: netip.MustParseAddr("255.255.0.0")}
		for addr, want := range map[string]bool{"169.254.200.9": true, "192.168.1.5": false} {
			if got := link.reaches(netip.MustParseAddr(addr)); got != want {
				t.Errorf("reaches %s = %t", addr, got)
			}
		}
	})
}
