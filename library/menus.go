package library

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
)

const (
	itemAlbum      = 0x02
	itemAll        = 0xa0
	itemArtist     = 0x07
	itemAutoLoad   = 0x2f
	itemBitRate    = 0x10
	itemColor      = 0x13
	itemComment    = 0x23
	itemDateAdded  = 0x2e
	itemDuration   = 0x0b
	itemFolder     = 0x01
	itemGenre      = 0x06
	itemHistory    = 0x24
	itemHotCueBank = 0x2b
	itemKey        = 0x0f
	itemLabel      = 0x0e
	itemOrigArtist = 0x28
	itemPath       = 0x00
	itemPlaylist   = 0x08
	itemRating     = 0x0a
	itemRemixer    = 0x29
	itemTempo      = 0x0d
	itemTitle      = 0x04
	itemYear       = 0x11
)

const (
	autoLoadFlag = 0x100
	bankSlots    = 8
	categoryFold = "FOLDER"
	every        = 0xffffffff
	maxTempoStep = 6
	minBankCues  = 3
	searchLimit  = 1000
	sortAlbum    = 3
	sortArtist   = 2
	sortBPM      = 4
	sortKey      = 12
	sortRating   = 5
	sortedFlag   = 0x1000000
	unknownName  = "Unknown"
)

type menuFunc func(*Library, dbserver.Message) []dbserver.Item

var menus = map[uint16]menuFunc{
	0x1000: (*Library).root,
	0x1001: list(itemGenre, genreOf),
	0x1002: list(itemArtist, artistOf),
	0x1003: list(itemAlbum, albumOf),
	0x1004: tracksWhere(func(masterdb.Track, dbserver.Message) bool { return true }),
	0x1006: (*Library).bpms,
	0x1007: (*Library).ratings,
	0x1008: (*Library).decades,
	0x100a: list(itemLabel, labelOf),
	0x100d: (*Library).colorList,
	0x1010: (*Library).lengths,
	0x1011: (*Library).bitRates,
	0x1012: (*Library).historyList,
	0x1013: (*Library).fileNames,
	0x1014: (*Library).keyList,
	0x1017: (*Library).matching,
	0x1101: listWithin(itemArtist, artistOf, genreOf),
	0x1102: listWithin(itemAlbum, albumOf, artistOf),
	0x1103: tracksWithin(albumOf),
	0x1105: (*Library).playlist,
	0x1106: (*Library).tempoRanges,
	0x1107: tracksWhere(func(t masterdb.Track, req dbserver.Message) bool { return uint32(t.Rating) == req.Arg(2) }),
	0x1108: (*Library).years,
	0x110a: listWithin(itemArtist, artistOf, labelOf),
	0x110d: tracksWhere(func(t masterdb.Track, req dbserver.Message) bool { return t.ColorID == req.Arg(2) }),
	0x1110: tracksWhere(func(t masterdb.Track, req dbserver.Message) bool { return minutes(t) == req.Arg(2) }),
	0x1111: tracksWhere(func(t masterdb.Track, req dbserver.Message) bool { return uint32(t.BitRate) == req.Arg(2) }),
	0x1112: (*Library).historyTracks,
	0x1114: (*Library).keyNeighbors,
	0x1201: listWithin(itemAlbum, albumOf, genreOf, artistOf),
	0x1202: tracksWithin(artistOf, albumOf),
	0x1206: tracksWhere(inTempoRange),
	0x1208: tracksWhere(releasedIn),
	0x120a: listWithin(itemAlbum, albumOf, labelOf, artistOf),
	0x1214: (*Library).keyTracks,
	0x1301: tracksWithin(genreOf, artistOf, albumOf),
	0x1302: list(itemOrigArtist, originalArtistOf),
	0x130a: tracksWithin(labelOf, artistOf, albumOf),
	0x1400: (*Library).sortMenu,
	0x1402: listWithin(itemAlbum, albumOf, originalArtistOf),
	0x1502: tracksWithin(originalArtistOf, albumOf),
	0x1602: list(itemRemixer, remixerOf),
	0x1702: listWithin(itemAlbum, albumOf, remixerOf),
	0x1708: (*Library).yearsAdded,
	0x1802: tracksWithin(remixerOf, albumOf),
	0x1808: (*Library).monthsAdded,
	0x1908: (*Library).daysAdded,
	0x1a08: tracksWhere(addedOn),
	0x2001: (*Library).hotCueBanks,
}

