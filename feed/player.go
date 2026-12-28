package feed

import (
	"cmp"
	"context"
	"math"
	"net/netip"
	"strconv"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/cockroachdb/errors"
)

const (
	playedMedia  = 0x11
	standInModel = "CDJ-3000"
	statusEvery  = 200 * time.Millisecond
)

// ! A Player stands in for a CDJ that is the tempo master and on air. It plays the beats of tracks that a dbserver at
// ! Addr has, without sound.
type Player struct {
	Addr      netip.Addr
	Around    int
	QueryPort int
	Speed     float64
	Trace     func(string)
	Tracks    []uint32
}

// ! passages are the beats to play, first to last: all of them, or those around each cue.
func passages(cues []Cue, beats, around int) [][2]int {
	if around <= 0 {
		return [][2]int{{1, beats}}
	}
	var out [][2]int
	for _, c := range cues {
		if c.Beat == 0 {
			continue
		}
		from, to := max(int(c.Beat)-around, 1), min(int(c.Beat)+around, beats)
		if n := len(out); n > 0 && from <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], to)
			continue
		}
		out = append(out, [2]int{from, to})
	}
	return out
}

func (p *Player) load(k Key) (analysis, error) {
	c, err := dbserver.DialQuery(p.Addr.String(), p.QueryPort, k.Source, 5*time.Second)
	if err != nil {
		return analysis{}, err
	}
	defer c.Close()
	return dbAnalysis(c, k.Source, k)
}

func (p *Player) Run(ctx context.Context, o l1nk.Observer) error {
	for ctx.Err() == nil {
		played, failed := false, error(nil)
		for _, id := range p.Tracks {
			ok, err := p.track(ctx, o, id)
			if err != nil {
				p.trace("skipping track " + strconv.Itoa(int(id)) + ": " + err.Error())
				failed = err
			}
			played = played || ok
		}
		if !played && ctx.Err() == nil {
			return cmp.Or(failed, errors.New("feed: no track to play has a beat grid and cue points"))
		}
	}
	return nil
}

func (p *Player) track(ctx context.Context, o l1nk.Observer, id uint32) (bool, error) {
	k := Key{Slot: SlotRekordbox, Source: playedMedia, Track: id}
	a, err := p.load(k)
	if err != nil {
		return false, err
	}
	beats, cues := a.grid, a.cues
	parts := passages(cues, len(beats), p.Around)
	if len(beats) == 0 || len(parts) == 0 {
		return false, nil
	}
	p.trace("playing track " + strconv.Itoa(int(id)) + ": " + strconv.Itoa(len(cues)) + " cues, " + strconv.Itoa(len(beats)) + " beats")
	st := l1nk.PlayerStatus{Extended: true, Master: true, Model: standInModel, OnAir: true, Play: 3, Player: 1, Playing: true, Slot: k.Slot, Source: k.Source, Track: id, TrackType: trackTypeAudio}
	for _, part := range parts {
		for n := part[0]; n <= part[1]; n++ {
			b := beats[n-1]
			length := time.Duration(math.Round(float64(time.Minute) / max(b.tempo, 1)))
			if n < len(beats) {
				length = time.Duration(beats[n].at-b.at) * time.Millisecond
			}
			o.Device(l1nk.Device{Address: p.Addr, Kind: l1nk.Computer, Model: "L1NK", Number: playedMedia})
			st.BPM, st.Beat, st.BeatInBar = b.tempo, uint32(n), b.bar
			if n > part[0] {
				o.Beat(l1nk.Beat{BPM: b.tempo, BeatInBar: b.bar, Model: standInModel, Next: length, Player: st.Player})
			}
			for _, c := range cues {
				if int(c.Beat) == n {
					p.trace("beat " + strconv.Itoa(n) + ": cue " + c.Hot + " " + c.Name)
				}
			}
			for left := time.Duration(float64(length) / p.speed()); left > 0; left -= statusEvery {
				o.Status(st)
				select {
				case <-ctx.Done():
					return true, nil
				case <-time.After(min(left, statusEvery)):
				}
			}
		}
	}
	return true, nil
}

func (p *Player) speed() float64 {
	if p.Speed <= 0 {
		return 1
	}
	return p.Speed
}

func (p *Player) trace(event string) {
	if p.Trace != nil {
		p.Trace(event)
	}
}
