package library

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
)

const (
	itemAlbum      = 0x02
	itemArtist     = 0x07
	itemBitRate    = 0x10
	itemColor      = 0x13
	itemComment    = 0x23
	itemDateAdded  = 0x2e
	itemDuration   = 0x0b
	itemFolder     = 0x01
	itemGenre      = 0x06
	itemHistory    = 0x24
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
	allAlbums    = 0xffffffff
	categoryFold = "FOLDER"
	noAlbum      = "UNKNOWN"
	searchLimit  = 1000
	sortAlbum    = 3
	sortArtist   = 2
	sortBPM      = 4
	sortKey      = 12
	sortRating   = 5
	sortedFlag   = 0x1000000
	trackFlags   = 0x100
)

type menuFunc func(*Library, dbserver.Message) []dbserver.Item

var menus = map[uint16]menuFunc{
	0x1000: (*Library).root,
	0x1001: (*Library).genres,
	0x1002: (*Library).artists,
	0x1003: (*Library).albums,
	0x1004: (*Library).trackList,
	0x1006: (*Library).bpms,
	0x1007: (*Library).ratings,
	0x1008: (*Library).decades,
	0x100a: (*Library).labels,
	0x100d: (*Library).colorList,
	0x1010: (*Library).lengths,
	0x1011: (*Library).bitRates,
	0x1012: (*Library).historyList,
	0x1013: (*Library).fileNames,
	0x1014: (*Library).keyList,
	0x1101: (*Library).genreArtists,
	0x1102: (*Library).artistAlbums,
	0x1103: (*Library).albumTracks,
	0x1105: (*Library).playlist,
	0x1112: (*Library).historyTracks,
	0x1114: (*Library).keyNeighbors,
	0x1202: (*Library).artistAlbumTracks,
	0x1214: (*Library).keyTracks,
	0x1400: (*Library).sortMenu,
}

func label(s string) string { return "￺" + s + "￻" }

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