func label(s string) string { return "￺" + s + "￻" }

// ! shows reports whether a category is on. A hidden one has 1 in Disable, but DATE ADDED has 5 by default, which
// ! leaves it out of the first menu only.
func (l *Library) shows(category string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.categories, func(c masterdb.Category) bool { return c.Name == category && c.Disable != 1 })
}

func (l *Library) root(dbserver.Message) []dbserver.Item {
	l.mu.Lock()
	defer l.mu.Unlock()
	var items []dbserver.Item
	for _, c := range l.categories {
		if c.Disable&1 != 0 || c.Name == categoryFold {
			continue
		}
		items = append(items, dbserver.Item{ID: c.ID, Label: label(c.Name), Type: uint32(byte(c.Class))})
	}
	return items
}

func (l *Library) sortMenu(dbserver.Message) []dbserver.Item {
	return []dbserver.Item{
		{ID: 0, Label: label("DEFAULT"), Type: 0xa1},
		{ID: 1, Label: label("ALPHABET"), Type: 0xa2},
		{ID: sortArtist, Label: label("ARTIST"), Type: 0x81},
		{ID: sortAlbum, Label: label("ALBUM"), Type: 0x82},
		{ID: sortBPM, Label: label("BPM"), Type: 0x85},
		{ID: sortRating, Label: label("RATING"), Type: 0x86},
		{ID: sortKey, Label: label("KEY"), Type: 0x8b},
	}
}

func lossless(t masterdb.Track) uint32 {
	if t.FileType == 5 {
		return 1
	}
	return 0
}

func autoLoad(t masterdb.Track) uint32 {
	if t.AutoLoadUnset {
		return 0
	}
	return 1
}

func trackRow(t masterdb.Track, flags, position uint32) dbserver.Item {
	return dbserver.Item{
		Artwork: t.ID, Flags: flags, ID: t.ID, Label: t.Title, Label3: t.Key.Name, Number2: KeyCode(t.Key.Name),
		Number3: t.Key.ID, Number4: uint32(t.BPM), Position: position, Type: itemTitle, Unknown: autoLoad(t)*autoLoadFlag | lossless(t),
	}
}

// ! rekordbox's IDs are text primary keys, so rows it does not order come back in the
// ! ID's text order; ties under every sort but the default fall back to that.
func idText(a, b uint32) int {
	return cmp.Compare(strconv.FormatUint(uint64(a), 10), strconv.FormatUint(uint64(b), 10))
}

func byTitle(a, b masterdb.Track) int {
	return cmp.Or(compareNames(a.Title, b.Title), cmp.Compare(a.CreatedAt, b.CreatedAt))
}

func byTitleID(a, b masterdb.Track) int {
	return cmp.Or(compareNames(a.Title, b.Title), idText(a.ID, b.ID))
}

func sortTracks(tracks []masterdb.Track, sort uint32) {
	slices.SortStableFunc(tracks, trackOrder(sort))
}

