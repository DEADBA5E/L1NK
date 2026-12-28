package feed

import (
	"cmp"
	"context"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
)

const (
	BeatTimeout     = 2 * time.Second
	EventDeck       = "deck"
	EventFocus      = "focus"
	EventGone       = "gone"
	EventSnapshot   = "snapshot"
	FlagSource      = "flag"
	Inferred        = "inferred"
	MixerSource     = "mixer"
	RetryAfter      = 15 * time.Second
	SlotRekordbox   = 4
	SlotSD          = 2
	SlotUSB         = 3
	analysisRetries = 3
	beatLag         = 100 * time.Millisecond
	eventBuffer     = 64
)

type Key struct {
	Slot   byte
	Source byte
	Track  uint32
}

func (k Key) String() string {
	return strconv.Itoa(int(k.Source)) + "/" + strconv.Itoa(int(k.Slot)) + "/" + strconv.FormatUint(uint64(k.Track), 10)
}

type Track struct {
	Album    string  `json:"album,omitempty"`
	Art      string  `json:"-"`
	ArtFrom  string  `json:"artFrom,omitempty"`
	Artist   string  `json:"artist,omitempty"`
	BPM      float64 `json:"bpm,omitempty"`
	Cues     []Cue   `json:"cues,omitempty"`
	Duration int     `json:"duration,omitempty"`
	File     string  `json:"file,omitempty"`
	Genre    string  `json:"genre,omitempty"`
	Key      string  `json:"key,omitempty"`
	Title    string  `json:"title,omitempty"`
	Via      string  `json:"via,omitempty"`
	Waveform string  `json:"waveform,omitempty"`
	analysis string
	artwork  uint32
	grid     []gridBeat
	image    string
	partial  bool
}

type Mixer interface {
	Audible(player byte) (weight float64, ok bool)
}

type Lookup interface {
	Resolve(ctx context.Context, k Key, addr netip.Addr) (Track, error)
}

type Deck struct {
	Address     string    `json:"address,omitempty"`
	Art         string    `json:"art,omitempty"`
	Audible     float64   `json:"audible"`
	BPM         float64   `json:"bpm"`
	Beat        uint32    `json:"beat,omitempty"`
	BeatInBar   byte      `json:"beatInBar,omitempty"`
	Master      bool      `json:"master"`
	Model       string    `json:"model,omitempty"`
	OnAir       bool      `json:"onAir"`
	OnAirFlag   bool      `json:"onAirFlag"`
	OnAirSource string    `json:"onAirSource"`
	Origin      string    `json:"origin,omitempty"`
	Pitch       float64   `json:"pitch"`
	Player      byte      `json:"player"`
	Playing     bool      `json:"playing"`
	Position    int       `json:"position,omitempty"`
	Since       time.Time `json:"since,omitzero"`
	Slot        byte      `json:"slot,omitempty"`
	Source      byte      `json:"source,omitempty"`
	Sync        bool      `json:"sync"`
	Track       *Track    `json:"track,omitempty"`
	TrackBPM    float64   `json:"trackBpm"`
	TrackID     uint32    `json:"trackId,omitempty"`
	beatAt      time.Time
	seen        time.Time
	status      bool
}

func (d *Deck) key() Key { return Key{Slot: d.Slot, Source: d.Source, Track: d.TrackID} }

type Snapshot struct {
	Decks []Deck `json:"decks"`
	Focus byte   `json:"focus"`
	Name  string `json:"name,omitempty"`
}

type Event struct {
	Deck   *Deck  `json:"deck,omitempty"`
	Focus  byte   `json:"focus"`
	Player byte   `json:"player,omitempty"`
	Type   string `json:"type"`
}

type Store struct {
	Clock    func() time.Time
	Lookup   Lookup
	Mixer    Mixer
	Name     string
	Trace    func(string)
	addrs    map[byte]netip.Addr
	ctx      context.Context
	decks    map[byte]*Deck
	failed   map[Key]time.Time
	focus    byte
	models   map[byte]string
	mu       sync.Mutex
	pending  map[Key]bool
	retries  map[Key]retry
	subs     map[chan Event]struct{}
	upstream map[string]map[byte]Deck
	view     map[byte]Deck
}

func (s *Store) now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now()
}

func (s *Store) init() {
	if s.decks == nil {
		s.addrs, s.decks, s.failed, s.models = map[byte]netip.Addr{}, map[byte]*Deck{}, map[Key]time.Time{}, map[byte]string{}
		s.pending, s.retries, s.subs, s.upstream, s.view = map[Key]bool{}, map[Key]retry{}, map[chan Event]struct{}{}, map[string]map[byte]Deck{}, map[byte]Deck{}
	}
}

func (s *Store) Run(ctx context.Context) error {
	s.mu.Lock()
	s.init()
	s.ctx = ctx
	s.mu.Unlock()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			s.Expire()
		}
	}
}

