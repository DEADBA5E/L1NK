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
		Waveform:  l1nk.Waveform3Band,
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
					want := []byte{1, 1, 0x11, 0, 36, 0x11, 4, 0, 0, 0x12, 0x34, 0x56, 0x78, 0, 0, 0, 1, 1, 1, 4, 1, 1, 1, 1, 1, 1, 0}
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
			{name: "rekordbox-link", packet: l1nk.SyncInfoPacket, want: append([]byte{1, 1, 0x11, 0, 36, 0x11, 4, 0, 0, 0x12, 0x34, 0x56, 0x78, 0, 0, 0, 1, 1, 1, 4, 1, 1, 1, 1, 1, 1}, make([]byte, 15)...)},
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
	t.Run("Status", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			packet func() []byte
			want   l1nk.PlayerStatus
			wantOK bool
		}{
			{name: "playing", packet: func() []byte {
				b := query(0x0a, 292)
				b = append(b, make([]byte, 292-len(b))...)
				b[0x21], b[0x28], b[0x29], b[0x2a], b[0x7b] = 1, 0x29, 4, 1, 3
				binary.BigEndian.PutUint32(b[0x2c:], 0xec700d)
				return b
			}, want: l1nk.PlayerStatus{Extended: true, Pitch: -100, Play: 3, Player: 1, Slot: 4, Source: 0x29, Track: 0xec700d, TrackType: 1}, wantOK: true},
			{name: "short", packet: func() []byte { return query(0x0a, 48) }},
			{name: "other-type", packet: func() []byte { return append(query(0x29, 292), make([]byte, 256)...) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := l1nk.ParseStatus(tc.packet())
				if ok != tc.wantOK || got != tc.want {
					t.Fatalf("status %+v %v, want %+v %v", got, ok, tc.want, tc.wantOK)
				}
			})
		}
	})
	t.Run("LoadTrack", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			player byte
			track  uint32
		}{
			{name: "player1", player: 1, track: 0xec700d},
			{name: "player4", player: 4, track: 7},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := l1nk.LoadTrackPacket(0x29, tc.player, tc.track)
				if len(b) != 88 || b[10] != 0x19 || binary.BigEndian.Uint16(b[34:]) != 0x34 || b[40] != 0x29 || b[41] != 4 || b[42] != 1 {
					t.Fatalf("load track % x", b)
				}
				if binary.BigEndian.Uint32(b[44:]) != tc.track || b[0x40] != tc.player-1 {
					t.Fatalf("load track target % x", b[40:72])
				}
			})
		}
	})
}