func missingLast(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func orderNames(a, b string) int { return cmp.Or(missingLast(a == "", b == ""), compareNames(a, b)) }

func orderNumbers[T cmp.Ordered](a, b T) int {
	var zero T
	return cmp.Or(missingLast(a == zero, b == zero), cmp.Compare(a, b))
}

func trackOrder(sort uint32) func(a, b masterdb.Track) int {
	return func(a, b masterdb.Track) int {
		switch sort {
		case 0:
			return byTitle(a, b)
		case sortArtist:
			return cmp.Or(orderNames(a.Artist.Name, b.Artist.Name), byTitleID(a, b))
		case sortAlbum:
			return cmp.Or(orderNames(a.Album.Name, b.Album.Name), byTitleID(a, b))
		case sortBPM:
			return cmp.Or(orderNumbers(a.BPM, b.BPM), byTitleID(a, b))
		case sortRating:
			return cmp.Or(cmp.Compare(b.Rating, a.Rating), byTitleID(a, b))
		case sortKey:
			return cmp.Or(orderNumbers(KeyCode(a.Key.Name), KeyCode(b.Key.Name)), byTitleID(a, b))
		}
		return byTitleID(a, b)
	}
}

func rows(tracks []masterdb.Track, flags uint32, position func(int, masterdb.Track) uint32) []dbserver.Item {
	items := make([]dbserver.Item, 0, len(tracks))
	for i, t := range tracks {
		items = append(items, trackRow(t, flags, position(i, t)))
	}
	return items
}

func noPosition(int, masterdb.Track) uint32 { return 0 }

func albumPosition(_ int, t masterdb.Track) uint32 { return uint32(t.TrackNo) }

func sortFlags(sort uint32) uint32 {
	if sort == 0 {
		return 0
	}
	return sortedFlag
}

func tracksWhere(match func(masterdb.Track, dbserver.Message) bool) menuFunc {
	return func(l *Library, req dbserver.Message) []dbserver.Item {
		tracks := l.all(func(t masterdb.Track) bool { return match(t, req) })
		sortTracks(tracks, req.Arg(1))
		return rows(tracks, sortFlags(req.Arg(1)), noPosition)
	}
}

func (l *Library) matching(req dbserver.Message) []dbserver.Item {
	source, ok := l.Source.(Matcher)
	if !ok {
		return []dbserver.Item{}
	}
	matches, err := source.Matches(req.Arg(2))
	if err != nil {
		return []dbserver.Item{}
	}
	tracks := l.all(func(t masterdb.Track) bool { return slices.Contains(matches, t.ID) })
	sortTracks(tracks, req.Arg(1))
	return rows(tracks, sortFlags(req.Arg(1)), albumPosition)
}

func fileName(t masterdb.Track) string {
	if t.FolderPath == "" {
		return ""
	}
	return filepath.Base(t.FolderPath)
}

func fileStem(t masterdb.Track) string {
	return strings.TrimSuffix(fileName(t), filepath.Ext(t.FolderPath))
}

func trackTitle(t masterdb.Track) string { return t.Title }

func (l *Library) fileNames(req dbserver.Message) []dbserver.Item {
	tracks := l.all(func(t masterdb.Track) bool { return t.FolderPath != "" })
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int {
		return cmp.Or(compareNames(fileName(a), fileName(b)), cmp.Compare(a.CreatedAt, b.CreatedAt))
	})
	items := rows(tracks, sortFlags(req.Arg(1)), noPosition)
	for i := range items {
		items[i].Label = fileName(tracks[i])
	}
	return items
}

type nameFunc func(masterdb.Track) masterdb.Named

func albumOf(t masterdb.Track) masterdb.Named { return t.Album }

func artistOf(t masterdb.Track) masterdb.Named { return t.Artist }

func genreOf(t masterdb.Track) masterdb.Named { return t.Genre }

func labelOf(t masterdb.Track) masterdb.Named { return t.Label }

func originalArtistOf(t masterdb.Track) masterdb.Named { return t.OriginalArtist }

func remixerOf(t masterdb.Track) masterdb.Named { return t.Remixer }

func namedRow(n masterdb.Named, typ uint32) dbserver.Item {
	it := dbserver.Item{ID: n.ID, Label: n.Name, Type: typ}
	if typ == itemAlbum {
		it.Artwork = n.ID
	}
	return it
}