func (s *Store) deck(player byte) *Deck {
	d, ok := s.decks[player]
	if !ok {
		d = &Deck{Player: player}
		s.decks[player] = d
	}
	d.seen = s.now()
	if a, ok := s.addrs[player]; ok {
		d.Address = a.String()
	}
	if m := s.models[player]; m != "" && d.Model == "" {
		d.Model = m
	}
	return d
}

func (s *Store) Device(dev l1nk.Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if old, ok := s.addrs[dev.Number]; !ok || old != dev.Address {
		maps.DeleteFunc(s.failed, func(k Key, _ time.Time) bool { return k.Source == dev.Number })
	}
	s.addrs[dev.Number], s.models[dev.Number] = dev.Address, dev.Model
	if d, ok := s.decks[dev.Number]; ok {
		d.Address = dev.Address.String()
	}
	s.publish()
}

func (s *Store) Beat(b l1nk.Beat) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	d := s.deck(b.Player)
	d.Model = cmp.Or(b.Model, d.Model)
	if d.status && d.Playing && d.Beat != 0 && b.BeatInBar == d.BeatInBar%4+1 {
		d.Beat++
	}
	d.TrackBPM, d.Pitch, d.BPM, d.BeatInBar = b.BPM, b.Pitch, b.Tempo(), b.BeatInBar
	d.beatAt = d.seen
	if !d.status {
		s.setPlaying(d, true)
	}
	s.publish()
}

func (s *Store) Status(st l1nk.PlayerStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	d := s.deck(st.Player)
	d.Model = cmp.Or(st.Model, d.Model)
	if k := (Key{Slot: st.Slot, Source: st.Source, Track: st.Track}); k != d.key() {
		d.Slot, d.Source, d.TrackID, d.Track, d.Art, d.Beat, d.beatAt = st.Slot, st.Source, st.Track, nil, "", 0, time.Time{}
	}
	playing := st.Playing
	if st.Extended {
		d.status = true
		d.TrackBPM, d.Pitch, d.BPM, d.Master, d.Sync, d.OnAirFlag = st.BPM, st.Pitch, st.Tempo(), st.Master, st.Sync, st.OnAir
		if late := st.Playing && st.Beat+1 == d.Beat && d.seen.Sub(d.beatAt) < beatLag; !late {
			d.Beat = st.Beat
			if st.Beat != 0 {
				d.BeatInBar = st.BeatInBar
			}
		}
	} else {
		playing = st.Play == 3 || st.Play == 4 || st.Play == 7
	}
	s.setPlaying(d, playing && st.Track != 0)
	s.publish()
}

func (s *Store) setPlaying(d *Deck, playing bool) {
	if playing && !d.Playing {
		d.Since = s.now()
	}
	d.Playing = playing
}

func (s *Store) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	now := s.now()
	for p, d := range s.decks {
		if now.Sub(d.seen) >= l1nk.DeviceTimeout {
			delete(s.decks, p)
			continue
		}
		if !d.status && d.Playing && now.Sub(d.beatAt) >= BeatTimeout {
			d.Playing = false
		}
	}
	for origin, decks := range s.upstream {
		maps.DeleteFunc(decks, func(_ byte, d Deck) bool { return now.Sub(d.seen) >= l1nk.DeviceTimeout })
		if len(decks) == 0 {
			delete(s.upstream, origin)
		}
	}
	s.publish()
}

func (s *Store) Merge(origin string, decks []Deck) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	now := s.now()
	m := map[byte]Deck{}
	for _, d := range decks {
		if s.echo(d) {
			continue
		}
		d.Origin, d.seen = cmp.Or(d.Origin, origin), now
		m[d.Player] = d
	}
	s.upstream[origin] = m
	s.publish()
}

func (s *Store) MergeDeck(origin string, d Deck) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if s.echo(d) {
		return
	}
	if s.upstream[origin] == nil {
		s.upstream[origin] = map[byte]Deck{}
	}
	d.Origin, d.seen = cmp.Or(d.Origin, origin), s.now()
	s.upstream[origin][d.Player] = d
	s.publish()
}

func (s *Store) echo(d Deck) bool { return s.Name != "" && d.Origin == s.Name }

func (s *Store) Drop(origin string, player byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	delete(s.upstream[origin], player)
	s.publish()
}

func (s *Store) infer() {
	flagged := false
	for _, d := range s.decks {
		flagged = flagged || d.OnAirFlag
	}
	for _, d := range s.decks {
		if s.Mixer != nil {
			if w, ok := s.Mixer.Audible(d.Player); ok {
				d.Audible, d.OnAir, d.OnAirSource = w, w > 0, MixerSource
				continue
			}
		}
		d.OnAir, d.OnAirSource = d.Playing && (d.OnAirFlag || !flagged || !d.status), Inferred
		if flagged && d.status {
			d.OnAirSource = FlagSource
		}
		d.Audible = 0
		if d.OnAir {
			d.Audible = 1
		}
	}
}

