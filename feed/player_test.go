package feed_test

import (
	"context"
	"slices"
	"testing"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/feed"
)

type tape struct {
	bars  []byte
	beats []uint32
	stop  func()
	until uint32
}

func (p *tape) Beat(l1nk.Beat)     {}
func (p *tape) Device(l1nk.Device) {}

func (p *tape) Status(st l1nk.PlayerStatus) {
	if n := len(p.beats); n == 0 || p.beats[n-1] != st.Beat {
		p.beats, p.bars = append(p.beats, st.Beat), append(p.bars, st.BeatInBar)
	}
	if st.Beat == p.until {
		p.stop()
	}
}

func TestPlayer(t *testing.T) {
	grid := make([]uint32, 40)
	for i := range grid {
		grid[i] = uint32(100 + 500*i)
	}
	files := exportFS(t)
	analyzed(t, files, 1, grid, []feed.Cue{{Hot: "A", Time: 1100}, {Name: "Drop", Time: 2600}, {Hot: "B", Time: 15100}})
	port := serveFiles(t, files)
	t.Run("Beats", func(t *testing.T) {
		for _, tc := range []struct {
			around int
			name   string
			tracks []uint32
			until  uint32
			want   []uint32
		}{
			{name: "whole-track", until: 9, want: []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9}},
			{around: 2, name: "around-cues", until: 33, want: []uint32{1, 2, 3, 4, 5, 6, 7, 8, 29, 30, 31, 32, 33}},
			{name: "skips-a-missing-track", tracks: []uint32{99}, until: 5, want: []uint32{1, 2, 3, 4, 5}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				got := &tape{stop: cancel, until: tc.until}
				if err := (&feed.Player{Addr: loopback, Around: tc.around, QueryPort: port, Speed: 200, Tracks: append(tc.tracks, 1)}).Run(ctx, got); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got.beats, tc.want) || got.bars[4] != 1 {
					t.Fatalf("beats %v in bar %v, want %v", got.beats, got.bars, tc.want)
				}
			})
		}
	})
	t.Run("Missing", func(t *testing.T) {
		if err := (&feed.Player{Addr: loopback, Around: 2, QueryPort: port, Tracks: []uint32{99}}).Run(t.Context(), &tape{}); err == nil {
			t.Fatal("played a track that is not there")
		}
	})
}