func (l *Library) named(typ uint32, name nameFunc, keep func(masterdb.Track) bool) (items []dbserver.Item, unnamed bool) {
	seen := map[uint32]bool{}
	for _, t := range l.all(keep) {
		n := name(t)
		if n.ID == 0 {
			unnamed = true
			continue
		}
		if seen[n.ID] {
			continue
		}
		seen[n.ID] = true
		items = append(items, namedRow(n, typ))
	}
	slices.SortStableFunc(items, func(a, b dbserver.Item) int { return cmp.Or(compareNames(a.Label, b.Label), idText(a.ID, b.ID)) })
	return items, unnamed
}

func list(typ uint32, name nameFunc) menuFunc {
	return func(l *Library, _ dbserver.Message) []dbserver.Item {
		items, _ := l.named(typ, name, nil)
		return items
	}
}

// ! within matches tracks by the IDs a request asks for after its sort order, one for each name. ID 0 asks for tracks
// ! without that name, and every for any, except as the first, which rekordbox takes only from a list of names.
func within(req dbserver.Message, by []nameFunc) func(masterdb.Track) bool {
	first := req.Arg(2)
	return func(t masterdb.Track) bool {
		if first == 0 || first == every {
			return false
		}
		for i, name := range by {
			if id := req.Arg(2 + i); id != every && id != name(t).ID {
				return false
			}
		}
		return true
	}
}

func allRow() dbserver.Item { return dbserver.Item{ID: every, Label: label("ALL"), Type: itemAll} }

// ! listWithin starts with ALL when there is more than one row to choose from, and ends with a row for tracks without a name.
func listWithin(typ uint32, name nameFunc, by ...nameFunc) menuFunc {
	return func(l *Library, req dbserver.Message) []dbserver.Item {
		items, unnamed := l.named(typ, name, within(req, by))
		if unnamed {
			items = append(items, dbserver.Item{Label: unknownName, Type: typ})
		}
		if len(items) > 1 {
			items = slices.Insert(items, 0, allRow())
		}
		return items
	}
}

func byAlbumOrder(a, b masterdb.Track) int {
	return cmp.Or(cmp.Compare(a.TrackNo, b.TrackNo), byTitle(a, b))
}

// ! tracksWithin lists tracks in album order with their track numbers, unless every album of an artist, or every
// ! artist of a genre or label, was asked for.
func tracksWithin(by ...nameFunc) menuFunc {
	return func(l *Library, req dbserver.Message) []dbserver.Item {
		tracks := l.all(within(req, by))
		order, position := byAlbumOrder, albumPosition
		if len(by) > 1 && req.Arg(3) == every {
			order, position = byTitle, noPosition
		}
		if sort := req.Arg(1); sort != 0 {
			order = trackOrder(sort)
		}
		slices.SortStableFunc(tracks, order)
		return rows(tracks, sortedFlag, position)
	}
}

func distinct(values []uint32, typ uint32, descending bool) []dbserver.Item {
	slices.Sort(values)
	values = slices.Compact(values)
	if descending {
		slices.Reverse(values)
	}
	items := make([]dbserver.Item, len(values))
	for i, v := range values {
		items[i] = dbserver.Item{ID: v, Type: typ}
	}
	return items
}

func (l *Library) values(value func(masterdb.Track) uint32) []uint32 {
	var out []uint32
	for _, t := range l.all(nil) {
		out = append(out, value(t))
	}
	return out
}

func roundTempo(bpm int) int { return (bpm + 50) / 100 * 100 }

func (l *Library) bpms(dbserver.Message) []dbserver.Item {
	tempos := l.values(func(t masterdb.Track) uint32 { return uint32(roundTempo(t.BPM)) })
	return distinct(slices.DeleteFunc(tempos, func(bpm uint32) bool { return bpm == 0 }), itemTempo, false)
}

func (l *Library) tempoRanges(dbserver.Message) []dbserver.Item {
	items := make([]dbserver.Item, 0, maxTempoStep+1)
	for percent := uint32(0); percent <= maxTempoStep; percent++ {
		items = append(items, dbserver.Item{ID: percent, Type: itemTempo})
	}
	return items
}

