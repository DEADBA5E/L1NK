package l1nk_test

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"
	"unicode/utf16"

	"github.com/DEADBA5E/L1NK"
)

func announcer() *l1nk.Announcer {
	return &l1nk.Announcer{
		Addr:      netip.MustParseAddr("192.0.2.10"),
		Broadcast: netip.MustParseAddr("192.0.2.255"),
		MAC:       [6]byte{2, 0, 0, 0, 0, 1},
		Name:      "L1NK",
		Number:    0x11,
		Playlists: 13,
		Tracks:    1537,
	}
}

func query(typ byte, size int, body ...byte) []byte {
	b := append([]byte("Qspt1WmJOL"), typ)
	b = append(b, make([]byte, 20)...)
	b = append(b, 1, 0, 1)
	b = binary.BigEndian.AppendUint16(b, uint16(size-36))
	return append(b, body...)
}

func TestAnnouncer(t *testing.T) {
	t.Run("Reply", func(t *testing.T) {
		for _, tc := range []struct {
			check  func(t *testing.T, b []byte)
			from   netip.Addr
			name   string
			packet []byte
			to     netip.Addr
		}{
			{
				check: func(t *testing.T, b []byte) {
					if len(b) != 192 || b[10] != 0x06 || binary.BigEndian.Uint32(b[36:]) != 0x11 || binary.BigEndian.Uint32(b[40:]) != 4 {
						t.Fatalf("media reply header % x", b[:48])
					}
					if binary.BigEndian.Uint16(b[166:]) != 1537 || binary.BigEndian.Uint32(b[172:]) != 13 {
						t.Fatalf("media counts % x", b[160:180])
					}
					name := make([]uint16, 9)
					for i := range name {
						name[i] = binary.BigEndian.Uint16(b[44+2*i:])
					}
					if string(utf16.Decode(name)) != "rekordbox" {
						t.Fatalf("media name % x", b[44:64])
					}
				},
				from:   netip.MustParseAddr("192.0.2.59"),
				name:   "media",
				packet: query(0x05, 48, 192, 0, 2, 59, 0, 0, 0, 0x11, 0, 0, 0, 4),
				to:     netip.MustParseAddr("192.0.2.59"),
			},
			{
				check: func(t *testing.T, b []byte) {
					want := []byte{1, 1, 0x11, 0, 36, 0x11, 4, 0, 0, 0x12, 0x34, 0x56, 0x78, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0}
					if len(b) != 72 || b[10] != 0x47 || !bytes.Equal(b[31:58], want) {
						t.Fatalf("link info % x", b)
					}
				},
				from:   netip.MustParseAddr("192.0.2.59"),
				name:   "link",
				packet: query(0x46, 40, 1, 4, 0, 0),
				to:     netip.MustParseAddr("192.0.2.59"),
			},
			{
				check: func(t *testing.T, b []byte) {
					if len(b) != 296 || b[10] != 0x11 || b[41] != 'L' {
						t.Fatalf("name reply % x", b[:48])
					}
				},
				from:   netip.MustParseAddr("192.0.2.59"),
				name:   "name",
				packet: query(0x10, 36),
				to:     netip.MustParseAddr("192.0.2.59"),
			},
			{
				from:   netip.MustParseAddr("192.0.2.59"),
				name:   "other-player",
				packet: query(0x05, 48, 192, 0, 2, 59, 0, 0, 0, 0x12, 0, 0, 0, 4),
			},
			{
				from:   netip.MustParseAddr("192.0.2.59"),
				name:   "garbage",
				packet: []byte("not dj link"),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				to, b := announcer().Reply(tc.packet, tc.from)
				if tc.check == nil {
					if b != nil {
						t.Fatalf("unexpected reply % x", b)
					}
					return
				}
				if to != tc.to {
					t.Fatalf("reply to %v, want %v", to, tc.to)
				}
				tc.check(t, b)
			})
		}
	})
	t.Run("Packets", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			packet func(a *l1nk.Announcer) []byte
			want   []byte
		}{
			{name: "claim", packet: func(a *l1nk.Announcer) []byte { return l1nk.ClaimPacket(a, 2) }, want: []byte{1, 3, 0, 44, 2, 4, 2, 0, 0, 0, 0, 1}},
			{name: "number", packet: func(a *l1nk.Announcer) []byte { return l1nk.NumberPacket(a, 3) }, want: []byte{1, 3, 0, 50, 192, 0, 2, 10, 2, 0, 0, 0, 0, 1, 0x11, 3, 4, 1}},
			{name: "keepalive", packet: func(a *l1nk.Announcer) []byte { return l1nk.KeepAlivePacket(a, 5) }, want: []byte{1, 3, 0, 54, 0x11, 1, 2, 0, 0, 0, 0, 1, 192, 0, 2, 10, 5, 1, 0, 0, 4, 0x88}},
			{name: "status", packet: l1nk.StatusPacket, want: []byte{1, 1, 0x11, 0, 0x14, 0x11, 0, 0, 0xc0, 0, 0x10, 0, 0, 0, 0, 0, 0, 0, 0x10, 0, 0, 0, 9, 0xff, 0}},
			{name: "name", packet: l1nk.NamePacket, want: append([]byte{0x11, 1, 0, 0, 0, 'L', 0, '1', 0, 'N', 0, 'K'}, make([]byte, 248)...)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := tc.packet(announcer())
				if string(b[:10]) != "Qspt1WmJOL" || !bytes.Equal(b[len(b)-len(tc.want):], tc.want) {
					t.Fatalf("packet\n got % x\nwant % x", b, tc.want)
				}
			})
		}
	})
}
