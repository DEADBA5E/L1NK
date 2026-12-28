package l1nk

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type listening struct {
	status chan PlayerStatus
}

func (o listening) Beat(Beat) {}

func (o listening) Device(Device) {}

func (o listening) Status(st PlayerStatus) {
	o.status <- st
}

func TestListen(t *testing.T) {
	t.Run("Rejects", func(t *testing.T) {
		for _, tc := range []struct {
			cfg  Config
			name string
			want string
		}{
			{cfg: Config{Mode: "rb"}, name: "unknown-mode", want: "unknown mode"},
			{cfg: Config{Mode: ModeEncrypted}, name: "needs-cabinet", want: "needs a cabinet"},
			{cfg: Config{Cabinet: "cab"}, name: "cabinet", want: "only used in encrypted mode"},
			{cfg: Config{Cabinet: "cab", Mode: ModeEncrypted}, name: "encrypted", want: "needs a library to serve"},
			{cfg: Config{Interface: "nope0", Mode: ModeCDJ}, name: "interface", want: "interface"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := Listen(t.Context(), tc.cfg)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("Listen = %v, want %q", err, tc.want)
				}
			})
		}
	})
	t.Run("Joins", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		statuses := make(chan PlayerStatus, 1)
		cfg := Config{Mode: ModeCDJ, Name: "test", Number: 0x11, Observer: listening{status: statuses}, Trace: func(string) {}}
		discovery, media := loopback(t, 0), loopback(t, 0)
		done := make(chan error, 1)
		go func() {
			link := Link{Addr: netip.MustParseAddr("127.0.0.1"), Broadcast: netip.MustParseAddr("127.0.0.1"), MAC: [6]byte{2}}
			done <- join(ctx, cfg, link, discovery, media, nil)
		}()
		sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer sender.Close()
		packet := make([]byte, 0x80)
		copy(packet, packetMagic)
		packet[10] = typeStatusCDJ
		packet[0x21] = 1
		packet[0x28] = 0x29
		packet[0x29] = RekordboxSlot
		packet[0x2a] = 1
		binary.BigEndian.PutUint32(packet[0x2c:], 42)
		packet[0x7b] = 3
		if _, err := sender.WriteToUDP(packet, media.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		select {
		case st := <-statuses:
			if st.Player != 1 || st.Track != 42 || st.Slot != RekordboxSlot {
				t.Fatalf("status %+v", st)
			}
		case <-time.After(time.Second):
			t.Fatal("no status reached the observer")
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