func inTempoRange(t masterdb.Track, req dbserver.Message) bool {
	bpm, percent := int(req.Arg(2)), int(req.Arg(3))
	if percent == 0 {
		return roundTempo(t.BPM) == roundTempo(bpm)
	}
	return t.BPM >= bpm*(100-percent)/100 && t.BPM <= bpm*(100+percent)/100
}

func (l *Library) ratings(dbserver.Message) []dbserver.Item {
	return distinct(l.values(func(t masterdb.Track) uint32 { return uint32(t.Rating) }), itemRating, true)
}

func (l *Library) decades(dbserver.Message) []dbserver.Item {
	var years []uint32
	for _, t := range l.all(func(t masterdb.Track) bool { return t.ReleaseYear > 0 }) {
		years = append(years, uint32(t.ReleaseYear/10)*10)
	}
	return distinct(years, itemYear, true)
}

func (l *Library) years(req dbserver.Message) []dbserver.Item {
	var years []uint32
	for _, t := range l.all(func(t masterdb.Track) bool { return uint32(t.ReleaseYear/10)*10 == req.Arg(2) }) {
		years = append(years, uint32(t.ReleaseYear))
	}
	items := distinct(years, itemYear, true)
	if len(items) > 1 {
		items = slices.Insert(items, 0, allRow())
	}
	return items
}

func releasedIn(t masterdb.Track, req dbserver.Message) bool {
	decade, year := req.Arg(2), req.Arg(3)
	if year == every {
		return uint32(t.ReleaseYear/10)*10 == decade
	}
	return uint32(t.ReleaseYear) == year
}

func matches(asked uint32, value int) bool { return asked == every || asked == uint32(value) }

func addedOn(t masterdb.Track, req dbserver.Message) bool {
	at, ok := addedDate(t)
	month := req.Arg(3)
	return ok && matches(req.Arg(2), at.Year()) && matches(month, int(at.Month())) && (month == every || matches(req.Arg(4), at.Day()))
}

func (l *Library) added(keep func(time.Time) bool, value func(time.Time) int, descending bool) []dbserver.Item {
	var out []uint32
	for _, t := range l.all(nil) {
		if at, ok := addedDate(t); ok && keep(at) {
			out = append(out, uint32(value(at)))
		}
	}
	return distinct(out, itemDateAdded, descending)
}

func (l *Library) yearsAdded(dbserver.Message) []dbserver.Item {
	return l.added(func(time.Time) bool { return true }, time.Time.Year, true)
}

func (l *Library) monthsAdded(req dbserver.Message) []dbserver.Item {
	year := req.Arg(2)
	months := l.added(func(at time.Time) bool { return uint32(at.Year()) == year }, func(at time.Time) int { return int(at.Month()) }, false)
	return slices.Insert(months, 0, allRow())
}

func (l *Library) daysAdded(req dbserver.Message) []dbserver.Item {
	year, month := req.Arg(2), req.Arg(3)
	if month == every {
		return []dbserver.Item{allRow()}
	}
	days := l.added(func(at time.Time) bool { return matches(year, at.Year()) && matches(month, int(at.Month())) }, time.Time.Day, false)
	return slices.Insert(days, 0, allRow())
}

func minutes(t masterdb.Track) uint32 { return uint32(t.Length / 60) }

func (l *Library) lengths(dbserver.Message) []dbserver.Item {
	return distinct(l.values(minutes), itemDuration, true)
}

func (l *Library) bitRates(dbserver.Message) []dbserver.Item {
	return distinct(l.values(func(t masterdb.Track) uint32 { return uint32(t.BitRate) }), itemBitRate, true)
}

