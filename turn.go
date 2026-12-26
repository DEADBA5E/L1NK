package l1nk

import (
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	rejoinQuiet  = 30 * time.Second
	rejoinTries  = 3
	rejoinWait   = 2 * KeepAlive
	turnInterval = 250 * time.Millisecond
)

// ! untilTurn is how long to wait before the next keep-alive. Each device number sends in its own part of the interval,
// ! by the clock, because a player that hears of several sources at once keeps only some of them.
func untilTurn(now time.Time, number byte) time.Duration {
	turn := max(slices.Index(automaticNumbers(ModeCDJ, 0), number), 0)
	wait := (KeepAlive + time.Duration(turn)*turnInterval - time.Duration(now.UnixNano())%KeepAlive) % KeepAlive
	if wait < turnInterval/2 {
		wait += KeepAlive
	}
	return wait
}

type meeting struct {
	left  time.Time
	since time.Time
	tries int
}

// ! meetings finds players that ask a source for its name or settings and then never for its media. A player takes in one
// ! new source a second and forgets others it met in that second, until they leave and join again.
type meetings struct {
	asks    byte
	mu      sync.Mutex
	players map[netip.Addr]*meeting
	wait    time.Duration
}

// ! newMeetings has sources with different numbers wait for different times, so they don't rejoin a player together.
// ! A CDJ-3000 asks sources on 41 to 44 for media only once they are opened, but it never asks for settings, so there
// ! only an OMNIS-DUO counts as having met the source.
func newMeetings(number byte) *meetings {
	asks, first := byte(typeNameQuery), byte(FirstCDJ)
	if number >= FirstRekordbox {
		asks, first = typeSettingsQuery, FirstRekordbox
	}
	turn := max(int(number)-int(first), 0)
	return &meetings{asks: asks, players: map[netip.Addr]*meeting{}, wait: rejoinWait * time.Duration(1+turn)}
}

func (m *meetings) heard(now time.Time, typ byte, from netip.Addr) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch p := m.players[from]; {
	case typ == typeMediaQuery:
		delete(m.players, from)
	case typ != m.asks:
	case p == nil || !p.left.IsZero() && now.Sub(p.left) >= rejoinQuiet:
		m.players[from] = &meeting{since: now}
	case p.since.IsZero():
		p.since = now
	}
}

func (m *meetings) forgotten(now time.Time) []netip.Addr {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []netip.Addr
	for addr, p := range m.players {
		if p.since.IsZero() || p.tries == rejoinTries || now.Sub(p.since) < m.wait {
			continue
		}
		p.left, p.since = now, time.Time{}
		p.tries++
		out = append(out, addr)
	}
	return out
}

// ! keepAlive announces this source, or first leaves the players that forgot it, which meet it again at its next turn.
func (a *Announcer) keepAlive(met *meetings, packet []byte, send func(b []byte, to netip.Addr) error) error {
	forgotten := met.forgotten(time.Now())
	if len(forgotten) == 0 {
		return send(packet, a.Broadcast)
	}
	for _, player := range forgotten {
		a.trace("rejoining " + player.String() + ", which forgot this source")
		if err := send(a.rbGoodbye(), player); err != nil {
			return err
		}
	}
	return nil
}
