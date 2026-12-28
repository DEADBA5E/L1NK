package feed_test

import (
	"cmp"
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/feed"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}

func playing(player byte, track uint32, flags ...string) l1nk.PlayerStatus {
	s := l1nk.PlayerStatus{BPM: 124, Extended: true, Pitch: 1, Play: 3, Player: player, Playing: true, Slot: feed.SlotUSB, Source: player, Track: track}
	for _, f := range flags {
		switch f {
		case "master":
			s.Master = true
		case "on-air":
			s.OnAir = true
		case "paused":
			s.Playing, s.Play = false, 5
		}
	}
	return s
}

type mixer map[byte]float64

func (m mixer) Audible(player byte) (float64, bool) {
	w, ok := m[player]
	return w, ok
}

func TestStore(t *testing.T) {
	t.Run("Focus", func(t *testing.T) {
		for _, tc := range []struct {
			beats   []byte
			mixer   feed.Mixer
			name    string
			onAir   []byte
			source  string
			sources map[byte]string
			steps   []l1nk.PlayerStatus
			want    byte
		}{
			{name: "none", source: feed.Inferred, steps: []l1nk.PlayerStatus{playing(1, 5, "paused"), playing(2, 6, "paused")}},
			{name: "only-playing", onAir: []byte{2}, source: feed.Inferred, steps: []l1nk.PlayerStatus{playing(1, 5, "paused"), playing(2, 6)}, want: 2},
			{name: "latest-start", onAir: []byte{1, 2}, source: feed.Inferred, steps: []l1nk.PlayerStatus{playing(1, 5), playing(2, 6)}, want: 2},
			{name: "master-wins", onAir: []byte{1, 2}, source: feed.Inferred, steps: []l1nk.PlayerStatus{playing(1, 5, "master"), playing(2, 6)}, want: 1},
			{name: "on-air-flag", onAir: []byte{2}, source: feed.FlagSource, steps: []l1nk.PlayerStatus{playing(1, 5, "master"), playing(2, 6, "on-air")}, want: 2},
			{name: "flag-needs-play", source: feed.FlagSource, steps: []l1nk.PlayerStatus{playing(1, 5, "on-air", "paused"), playing(2, 6)}},
			{beats: []byte{2}, name: "beats-only", onAir: []byte{2}, source: feed.FlagSource, sources: map[byte]string{2: feed.Inferred}, steps: []l1nk.PlayerStatus{playing(1, 5, "on-air", "paused")}, want: 2},
			{name: "no-track", source: feed.Inferred, steps: []l1nk.PlayerStatus{playing(1, 0)}},
			{mixer: mixer{1: 0.25, 2: 0.75}, name: "mixer", onAir: []byte{1, 2}, source: feed.MixerSource, steps: []l1nk.PlayerStatus{playing(1, 5, "master"), playing(2, 6, "paused")}, want: 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := &clock{now: time.Unix(1000, 0)}
				s := &feed.Store{Clock: c.Now, Mixer: tc.mixer}
				for _, st := range tc.steps {
					s.Status(st)
					c.Add(time.Second)
				}
				for _, p := range tc.beats {
					s.Beat(l1nk.Beat{BPM: 120, Player: p})
				}
				snap := s.Snapshot()
				if snap.Focus != tc.want {
					t.Fatalf("focus %d, want %d", snap.Focus, tc.want)
				}
				var onAir []byte
				for _, d := range snap.Decks {
					if want := cmp.Or(tc.sources[d.Player], tc.source); d.OnAirSource != want {
						t.Fatalf("deck %d source %q", d.Player, d.OnAirSource)
					}
					if d.OnAir {
						onAir = append(onAir, d.Player)
					}
				}
				if string(onAir) != string(tc.onAir) {
					t.Fatalf("on air %v, want %v", onAir, tc.onAir)
				}
			})
		}
	})
	t.Run("Events", func(t *testing.T) {
		c := &clock{now: time.Unix(1000, 0)}
		s := &feed.Store{Clock: c.Now, Name: "duo"}
		snap, events, cancel := s.Subscribe()
		defer cancel()
		if len(snap.Decks) != 0 || snap.Name != "duo" {
			t.Fatalf("snapshot %+v", snap)
		}
		s.Device(l1nk.Device{Address: netip.MustParseAddr("192.0.2.1"), Kind: l1nk.Player, Model: "CDJ-3000", Number: 1})
		s.Status(playing(1, 5))
		s.Status(playing(1, 5))
		want := []string{feed.EventDeck, feed.EventFocus}
		for _, typ := range want {
			e := <-events
			if e.Type != typ {
				t.Fatalf("event %+v, want %s", e, typ)
			}
			if typ == feed.EventDeck && (e.Deck.Model != "CDJ-3000" || e.Deck.Address != "192.0.2.1" || e.Deck.BPM != 125.24 || !e.Deck.Playing) {
				t.Fatalf("deck %+v", e.Deck)
			}
		}
		select {
		case e := <-events:
			t.Fatalf("repeat status sent %+v", e)
		default:
		}
		c.Add(l1nk.DeviceTimeout)
		s.Expire()
		if e := <-events; e.Type != feed.EventGone || e.Player != 1 {
			t.Fatalf("event %+v", e)
		}
		if d, ok := s.Focus(); ok {
			t.Fatalf("focus %+v after expiry", d)
		}
	})
	t.Run("Beats", func(t *testing.T) {
		c := &clock{now: time.Unix(1000, 0)}
		s := &feed.Store{Clock: c.Now}
		s.Beat(l1nk.Beat{BPM: 128, BeatInBar: 2, Model: "CDJ-2000NXS2", Pitch: -2, Player: 3})
		d, ok := s.Focus()
		if !ok || d.Player != 3 || !d.Playing || !d.OnAir || d.BPM != 125.44 || d.TrackBPM != 128 || d.BeatInBar != 2 {
			t.Fatalf("focus %+v %v", d, ok)
		}
		c.Add(feed.BeatTimeout)
		s.Expire()
		if d := s.Snapshot().Decks[0]; d.Playing || d.OnAir {
			t.Fatalf("deck %+v still playing without beats", d)
		}
	})
	t.Run("Count", func(t *testing.T) {
		c := &clock{now: time.Unix(1000, 0)}
		s := &feed.Store{Clock: c.Now}
		at := func(track, beat uint32, bar byte, flags ...string) func() {
			st := playing(1, track, flags...)
			st.Beat, st.BeatInBar = beat, bar
			return func() { s.Status(st) }
		}
		beat := func(bar byte) func() { return func() { s.Beat(l1nk.Beat{BPM: 120, BeatInBar: bar, Player: 1}) } }
		for _, tc := range []struct {
			name string
			step func()
			wait time.Duration
			want uint32
		}{
			{name: "beat-before-status", step: beat(3)},
			{name: "status", step: at(5, 15, 3), want: 15},
			{name: "beat-of-status", step: beat(3), want: 15},
			{name: "next-beat", step: beat(4), wait: 400 * time.Millisecond, want: 16},
			{name: "late-status", step: at(5, 15, 3), wait: 20 * time.Millisecond, want: 16},
			{name: "next-bar", step: beat(1), wait: 480 * time.Millisecond, want: 17},
			{name: "missed-beat", step: beat(3), wait: time.Second, want: 17},
			{name: "caught-up", step: at(5, 19, 3), want: 19},
			{name: "back-a-beat", step: at(5, 18, 2), wait: 200 * time.Millisecond, want: 18},
			{name: "paused", step: at(5, 18, 2, "paused"), want: 18},
			{name: "beat-while-paused", step: beat(3), want: 18},
			{name: "another-track", step: at(6, 0, 0)},
		} {
			c.Add(tc.wait)
			tc.step()
			if got := s.Snapshot().Decks[0].Beat; got != tc.want {
				t.Fatalf("%s: beat %d, want %d", tc.name, got, tc.want)
			}
		}
	})
	t.Run("Resolve", func(t *testing.T) {
		c := &clock{now: time.Unix(1000, 0)}
		found := feed.Key{Slot: feed.SlotUSB, Source: 2, Track: 6}
		missing := feed.Key{Slot: feed.SlotUSB, Source: 3, Track: 7}
		l := &lookup{tracks: map[feed.Key]feed.Track{found: {Art: "abc", Title: "found"}}}
		s := &feed.Store{Clock: c.Now, Lookup: l}
		s.Device(l1nk.Device{Address: netip.MustParseAddr("192.0.2.2"), Number: 2})
		s.Status(playing(2, 6))
		s.Status(playing(2, 6))
		eventually(t, func() bool {
			d, ok := s.Focus()
			return ok && d.Track != nil
		})
		if d, _ := s.Focus(); d.Track.Title != "found" || d.Art != "abc" {
			t.Fatalf("deck %+v", d)
		}
		s.Status(playing(3, 7))
		if l.count(missing) != 0 {
			t.Fatal("resolved without an address")
		}
		s.Device(l1nk.Device{Address: netip.MustParseAddr("192.0.2.3"), Number: 3})
		eventually(t, func() bool { return l.count(missing) == 1 })
		time.Sleep(5 * time.Millisecond)
		s.Status(playing(3, 7))
		c.Add(feed.RetryAfter)
		eventually(t, func() bool {
			s.Status(playing(3, 7))
			return l.count(missing) == 2
		})
		if l.count(found) != 1 {
			t.Fatalf("found resolved %d times", l.count(found))
		}
	})
	t.Run("Merge", func(t *testing.T) {
		c := &clock{now: time.Unix(1000, 0)}
		s := &feed.Store{Clock: c.Now}
		s.Beat(l1nk.Beat{BPM: 120, Player: 1})
		s.Merge("duo", []feed.Deck{
			{OnAir: true, Player: 1, Playing: true, Track: &feed.Track{Title: "remote"}},
			{Player: 2, Track: &feed.Track{Title: "cued"}},
		})
		snap := s.Snapshot()
		if len(snap.Decks) != 2 || snap.Decks[0].Origin != "duo" || snap.Decks[0].Track.Title != "remote" || snap.Focus != 1 {
			t.Fatalf("snapshot %+v", snap)
		}
		s.Status(playing(1, 5))
		s.Drop("duo", 2)
		snap = s.Snapshot()
		if len(snap.Decks) != 1 || snap.Decks[0].Origin != "duo" {
			t.Fatalf("snapshot %+v", snap)
		}
		c.Add(l1nk.DeviceTimeout)
		s.Expire()
		if snap := s.Snapshot(); len(snap.Decks) != 0 {
			t.Fatalf("snapshot %+v", snap)
		}
	})
}

type lookup struct {
	calls  map[feed.Key]int
	mu     sync.Mutex
	tracks map[feed.Key]feed.Track
}

func (l *lookup) count(k feed.Key) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls[k]
}

func (l *lookup) Resolve(_ context.Context, k feed.Key, _ netip.Addr) (feed.Track, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == nil {
		l.calls = map[feed.Key]int{}
	}
	l.calls[k]++
	t, ok := l.tracks[k]
	if !ok {
		return t, context.DeadlineExceeded
	}
	return t, nil
}
