package l1nk

import (
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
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
	since time.Time
	tries int
}

// ! meetings finds players that ask a source for its settings and then never for its media. An OMNIS-DUO takes in one
// ! new source a second and forgets others it met in that second, until they leave and join again. A CDJ-3000 never asks
// ! for settings, and only asks for media when the source is opened.
type meetings struct {
	mu      sync.Mutex
	players map[netip.Addr]*meeting
	wait    time.Duration
}

// ! newMeetings has sources with different numbers wait for different times, so they don't rejoin a player together.
func newMeetings(number byte) *meetings {
	return &meetings{players: map[netip.Addr]*meeting{}, wait: rejoinWait * time.Duration(1+number-rekordboxDevice)}
}

func (m *meetings) heard(now time.Time, typ byte, from netip.Addr) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch p := m.players[from]; {
	case typ == typeMediaQuery:
		delete(m.players, from)
	case typ != typeSettingsQuery:
	case p == nil:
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
		p.since = time.Time{}
		p.tries++
		out = append(out, addr)
	}
	return out
}