func trackRow(t masterdb.Track, flags, position uint32) dbserver.Item {
	return dbserver.Item{
		Artwork: t.ID, Flags: flags, ID: t.ID, Label: t.Title, Label3: t.Key.Name, Number2: KeyCode(t.Key.Name),
		Number3: t.Key.ID, Number4: uint32(t.BPM), Position: position, Type: itemTitle, Unknown: trackFlags | lossless(t),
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

func trackOrder(sort uint32) func(a, b masterdb.Track) int {
	return func(a, b masterdb.Track) int {
		switch sort {
		case 0:
			return byTitle(a, b)
		case sortArtist:
			return cmp.Or(compareNames(a.Artist.Name, b.Artist.Name), byTitleID(a, b))
		case sortAlbum:
			return cmp.Or(compareNames(a.Album.Name, b.Album.Name), byTitleID(a, b))
		case sortBPM:
			return cmp.Or(cmp.Compare(a.BPM, b.BPM), byTitleID(a, b))
		case sortRating:
			return cmp.Or(cmp.Compare(b.Rating, a.Rating), byTitleID(a, b))
		case sortKey:
			return cmp.Or(cmp.Compare(KeyCode(a.Key.Name), KeyCode(b.Key.Name)), byTitleID(a, b))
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

func (l *Library) trackList(req dbserver.Message) []dbserver.Item {
	tracks := l.all(nil)
	sortTracks(tracks, req.Arg(1))
	return rows(tracks, sortFlags(req.Arg(1)), noPosition)
}

func (l *Library) fileNames(req dbserver.Message) []dbserver.Item {
	tracks := l.all(func(t masterdb.Track) bool { return t.FolderPath != "" })
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int {
		return cmp.Or(compareNames(filepath.Base(a.FolderPath), filepath.Base(b.FolderPath)), cmp.Compare(a.CreatedAt, b.CreatedAt))
	})
	items := rows(tracks, sortFlags(req.Arg(1)), noPosition)
	for i := range items {
		items[i].Label = filepath.Base(tracks[i].FolderPath)
	}
	return items
}

func (l *Library) named(pick func(masterdb.Track) masterdb.Named, typ uint32, artwork bool, keep func(masterdb.Track) bool) []dbserver.Item {
	seen := map[uint32]bool{}
	var items []dbserver.Item
	for _, t := range l.all(keep) {
		n := pick(t)
		if n.ID == 0 || seen[n.ID] {
			continue
		}
		seen[n.ID] = true
		it := dbserver.Item{ID: n.ID, Label: n.Name, Type: typ}
		if artwork {
			it.Artwork = n.ID
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(a, b dbserver.Item) int { return cmp.Or(compareNames(a.Label, b.Label), idText(a.ID, b.ID)) })
	return items
}

func artistOf(t masterdb.Track) masterdb.Named { return t.Artist }

func albumOf(t masterdb.Track) masterdb.Named { return t.Album }

func (l *Library) artists(dbserver.Message) []dbserver.Item {
	return l.named(artistOf, itemArtist, false, nil)
}

func (l *Library) albums(dbserver.Message) []dbserver.Item {
	return l.named(albumOf, itemAlbum, true, nil)
}

func (l *Library) genres(dbserver.Message) []dbserver.Item {
	return l.named(func(t masterdb.Track) masterdb.Named { return t.Genre }, itemGenre, false, nil)
}

func (l *Library) labels(dbserver.Message) []dbserver.Item {
	return l.named(func(t masterdb.Track) masterdb.Named { return t.Label }, itemLabel, false, nil)
}

func (l *Library) genreArtists(req dbserver.Message) []dbserver.Item {
	genre := req.Arg(2)
	return l.named(artistOf, itemArtist, false, func(t masterdb.Track) bool { return t.Genre.ID == genre })
}

func (l *Library) artistAlbums(req dbserver.Message) []dbserver.Item {
	artist := req.Arg(2)
	items := l.named(albumOf, itemAlbum, true, func(t masterdb.Track) bool { return t.Artist.ID == artist })
	if len(l.all(func(t masterdb.Track) bool { return t.Artist.ID == artist && t.Album.ID == 0 })) > 0 {
		items = append(items, dbserver.Item{Label: noAlbum, Type: itemAlbum})
	}
	return items
}

func byAlbumOrder(tracks []masterdb.Track) {
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int {
		return cmp.Or(cmp.Compare(a.TrackNo, b.TrackNo), byTitle(a, b))
	})
}

func (l *Library) albumTracks(req dbserver.Message) []dbserver.Item {
	album := req.Arg(2)
	tracks := l.all(func(t masterdb.Track) bool { return t.Album.ID == album })
	byAlbumOrder(tracks)
	return rows(tracks, sortedFlag, albumPosition)
}

func (l *Library) artistAlbumTracks(req dbserver.Message) []dbserver.Item {
	artist, album := req.Arg(2), req.Arg(3)
	tracks := l.all(func(t masterdb.Track) bool {
		return t.Artist.ID == artist && (album == allAlbums || t.Album.ID == album)
	})
	byAlbumOrder(tracks)
	if album == allAlbums {
		return rows(tracks, sortedFlag, noPosition)
	}
	return rows(tracks, sortedFlag, albumPosition)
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

func (l *Library) bpms(dbserver.Message) []dbserver.Item {
	return distinct(l.values(func(t masterdb.Track) uint32 { return uint32((t.BPM+50)/100) * 100 }), itemTempo, false)
}

func (l *Library) ratings(dbserver.Message) []dbserver.Item {
	return distinct(l.values(func(t masterdb.Track) uint32 { return uint32(t.Rating) }), itemRating, false)
}

func (l *Library) decades(dbserver.Message) []dbserver.Item {
	var years []uint32
	for _, t := range l.all(func(t masterdb.Track) bool { return t.ReleaseYear > 0 }) {
		years = append(years, uint32(t.ReleaseYear/10)*10)
	}
	return distinct(years, itemYear, true)
}

func (l *Library) lengths(dbserver.Message) []dbserver.Item {
	return distinct(l.values(func(t masterdb.Track) uint32 { return uint32(t.Length / 60) }), itemDuration, true)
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
	present := map[uint32]bool{}
	for _, t := range l.all(nil) {
		present[KeyCode(t.Key.Name)] = true
	}
	var items []dbserver.Item
	for code := uint32(1); code <= 24; code++ {
		if present[code] {
			items = append(items, dbserver.Item{ID: code, Label: keyNames[code], Type: itemKey})
		}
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

func (l *Library) keyTracks(req dbserver.Message) []dbserver.Item {
	code, distance := req.Arg(2), req.Arg(3)
	if code < 1 || code > 24 {
		return []dbserver.Item{}
	}
	keys := neighbors(code, min(distance, 2))
	tracks := l.all(func(t masterdb.Track) bool { return slices.Contains(keys, KeyCode(t.Key.Name)) })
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
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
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

// ! rekordbox answers the history menu with an empty list in LINK mode, whatever the
// ! arguments, though it lists a history's tracks when asked for one by ID.
func (l *Library) historyList(dbserver.Message) []dbserver.Item {
	return []dbserver.Item{}
}

func (l *Library) historyTracks(req dbserver.Message) []dbserver.Item {
	entries, err := l.Source.HistoryEntries(req.Arg(2))
	if err != nil {
		return []dbserver.Item{}
	}
	return l.entryRows(entries, req.Arg(1))
}