func better(a, b Deck) bool {
	score := func(d Deck) int {
		n := 0
		if d.Track != nil {
			n += 2
		}
		if d.Playing {
			n++
		}
		return n
	}
	return score(a) > score(b)
}

func (s *Store) merged() map[byte]Deck {
	out := map[byte]Deck{}
	for _, origin := range slices.Sorted(maps.Keys(s.upstream)) {
		for p, d := range s.upstream[origin] {
			if cur, ok := out[p]; !ok || better(d, cur) {
				out[p] = d
			}
		}
	}
	for p, d := range s.decks {
		if cur, ok := out[p]; !ok || !better(cur, *d) {
			local := *d
			local.Origin = s.Name
			out[p] = local
		}
	}
	return out
}

func rank(decks map[byte]Deck, previous byte) byte {
	var best *Deck
	for _, p := range slices.Sorted(maps.Keys(decks)) {
		d := decks[p]
		if !d.OnAir {
			continue
		}
		if best == nil || cmp.Or(
			cmp.Compare(d.Audible, best.Audible),
			boolCompare(d.Master, best.Master),
			d.Since.Compare(best.Since),
		) > 0 {
			best = &d
		}
	}
	if best != nil {
		return best.Player
	}
	if _, ok := decks[previous]; ok {
		return previous
	}
	return 0
}

func boolCompare(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

type retry struct {
	at    time.Time
	count int
}

// ! Players from before the CDJ-2000NXS2 never give a whole analysis, so asking again has a limit.
func (s *Store) wanted(d *Deck, now time.Time) bool {
	k := d.key()
	if d.Track == nil {
		return now.Sub(s.failed[k]) >= RetryAfter
	}
	r := s.retries[k]
	return d.Track.partial && r.count <= analysisRetries && now.Sub(r.at) >= RetryAfter
}

func (s *Store) retried(k Key) { s.retries[k] = retry{at: s.now(), count: s.retries[k].count + 1} }

func (s *Store) resolve() {
	if s.Lookup == nil {
		return
	}
	now := s.now()
	for _, d := range s.decks {
		k := d.key()
		if k.Track == 0 || !s.wanted(d, now) || s.pending[k] {
			continue
		}
		addr, ok := s.addrs[k.Source]
		if !ok {
			s.failed[k] = now
			s.retried(k)
			if s.Trace != nil {
				s.Trace("feed: " + k.String() + ": no address for player " + strconv.Itoa(int(k.Source)))
			}
			continue
		}
		s.pending[k] = true
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		go func() {
			t, err := s.Lookup.Resolve(ctx, k, addr)
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.pending, k)
			if err != nil {
				s.failed[k] = s.now()
				s.retried(k)
				if s.Trace != nil {
					s.Trace("feed: " + k.String() + ": " + err.Error())
				}
				return
			}
			delete(s.failed, k)
			if t.partial {
				s.retried(k)
			} else {
				delete(s.retries, k)
			}
			for _, d := range s.decks {
				if d.key() == k && (d.Track == nil || !t.partial || len(t.Cues) > len(d.Track.Cues)) {
					d.Track, d.Art = &t, t.Art
				}
			}
			s.publish()
		}()
	}
}

func (s *Store) publish() {
	s.infer()
	s.resolve()
	for _, d := range s.decks {
		d.Position = 0
		if d.Track != nil {
			d.Position = gridTime(d.Track.grid, d.Beat)
		}
	}
	view := s.merged()
	for p, d := range view {
		if old, ok := s.view[p]; !ok || !same(old, d) {
			s.send(Event{Deck: &d, Focus: s.focus, Player: p, Type: EventDeck})
		}
	}
	for p := range s.view {
		if _, ok := view[p]; !ok {
			s.send(Event{Focus: s.focus, Player: p, Type: EventGone})
		}
	}
	s.view = view
	if focus := rank(view, s.focus); focus != s.focus {
		s.focus = focus
		s.send(Event{Focus: focus, Player: focus, Type: EventFocus})
	}
}

func same(a, b Deck) bool {
	ta, tb := a.Track, b.Track
	a.Track, b.Track, a.seen, b.seen, a.beatAt, b.beatAt = nil, nil, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	return a == b && (ta == tb || reflect.DeepEqual(ta, tb))
}

func (s *Store) send(e Event) {
	for c := range s.subs {
		select {
		case c <- e:
		default:
		}
	}
}

func (s *Store) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	return s.snapshot()
}

func (s *Store) snapshot() Snapshot {
	snap := Snapshot{Decks: []Deck{}, Focus: s.focus, Name: s.Name}
	for _, p := range slices.Sorted(maps.Keys(s.view)) {
		snap.Decks = append(snap.Decks, s.view[p])
	}
	return snap
}

func (s *Store) Subscribe() (Snapshot, <-chan Event, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	c := make(chan Event, eventBuffer)
	s.subs[c] = struct{}{}
	return s.snapshot(), c, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, c)
	}
}

func (s *Store) Focus() (Deck, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.view[s.focus]
	return d, ok && s.focus != 0
}
