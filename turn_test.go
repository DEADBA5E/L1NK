package l1nk

import (
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestTurn(t *testing.T) {
	t.Run("Wait", func(t *testing.T) {
		start := time.Unix(3000, 0)
		for _, tc := range []struct {
			name   string
			now    time.Duration
			number byte
			want   time.Duration
		}{
			{name: "first", number: 17, want: KeepAlive},
			{name: "second", number: 18, want: 250 * time.Millisecond},
			{name: "last", number: 44, want: 1250 * time.Millisecond},
			{name: "late", now: 300 * time.Millisecond, number: 18, want: 1450 * time.Millisecond},
			{name: "woke-early", now: 249 * time.Millisecond, number: 18, want: 1501 * time.Millisecond},
			{name: "first-woke-early", now: KeepAlive - time.Millisecond, number: 17, want: KeepAlive + time.Millisecond},
			{name: "chosen-by-hand", number: 5, want: KeepAlive},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := untilTurn(start.Add(tc.now), tc.number); got != tc.want {
					t.Fatalf("%v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("Rejoin", func(t *testing.T) {
		type packet struct {
			at  time.Duration
			typ byte
		}
		for _, tc := range []struct {
			heard  []packet
			name   string
			number byte
			want   []time.Duration
		}{
			{heard: []packet{{at: 0, typ: typeSettingsQuery}}, name: "forgotten", number: 41, want: []time.Duration{3 * time.Second}},
			{heard: []packet{{at: 0, typ: typeSettingsQuery}}, name: "forgotten-by-number", number: 43, want: []time.Duration{9 * time.Second}},
			{heard: []packet{{at: 0, typ: typeSettingsQuery}, {at: 4 * time.Second, typ: typeSettingsQuery}}, name: "forgotten-again", number: 41, want: []time.Duration{3 * time.Second, 7 * time.Second}},
			{heard: []packet{
				{at: 0, typ: typeSettingsQuery}, {at: 4 * time.Second, typ: typeSettingsQuery}, {at: 8 * time.Second, typ: typeSettingsQuery}, {at: 12 * time.Second, typ: typeSettingsQuery},
			}, name: "gives-up", number: 41, want: []time.Duration{3 * time.Second, 7 * time.Second, 11 * time.Second}},
			{heard: []packet{
				{at: 0, typ: typeSettingsQuery}, {at: 4 * time.Second, typ: typeSettingsQuery}, {at: 8 * time.Second, typ: typeSettingsQuery}, {at: 12 * time.Second, typ: typeSettingsQuery},
				{at: 45 * time.Second, typ: typeSettingsQuery},
			}, name: "back-later", number: 41, want: []time.Duration{3 * time.Second, 7 * time.Second, 11 * time.Second, 48 * time.Second}},
			{heard: []packet{{at: 0, typ: typeNameQuery}}, name: "wired", number: 17, want: []time.Duration{3 * time.Second}},
			{heard: []packet{{at: 0, typ: typeNameQuery}}, name: "wired-by-number", number: 18, want: []time.Duration{6 * time.Second}},
			{heard: []packet{{at: 0, typ: typeNameQuery}}, name: "wlan-not-opened", number: 41},
			{heard: []packet{{at: 0, typ: typeSettingsQuery}, {at: time.Second, typ: typeMediaQuery}}, name: "remembered", number: 41},
		} {
			t.Run(tc.name, func(t *testing.T) {
				player, start := netip.MustParseAddr("10.0.0.2"), time.Unix(3000, 0)
				m := newMeetings(tc.number)
				var got []time.Duration
				for at := time.Duration(0); at <= time.Minute; at += time.Second {
					for _, p := range tc.heard {
						if p.at == at {
							m.heard(start.Add(at), p.typ, player)
						}
					}
					if len(m.forgotten(start.Add(at))) > 0 {
						got = append(got, at)
					}
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("rejoined at %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("KeepAlive", func(t *testing.T) {
		player, broadcast := netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("10.0.0.255")
		for _, tc := range []struct {
			met  time.Duration
			name string
			want []netip.Addr
		}{
			{met: time.Minute, name: "forgotten", want: []netip.Addr{player, broadcast}},
			{name: "just-met", want: []netip.Addr{broadcast, broadcast}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a, m := &Announcer{Addr: netip.MustParseAddr("10.0.0.1"), Broadcast: broadcast, Number: 41}, newMeetings(41)
				m.heard(time.Now().Add(-tc.met), typeSettingsQuery, player)
				var got []netip.Addr
				for range tc.want {
					err := a.keepAlive(m, a.rbKeepAlive(1), func(b []byte, to netip.Addr) error {
						if want := map[netip.Addr]byte{broadcast: typeKeepAlive, player: typeGoodbye}[to]; b[10] != want {
							t.Errorf("sent %#x to %s, want %#x", b[10], to, want)
						}
						got = append(got, to)
						return nil
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("sent to %v, want %v", got, tc.want)
				}
			})
		}
	})
}