func (l *Library) colorList(dbserver.Message) []dbserver.Item {
	l.mu.Lock()
	defer l.mu.Unlock()
	items := make([]dbserver.Item, 0, len(l.colors))
	for _, c := range l.colors {
		items = append(items, dbserver.Item{ID: c.ID, Label: c.Comment, Type: itemColor + c.ID})
	}
	return items
}

var keyNames = [25]string{"", "Abm", "B", "Ebm", "F#", "Bbm", "Db", "Fm", "Ab", "Cm", "Eb", "Gm", "Bb", "Dm", "F", "Am", "C", "Em", "G", "Bm", "D", "F#m", "A", "Dbm", "E"}

func (l *Library) keyList(dbserver.Message) []dbserver.Item {
	var items []dbserver.Item
	for code := uint32(1); code <= 24; code++ {
		items = append(items, dbserver.Item{ID: code, Label: keyNames[code], Type: itemKey})
	}
	return items
}

func wheel(code, step uint32) uint32 { return (code-1+step)%24 + 1 }

// ! Neighbors widen with distance: 0 is the key itself, 1 adds its relative major or minor,
// ! and 2 adds the keys a fifth either side in the same mode, as rekordbox lists them.
func neighbors(code uint32, distance uint32) []uint32 {
	out := []uint32{code}
	if distance >= 1 {
		if code%2 == 1 {
			out = append(out, code+1)
		} else {
			out = append(out, code-1)
		}
	}
	if distance >= 2 {
		out = append(out, wheel(code, 22), wheel(code, 2))
	}
	return out
}

func (l *Library) keyNeighbors(req dbserver.Message) []dbserver.Item {
	code := req.Arg(2)
	if code < 1 || code > 24 {
		return []dbserver.Item{}
	}
	items := make([]dbserver.Item, 0, 3)
	for d := uint32(0); d <= 2; d++ {
		var names []string
		for _, k := range neighbors(code, d) {
			names = append(names, keyNames[k])
		}
		items = append(items, dbserver.Item{ID: code, Label: strings.Join(names, ", "), Number: d, Type: itemKey})
	}
	return items
}

// ! keyTracks lists every track when none has the keys asked for, as rekordbox does.
func (l *Library) keyTracks(req dbserver.Message) []dbserver.Item {
	code, distance := req.Arg(2), req.Arg(3)
	if code < 1 || code > 24 {
		return []dbserver.Item{}
	}
	keys := neighbors(code, min(distance, 2))
	tracks := l.all(func(t masterdb.Track) bool { return slices.Contains(keys, KeyCode(t.Key.Name)) })
	if len(tracks) == 0 {
		tracks = l.all(nil)
	}
	sortTracks(tracks, req.Arg(1))
	return rows(tracks, sortFlags(req.Arg(1)), noPosition)
}

func (l *Library) playlist(req dbserver.Message) []dbserver.Item {
	sort, id, folder := req.Arg(1), req.Arg(2), req.Arg(3) != 0
	if folder {
		l.mu.Lock()
		var children []masterdb.Playlist
		for _, p := range l.playlists {
			if p.ParentID == id {
				children = append(children, p)
			}
		}
		l.mu.Unlock()
		slices.SortStableFunc(children, func(a, b masterdb.Playlist) int {
			return cmp.Or(cmp.Compare(folderRank(a), folderRank(b)), cmp.Compare(a.Seq, b.Seq))
		})
		items := make([]dbserver.Item, 0, len(children))
		for _, p := range children {
			typ := uint32(itemPlaylist)
			if p.Attribute == masterdb.AttributeFolder {
				typ = itemFolder
			}
			items = append(items, dbserver.Item{ID: p.ID, Label: p.Name, Position: uint32(p.Seq), Type: typ})
		}
		return items
	}
	if smart, ok := l.smartList(id); ok {
		return l.smartRows(smart, sort)
	}
	entries, err := l.Source.Entries(id)
	if err != nil {
		return []dbserver.Item{}
	}
	return l.entryRows(entries, sort)
}

func (l *Library) smartList(id uint32) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.playlists {
		if p.ID == id && p.Attribute == masterdb.AttributeSmart {
			return p.SmartList, true
		}
	}
	return "", false
}

// ! A smart playlist lists its matching tracks in the order they were added, numbered from 1.
func (l *Library) smartRows(list string, sort uint32) []dbserver.Item {
	node, err := parseSmart(list)
	if err != nil {
		return []dbserver.Item{}
	}
	tracks := l.all(node.match)
	position := map[uint32]uint32{}
	for i, t := range tracks {
		position[t.ID] = uint32(i + 1)
	}
	flags := uint32(0)
	if sort != 0 {
		sortTracks(tracks, sort)
		flags = sortedFlag
	}
	return rows(tracks, flags, func(_ int, t masterdb.Track) uint32 { return position[t.ID] })
}

func folderRank(p masterdb.Playlist) int {
	if p.Attribute == masterdb.AttributeFolder {
		return 0
	}
	return 1
}

func (l *Library) entryRows(entries []masterdb.Entry, sort uint32) []dbserver.Item {
	slices.SortStableFunc(entries, func(a, b masterdb.Entry) int { return cmp.Compare(a.TrackNo, b.TrackNo) })
	type entry struct {
		position uint32
		track    masterdb.Track
	}
	var list []entry
	for _, e := range entries {
		if t, err := l.track(e.ContentID); err == nil {
			list = append(list, entry{position: uint32(e.TrackNo), track: t})
		}
	}
	if sort != 0 {
		order := trackOrder(sort)
		slices.SortStableFunc(list, func(a, b entry) int { return order(a.track, b.track) })
	}
	items := make([]dbserver.Item, 0, len(list))
	for _, e := range list {
		items = append(items, trackRow(e.track, sortedFlag, e.position))
	}
	return items
}

func (l *Library) historyList(dbserver.Message) []dbserver.Item {
	l.mu.Lock()
	defer l.mu.Unlock()
	items := []dbserver.Item{}
	for _, h := range l.histories {
		if h.Attribute == int(masterdb.AttributePlaylist) {
			items = append(items, dbserver.Item{ID: h.ID, Label: h.Name, Type: itemHistory})
		}
	}
	return items
}

func (l *Library) historyTracks(req dbserver.Message) []dbserver.Item {
	entries, err := l.Source.HistoryEntries(req.Arg(2))
	if err != nil {
		return []dbserver.Item{}
	}
	return l.entryRows(entries, req.Arg(1))
}

func (l *Library) hotCueBanks(req dbserver.Message) []dbserver.Item {
	source, ok := l.Source.(Banker)
	if !ok {
		return []dbserver.Item{}
	}
	if id, folder := req.Arg(1), req.Arg(2) == 1; !folder {
		return l.bankTracks(source, id, req.Arg(3))
	}
	banks, err := source.HotCueBanks()
	if err != nil {
		return []dbserver.Item{}
	}
	items := []dbserver.Item{}
	for _, b := range banks {
		if b.ParentID != req.Arg(1) {
			continue
		}
		typ := uint32(itemHotCueBank)
		if b.Attribute == masterdb.AttributeFolder {
			typ = itemFolder
		}
		items = append(items, dbserver.Item{ID: b.ID, Label: b.Name, Position: uint32(b.Seq), Type: typ})
	}
	return items
}

func firstCues(cues []masterdb.BankCue, limit uint32) []masterdb.BankCue {
	return cues[:min(len(cues), int(max(limit, minBankCues)))]
}

func (l *Library) bankTracks(source Banker, bank, limit uint32) []dbserver.Item {
	cues, err := source.BankCues(bank)
	if err != nil {
		return []dbserver.Item{}
	}
	items := []dbserver.Item{}
	for _, c := range firstCues(cues, limit) {
		t, err := l.track(c.ContentID)
		if err != nil {
			continue
		}
		items = append(items, trackRow(t, 0, uint32(c.TrackNo)))
	}
	return items
}
