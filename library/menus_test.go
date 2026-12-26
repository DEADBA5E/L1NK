package library

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
)

type shelf struct {
	fake
	bankCues   map[uint32][]masterdb.BankCue
	banks      []masterdb.HotCueBank
	categories []masterdb.Category
	entries    map[uint32][]masterdb.Entry
	histories  []masterdb.History
	history    map[uint32][]masterdb.Entry
	matches    map[uint32][]uint32
	playlists  []masterdb.Playlist
}

func (s shelf) All(table string) ([]masterdb.Named, error) {
	pick := map[string]func(masterdb.Track) masterdb.Named{"djmdAlbum": albumOf, "djmdArtist": artistOf}[table]
	var out []masterdb.Named
	for _, t := range s.tracks {
		if n := pick(t); n.ID != 0 && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (s shelf) Categories() ([]masterdb.Category, error) { return s.categories, nil }

func (s shelf) BankCues(id uint32) ([]masterdb.BankCue, error) { return s.bankCues[id], nil }

func (s shelf) Histories() ([]masterdb.History, error) { return s.histories, nil }

func (s shelf) HotCueBanks() ([]masterdb.HotCueBank, error) { return s.banks, nil }

func (shelf) Colors() ([]masterdb.Color, error) { return masterdb.DefaultColors, nil }

func (s shelf) Entries(id uint32) ([]masterdb.Entry, error) { return slices.Clone(s.entries[id]), nil }

func (s shelf) HistoryEntries(id uint32) ([]masterdb.Entry, error) {
	return slices.Clone(s.history[id]), nil
}

func (s shelf) Matches(id uint32) ([]uint32, error) { return s.matches[id], nil }

func (s shelf) Playlists() ([]masterdb.Playlist, error) { return s.playlists, nil }

const (
	bankSet     = 90
	bigRows     = 150
	entrySet    = 60
	folderSet   = 50
	historySet  = 80
	smartSet    = 70
	unknownItem = 404
)

func names(id uint32, name string) masterdb.Named { return masterdb.Named{ID: id, Name: name} }

func smallShelf() shelf {
	abba, moby, tencc, zed := names(11, "Abba"), names(12, "Moby"), names(13, "10cc"), names(14, "Zed")
	beta, dawn, dusk := names(21, "Beta"), names(22, "Dawn"), names(23, "Dusk")
	house, techno := names(31, "House"), names(32, "Techno")
	ours, yours := names(41, "Ours"), names(42, "Yours")
	am, c, dm, em, g := names(51, "Am"), names(52, "C"), names(53, "Dm"), names(54, "Em"), names(55, "G")
	return shelf{
		bankCues: map[uint32][]masterdb.BankCue{bankSet: {
			{Cue: masterdb.Cue{ContentID: 2, InMsec: 500, OutMsec: -1}, TrackNo: 1}, {Cue: masterdb.Cue{ContentID: 1, OutMsec: -1}, TrackNo: 2},
			{Cue: masterdb.Cue{ContentID: 4, OutMsec: -1}, TrackNo: 3}, {Cue: masterdb.Cue{ContentID: 1, InMsec: 900, OutMsec: 1000}, TrackNo: 4},
		}},
		banks: []masterdb.HotCueBank{
			{Attribute: masterdb.AttributeFolder, ID: 91, Name: "Gigs", Seq: 2}, {ID: bankSet, Name: "Drops", Seq: 1}, {ID: 92, Name: "NYE", ParentID: 91, Seq: 1},
		},
		categories: masterdb.DefaultCategories,
		entries: map[uint32][]masterdb.Entry{entrySet: {
			{ContentID: 9, TrackNo: 3}, {ContentID: 1, TrackNo: 1}, {ContentID: 2, TrackNo: 2}, {ContentID: unknownItem, TrackNo: 4}, {ContentID: 1, TrackNo: 5},
		}},
		fake: fake{tracks: []masterdb.Track{
			{Album: dawn, Artist: zed, BPM: 12800, BitRate: 320, CreatedAt: "5", FolderPath: "/m/f.mp3", Genre: house, ID: 1, Key: am, Label: yours, Length: 200, Rating: 3, ReleaseYear: 2019, Title: "Bravo", TrackNo: 2},
			{Album: beta, Artist: moby, BPM: 9000, BitRate: 1411, CreatedAt: "4", FileType: 5, FolderPath: "/m/e.flac", Genre: techno, ID: 2, Key: c, Label: ours, Length: 239, Rating: 5, ReleaseYear: 1999, Title: "alpha", TrackNo: 1},
			{Album: dawn, Artist: zed, BPM: 12749, BitRate: 320, CreatedAt: "3", FolderPath: "/m/D.mp3", Genre: house, ID: 3, Key: em, Label: yours, Length: 240, Rating: 1, ReleaseYear: 2010, Title: "Alpha", TrackNo: 1},
			{Artist: moby, BPM: 17400, BitRate: 128, CreatedAt: "8", FolderPath: "/z/c.mp3", Genre: techno, ID: 4, Key: am, Length: 59, Rating: 5, ReleaseYear: 1991, Title: "9 Lives"},
			{CreatedAt: "1", ID: 5, Title: "Élan"},
			{Album: beta, Artist: tencc, BPM: 12751, BitRate: 256, CreatedAt: "2", FolderPath: "/m/1.mp3", ID: 6, Key: dm, Length: 600, Title: "#1 Crush", TrackNo: 3},
			{Album: dusk, Artist: zed, BPM: 12000, BitRate: 320, CreatedAt: "6", FolderPath: "/m/b.mp3", Genre: house, ID: 9, Key: g, Length: 61, Rating: 2, Title: "Same", TrackNo: 1},
			{Album: beta, Artist: abba, BPM: 12000, BitRate: 320, CreatedAt: "7", FolderPath: "/m/a.mp3", Genre: house, ID: 10, Key: g, Length: 62, Rating: 2, Title: "Same", TrackNo: 2},
		}},
		histories: []masterdb.History{
			{Attribute: 1, ID: 81, Name: "2026"}, {ID: 82, Name: "HISTORY 2026-08-06", ParentID: 81}, {ID: historySet, Name: "HISTORY 2026-07-29", ParentID: 81},
		},
		history: map[uint32][]masterdb.Entry{historySet: {{ContentID: 4, TrackNo: 2}, {ContentID: 6, TrackNo: 1}}},
		playlists: []masterdb.Playlist{
			{Attribute: masterdb.AttributePlaylist, ID: entrySet, Name: "Set", ParentID: masterdb.RootID, Seq: 1},
			{Attribute: masterdb.AttributeSmart, ID: smartSet, Name: "Fast", ParentID: masterdb.RootID, Seq: 2, SmartList: `<NODE LogicalOperator="1"><CONDITION PropertyName="bpm" Operator="3" ValueLeft="125"/></NODE>`},
			{Attribute: masterdb.AttributeFolder, ID: folderSet, Name: "Gigs", ParentID: masterdb.RootID, Seq: 3},
			{Attribute: masterdb.AttributePlaylist, ID: 51, Name: "NYE", ParentID: folderSet, Seq: 1},
		},
	}
}

const (
	credited = 5
	house    = 31
	origin   = 71
	ours     = 41
	rex      = 61
	techno   = 32
	yours    = 42
)

// ! creditShelf has two artists and one unknown on two albums and one unknown, all with one genre, label, remixer and
// ! original artist, and a track that shares none of them.
func creditShelf() shelf {
	abba, zed, beta, dawn := names(11, "Abba"), names(14, "Zed"), names(21, "Beta"), names(22, "Dawn")
	day := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	}
	s := shelf{fake: fake{tracks: []masterdb.Track{
		{Album: beta, Artist: abba, BPM: 12000, BitRate: 320, ColorID: 2, DateCreated: day(2026, 7, 29), ID: 1, Length: 185, Rating: 3, ReleaseYear: 2019, Title: "C one", TrackNo: 2},
		{Album: dawn, Artist: abba, BPM: 12049, BitRate: 256, ColorID: 2, DateCreated: day(2026, 7, 5), ID: 2, Length: 239, Rating: 5, ReleaseYear: 2010, Title: "B two", TrackNo: 1},
		{Artist: abba, BPM: 12050, BitRate: 320, DateCreated: day(2026, 11, 29), ID: 3, Length: 240, Rating: 3, ReleaseYear: 2010, Title: "A three"},
		{Album: beta, Artist: zed, BPM: 11280, BitRate: 320, DateCreated: day(2025, 7, 29), ID: 4, Length: 59, ReleaseYear: 2009, Title: "D four", TrackNo: 1},
		{Album: beta, BPM: 12720, DateCreated: day(2025, 1, 1), ID: 5, Title: "E five", TrackNo: 3},
		{Album: dawn, Artist: zed, BPM: 12721, Genre: names(techno, "Techno"), ID: 6, Label: names(yours, "Yours"), Title: "F six", TrackNo: 4},
	}}, matches: map[uint32][]uint32{1: {6, 2, unknownItem}}}
	for i := range s.tracks[:credited] {
		t := &s.tracks[i]
		t.Genre, t.Label, t.OriginalArtist, t.Remixer = names(house, "House"), names(ours, "Ours"), names(origin, "Origin"), names(rex, "Rex")
	}
	return s
}

func numbered(kind string, i int) string { return fmt.Sprintf("%s %03d", kind, i) }

func bigShelf() shelf {
	s := shelf{
		categories: masterdb.DefaultCategories, entries: map[uint32][]masterdb.Entry{}, history: map[uint32][]masterdb.Entry{},
		playlists: []masterdb.Playlist{
			{Attribute: masterdb.AttributeFolder, ID: folderSet, Name: "Folder", ParentID: masterdb.RootID, Seq: bigRows + 2},
			{Attribute: masterdb.AttributeSmart, ID: smartSet, Name: "Smart", ParentID: folderSet, Seq: 1, SmartList: `<NODE LogicalOperator="1"><CONDITION PropertyName="fileName" Operator="2" ValueLeft=""/></NODE>`},
		},
	}
	for i := bigRows; i >= 1; i-- {
		id := uint32(i)
		s.tracks = append(s.tracks, masterdb.Track{
			Album: names(2000+id, numbered("Album", i)), Artist: names(1000+id, numbered("Artist", i)), BPM: i * 100, BitRate: i,
			CreatedAt: numbered("", i), FolderPath: "/m/" + numbered("File", i), Genre: names(3000+id, numbered("Genre", i)), ID: id,
			Key: names(1, keyNames[(i-1)%24+1]), Label: names(4000+id, numbered("Label", i)), Length: i * 60, OriginalArtist: names(origin, "Origin"), ReleaseYear: i * 10, Remixer: names(6000+id, numbered("Remixer", i)), Title: numbered("Track", i), TrackNo: i,
		})
		entry := masterdb.Entry{ContentID: id, TrackNo: i}
		s.entries[entrySet], s.history[historySet] = append(s.entries[entrySet], entry), append(s.history[historySet], entry)
		s.playlists = append(s.playlists, masterdb.Playlist{Attribute: masterdb.AttributePlaylist, ID: 5000 + id, Name: numbered("Playlist", i), ParentID: masterdb.RootID, Seq: i})
	}
	return s
}

func dialShelf(t *testing.T, s shelf) *dbserver.Client {
	t.Helper()
	l := &Library{Source: s}
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
	var listeners [2]net.Listener
	for i := range listeners {
		var err error
		if listeners[i], err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&dbserver.Server{Device: 0x11, Handler: l}).Serve(ctx, listeners[0], listeners[1]) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	c, err := dbserver.DialQuery("127.0.0.1", listeners[0].Addr().(*net.TCPAddr).Port, 1, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func searchFor(text string) dbserver.Message {
	return dbserver.Message{Args: []dbserver.Field{dbserver.Number(mainMenu), dbserver.Number(0), dbserver.Number(uint32(2 * (len(text) + 1))), dbserver.String(text), dbserver.Number(0)}, Type: 0x1300}
}

func ask(typ uint16, args ...uint32) dbserver.Message {
	m := dbserver.Message{Args: []dbserver.Field{dbserver.Number(mainMenu)}, Type: typ}
	for _, a := range args {
		m.Args = append(m.Args, dbserver.Number(a))
	}
	return m
}

var mainMenu = dbserver.Rmst(1, 1, 4, 1)

func openMenu(t *testing.T, c *dbserver.Client, req dbserver.Message) uint32 {
	t.Helper()
	r, err := c.Request(req.Type, req.Args...)
	if err != nil {
		t.Fatal(err)
	}
	if r[0].Type != dbserver.TypeAvailable || r[0].Arg(0) != uint32(req.Type) {
		t.Fatalf("request %#x answered with %+v", req.Type, r[0])
	}
	return r[0].Arg(1)
}

func page(t *testing.T, c *dbserver.Client, offset, limit, total uint32) []dbserver.Message {
	t.Helper()
	msgs, err := c.Page(mainMenu, offset, limit, total)
	if err != nil {
		t.Fatal(err)
	}
	last := len(msgs) - 1
	if last < 1 || msgs[0].Type != dbserver.TypeHeader || msgs[last].Type != dbserver.TypeFooter {
		t.Fatalf("page at %d has no header and footer: %+v", offset, msgs)
	}
	if msgs[0].Arg(1) != offset {
		t.Fatalf("page at %d says it starts at %d", offset, msgs[0].Arg(1))
	}
	return msgs[1:last]
}

func text(m dbserver.Message) string {
	return cmp.Or(m.Args[3].String, strconv.FormatUint(uint64(m.Arg(1)), 10))
}

func texts(items []dbserver.Message) []string {
	out := make([]string, len(items))
	for i, m := range items {
		out[i] = text(m)
	}
	return out
}

func ids(items []dbserver.Message) []uint32 {
	out := make([]uint32, len(items))
	for i, m := range items {
		out[i] = m.Arg(1)
	}
	return out
}

func TestMenus(t *testing.T) {
	const all = "￺ALL￻"
	small, big, credits := dialShelf(t, smallShelf()), dialShelf(t, bigShelf()), dialShelf(t, creditShelf())
	listed := map[uint16]bool{}
	list := func(t *testing.T, c *dbserver.Client, req dbserver.Message) []dbserver.Message {
		t.Helper()
		listed[req.Type] = true
		total := openMenu(t, c, req)
		items := page(t, c, 0, total, total)
		if len(items) != int(total) {
			t.Fatalf("%d rows, said %d", len(items), total)
		}
		return items
	}

	t.Run("Category", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  dbserver.Message
			want []string
		}{
			{name: "album", req: ask(0x1003, 0), want: []string{"Beta", "Dawn", "Dusk"}},
			{name: "album-tracks", req: ask(0x1103, 0, 21), want: []string{"alpha", "Same", "#1 Crush"}},
			{name: "artist", req: ask(0x1002, 0), want: []string{"Abba", "Moby", "Zed", "10cc"}},
			{name: "artist-albums", req: ask(0x1102, 0, 14), want: []string{all, "Dawn", "Dusk"}},
			{name: "artist-albums-and-unknown", req: ask(0x1102, 0, 12), want: []string{all, "Unknown", "Beta"}},
			{name: "artist-all-tracks", req: ask(0x1202, 0, 14, every), want: []string{"Alpha", "Bravo", "Same"}},
			{name: "artist-album-tracks", req: ask(0x1202, 0, 14, 22), want: []string{"Alpha", "Bravo"}},
			{name: "artist-unknown-album-tracks", req: ask(0x1202, 0, 12, 0), want: []string{"9 Lives"}},
			{name: "bitrate", req: ask(0x1011, 0), want: []string{"1411", "320", "256", "128", "0"}},
			{name: "bpm", req: ask(0x1006, 0), want: []string{"0", "9000", "12000", "12700", "12800", "17400"}},
			{name: "color", req: ask(0x100d, 0), want: []string{"Pink", "Red", "Orange", "Yellow", "Green", "Aqua", "Blue", "Purple"}},
			{name: "file-name", req: ask(0x1013, 0), want: []string{"a.mp3", "b.mp3", "c.mp3", "D.mp3", "e.flac", "f.mp3", "1.mp3"}},
			{name: "folder", req: ask(0x1105, 0, folderSet, 1), want: []string{"NYE"}},
			{name: "genre", req: ask(0x1001, 0), want: []string{"House", "Techno"}},
			{name: "genre-artists", req: ask(0x1101, 0, 31), want: []string{all, "Abba", "Zed"}},
			{name: "history", req: ask(0x1012, 0), want: []string{"HISTORY 2026-08-06", "HISTORY 2026-07-29"}},
			{name: "history-tracks", req: ask(0x1112, 0, historySet), want: []string{"#1 Crush", "9 Lives"}},
			{name: "hot-cue-banks", req: ask(0x2001, 0, 1, 0), want: []string{"Gigs", "Drops"}},
			{name: "hot-cue-bank-folder", req: ask(0x2001, 91, 1, 0), want: []string{"NYE"}},
			{name: "hot-cue-bank-tracks", req: ask(0x2001, bankSet, 0, 8), want: []string{"alpha", "Bravo", "9 Lives", "Bravo"}},
			{name: "hot-cue-bank-tracks-at-least-3", req: ask(0x2001, bankSet, 0, 0), want: []string{"alpha", "Bravo", "9 Lives"}},
			{name: "key", req: ask(0x1014, 0), want: []string{"Dm", "Am", "C", "Em", "G"}},
			{name: "key-distances", req: ask(0x1114, 0, 15), want: []string{"Am", "Am, C", "Am, C, Dm, Em"}},
			{name: "key-distances-no-key", req: ask(0x1114, 0, 0), want: []string{}},
			{name: "key-tracks", req: ask(0x1214, 0, 15, 0), want: []string{"Bravo", "9 Lives"}},
			{name: "key-tracks-relative", req: ask(0x1214, 0, 15, 1), want: []string{"alpha", "Bravo", "9 Lives"}},
			{name: "key-tracks-fifths", req: ask(0x1214, 0, 15, 2), want: []string{"Alpha", "alpha", "Bravo", "9 Lives", "#1 Crush"}},
			{name: "label", req: ask(0x100a, 0), want: []string{"Ours", "Yours"}},
			{name: "playlist-missing", req: ask(0x1105, 0, unknownItem, 0), want: []string{}},
			{name: "playlist-smart", req: ask(0x1105, 0, smartSet, 0), want: []string{"#1 Crush", "Alpha", "Bravo", "9 Lives"}},
			{name: "playlist-tracks", req: ask(0x1105, 0, entrySet, 0), want: []string{"Bravo", "alpha", "Same", "Bravo"}},
			{name: "playlists-folders-first", req: ask(0x1105, 0, 0, 1), want: []string{"Gigs", "Set", "Fast"}},
			{name: "rating", req: ask(0x1007, 0), want: []string{"0", "1", "2", "3", "5"}},
			{name: "root", req: ask(0x1000, 0, 0xffffff), want: []string{"￺ARTIST￻", "￺ALBUM￻", "￺TRACK￻", "￺KEY￻", "￺PLAYLIST￻", "￺HISTORY￻", "￺SEARCH￻", "￺MATCHING￻"}},
			{name: "search", req: searchFor("A"), want: []string{"Abba", "Beta", "Dawn", "Bravo", "alpha", "Alpha", "Élan", "Same", "Same"}},
			{name: "search-nothing", req: searchFor("ZZZZ"), want: []string{}},
			{name: "sort", req: ask(0x1400, 0, 0), want: []string{"￺DEFAULT￻", "￺ALPHABET￻", "￺ARTIST￻", "￺ALBUM￻", "￺BPM￻", "￺RATING￻", "￺KEY￻"}},
			{name: "time", req: ask(0x1010, 0), want: []string{"10", "4", "3", "1", "0"}},
			{name: "track", req: ask(0x1004, 0), want: []string{"Alpha", "alpha", "Bravo", "Same", "Same", "9 Lives", "#1 Crush", "Élan"}},
			{name: "year", req: ask(0x1008, 0), want: []string{"2010", "1990"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := texts(list(t, small, tc.req)); !slices.Equal(got, tc.want) {
					t.Fatalf("rows\n got %q\nwant %q", got, tc.want)
				}
			})
		}
	})

	t.Run("Within", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  dbserver.Message
			want []string
		}{
			{name: "bitrate-tracks", req: ask(0x1111, 0, 320), want: []string{"A three", "C one", "D four"}},
			{name: "bpm-ranges", req: ask(0x1106, 0, 12000), want: []string{"0", "1", "2", "3", "4", "5", "6"}},
			{name: "bpm-tracks", req: ask(0x1206, 0, 12000, 0), want: []string{"B two", "C one"}},
			{name: "bpm-tracks-within-6", req: ask(0x1206, 0, 12000, 6), want: []string{"A three", "B two", "C one", "D four", "E five"}},
			{name: "color-tracks", req: ask(0x110d, 0, 2), want: []string{"B two", "C one"}},
			{name: "date-days", req: ask(0x1908, 0, 2026, 7), want: []string{all, "5", "29"}},
			{name: "date-days-every-month", req: ask(0x1908, 0, 2026, every), want: []string{all}},
			{name: "date-months", req: ask(0x1808, 0, 2026), want: []string{all, "7", "11"}},
			{name: "date-months-empty-year", req: ask(0x1808, 0, 1999), want: []string{all}},
			{name: "date-tracks", req: ask(0x1a08, 0, 2026, 7, 29), want: []string{"C one"}},
			{name: "date-tracks-every-day", req: ask(0x1a08, 0, 2026, 7, every), want: []string{"B two", "C one"}},
			{name: "date-tracks-every-month", req: ask(0x1a08, 0, 2026, every, 29), want: []string{"A three", "B two", "C one"}},
			{name: "date-years", req: ask(0x1708, 0), want: []string{"2026", "2025"}},
			{name: "genre-albums", req: ask(0x1201, 0, house, 11), want: []string{all, "Unknown", "Beta", "Dawn"}},
			{name: "genre-albums-every-artist", req: ask(0x1201, 0, house, every), want: []string{all, "Unknown", "Beta", "Dawn"}},
			{name: "genre-albums-unknown-artist", req: ask(0x1201, 0, house, 0), want: []string{"Beta"}},
			{name: "genre-artists", req: ask(0x1101, 0, house), want: []string{all, "Unknown", "Abba", "Zed"}},
			{name: "genre-artists-every-genre", req: ask(0x1101, 0, every), want: []string{}},
			{name: "genre-artists-no-genre", req: ask(0x1101, 0, 0), want: []string{}},
			{name: "genre-artists-one", req: ask(0x1101, 0, techno), want: []string{"Zed"}},
			{name: "genre-tracks", req: ask(0x1301, 0, house, every, every), want: []string{"A three", "B two", "C one", "D four", "E five"}},
			{name: "genre-tracks-album", req: ask(0x1301, 0, house, every, 21), want: []string{"C one", "D four", "E five"}},
			{name: "genre-tracks-artist", req: ask(0x1301, 0, house, 11, every), want: []string{"A three", "B two", "C one"}},
			{name: "genre-tracks-artist-album", req: ask(0x1301, 0, house, 11, 21), want: []string{"C one"}},
			{name: "genre-tracks-unknown", req: ask(0x1301, 0, house, 11, 0), want: []string{"A three"}},
			{name: "label-albums", req: ask(0x120a, 0, ours, 14), want: []string{"Beta"}},
			{name: "label-artists", req: ask(0x110a, 0, ours), want: []string{all, "Unknown", "Abba", "Zed"}},
			{name: "label-tracks", req: ask(0x130a, 0, ours, every, 21), want: []string{"C one", "D four", "E five"}},
			{name: "matching", req: ask(0x1017, 0, 1), want: []string{"B two", "F six"}},
			{name: "matching-none", req: ask(0x1017, 0, 2), want: []string{}},
			{name: "original-artist", req: ask(0x1302, 0), want: []string{"Origin"}},
			{name: "original-artist-albums", req: ask(0x1402, 0, origin), want: []string{all, "Unknown", "Beta", "Dawn"}},
			{name: "original-artist-tracks", req: ask(0x1502, 0, origin, 21), want: []string{"D four", "C one", "E five"}},
			{name: "rating-tracks", req: ask(0x1107, 0, 3), want: []string{"A three", "C one"}},
			{name: "remixer", req: ask(0x1602, 0), want: []string{"Rex"}},
			{name: "remixer-albums", req: ask(0x1702, 0, rex), want: []string{all, "Unknown", "Beta", "Dawn"}},
			{name: "remixer-tracks", req: ask(0x1802, 0, rex, every), want: []string{"A three", "B two", "C one", "D four", "E five"}},
			{name: "time-tracks", req: ask(0x1110, 0, 3), want: []string{"B two", "C one"}},
			{name: "year-tracks", req: ask(0x1208, 0, 2010, 2019), want: []string{"C one"}},
			{name: "year-tracks-every-year", req: ask(0x1208, 0, 2010, every), want: []string{"A three", "B two", "C one"}},
			{name: "years", req: ask(0x1108, 0, 2010), want: []string{all, "2019", "2010"}},
			{name: "years-one", req: ask(0x1108, 0, 2000), want: []string{"2009"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := texts(list(t, credits, tc.req)); !slices.Equal(got, tc.want) {
					t.Fatalf("rows\n got %q\nwant %q", got, tc.want)
				}
			})
		}
	})

	t.Run("Sort", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			playlist []uint32
			smart    []uint32
			sort     uint32
			tracks   []uint32
		}{
			{name: "default", playlist: []uint32{1, 2, 9, 1}, smart: []uint32{6, 3, 1, 4}, sort: 0, tracks: []uint32{3, 2, 1, 9, 10, 4, 6, 5}},
			{name: "alphabet", playlist: []uint32{2, 1, 1, 9}, smart: []uint32{3, 1, 4, 6}, sort: 1, tracks: []uint32{2, 3, 1, 10, 9, 4, 6, 5}},
			{name: "artist", playlist: []uint32{2, 1, 1, 9}, smart: []uint32{4, 3, 1, 6}, sort: sortArtist, tracks: []uint32{5, 10, 2, 4, 3, 1, 9, 6}},
			{name: "album", playlist: []uint32{2, 1, 1, 9}, smart: []uint32{4, 6, 3, 1}, sort: sortAlbum, tracks: []uint32{4, 5, 2, 10, 6, 3, 1, 9}},
			{name: "bpm", playlist: []uint32{2, 9, 1, 1}, smart: []uint32{3, 6, 1, 4}, sort: sortBPM, tracks: []uint32{5, 2, 10, 9, 3, 6, 1, 4}},
			{name: "rating", playlist: []uint32{2, 1, 1, 9}, smart: []uint32{4, 1, 3, 6}, sort: sortRating, tracks: []uint32{2, 4, 1, 10, 9, 3, 6, 5}},
			{name: "key", playlist: []uint32{1, 1, 2, 9}, smart: []uint32{6, 1, 4, 3}, sort: sortKey, tracks: []uint32{5, 6, 1, 4, 2, 3, 10, 9}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				for _, menu := range []struct {
					name string
					req  dbserver.Message
					want []uint32
				}{
					{name: "tracks", req: ask(0x1004, tc.sort), want: tc.tracks},
					{name: "playlist", req: ask(0x1105, tc.sort, entrySet, 0), want: tc.playlist},
					{name: "smart playlist", req: ask(0x1105, tc.sort, smartSet, 0), want: tc.smart},
				} {
					if got := ids(list(t, small, menu.req)); !slices.Equal(got, menu.want) {
						t.Errorf("%s\n got %v\nwant %v", menu.name, got, menu.want)
					}
				}
			})
		}
	})

	t.Run("Column", func(t *testing.T) {
		row := func(it dbserver.Item) string { return fmt.Sprint(it.Message(0).Args) }
		bravo := dbserver.Item{Artwork: 1, Flags: sortedFlag, ID: 1, Label: "Bravo", Label3: "Am", Number2: 15, Number3: 51, Number4: 12800, Type: itemTitle, Unknown: 0x100}
		with := func(it dbserver.Item, change func(*dbserver.Item)) dbserver.Item { change(&it); return it }
		for _, tc := range []struct {
			name string
			req  dbserver.Message
			row  int
			want dbserver.Item
		}{
			{name: "album", req: ask(0x1003, 0), want: dbserver.Item{Artwork: 21, ID: 21, Label: "Beta", Type: 0x02}},
			{name: "album-track", req: ask(0x1103, 0, 22), row: 1, want: with(bravo, func(it *dbserver.Item) { it.Position = 2 })},
			{name: "album-all", req: ask(0x1102, 0, 12), want: dbserver.Item{ID: every, Label: "￺ALL￻", Type: 0xa0}},
			{name: "album-unknown", req: ask(0x1102, 0, 12), row: 1, want: dbserver.Item{Label: "Unknown", Type: 0x02}},
			{name: "artist", req: ask(0x1002, 0), row: 1, want: dbserver.Item{ID: 12, Label: "Moby", Type: 0x07}},
			{name: "bitrate", req: ask(0x1011, 0), want: dbserver.Item{ID: 1411, Type: 0x10}},
			{name: "bpm", req: ask(0x1006, 0), row: 3, want: dbserver.Item{ID: 12700, Type: 0x0d}},
			{name: "color", req: ask(0x100d, 0), row: 2, want: dbserver.Item{ID: 3, Label: "Orange", Type: 0x16}},
			{name: "file-name", req: ask(0x1013, 0), row: 5, want: with(bravo, func(it *dbserver.Item) { it.Flags, it.Label = 0, "f.mp3" })},
			{name: "folder", req: ask(0x1105, 0, 0, 1), want: dbserver.Item{ID: folderSet, Label: "Gigs", Position: 3, Type: 0x01}},
			{name: "genre", req: ask(0x1001, 0), want: dbserver.Item{ID: 31, Label: "House", Type: 0x06}},
			{name: "history", req: ask(0x1012, 0), want: dbserver.Item{ID: 82, Label: "HISTORY 2026-08-06", Type: 0x24}},
			{name: "hot-cue-bank", req: ask(0x2001, 0, 1, 0), row: 1, want: dbserver.Item{ID: bankSet, Label: "Drops", Label2: "b", Position: 1, Type: 0x2b}},
			{name: "hot-cue-bank-folder", req: ask(0x2001, 0, 1, 0), want: dbserver.Item{ID: 91, Label: "Gigs", Label2: "a", Position: 2, Type: 0x2b}},
			{name: "hot-cue-bank-track", req: ask(0x2001, bankSet, 0, 8), row: 1, want: with(bravo, func(it *dbserver.Item) {
				it.Flags, it.Label2, it.Number, it.Position, it.Type = 0, "Zed", 14, 2, 0x704
			})},
			{name: "history-track", req: ask(0x1112, 0, historySet), row: 1, want: dbserver.Item{Artwork: 4, Flags: sortedFlag, ID: 4, Label: "9 Lives", Label3: "Am", Number2: 15, Number3: 51, Number4: 17400, Position: 2, Type: itemTitle, Unknown: 0x100}},
			{name: "key", req: ask(0x1014, 0), row: 1, want: dbserver.Item{ID: 15, Label: "Am", Type: 0x0f}},
			{name: "key-distance", req: ask(0x1114, 0, 15), row: 1, want: dbserver.Item{ID: 15, Label: "Am, C", Number: 1, Type: 0x0f}},
			{name: "label", req: ask(0x100a, 0), row: 1, want: dbserver.Item{ID: 42, Label: "Yours", Type: 0x0e}},
			{name: "playlist", req: ask(0x1105, 0, 0, 1), row: 1, want: dbserver.Item{ID: entrySet, Label: "Set", Position: 1, Type: 0x08}},
			{name: "playlist-track-keeps-position", req: ask(0x1105, sortBPM, entrySet, 0), row: 3, want: with(bravo, func(it *dbserver.Item) { it.Position = 5 })},
			{name: "rating", req: ask(0x1007, 0), row: 4, want: dbserver.Item{ID: 5, Type: 0x0a}},
			{name: "root", req: ask(0x1000, 0, 0xffffff), row: 4, want: dbserver.Item{ID: 5, Label: "￺PLAYLIST￻", Type: 0x84}},
			{name: "sort", req: ask(0x1400, 0, 0), row: 4, want: dbserver.Item{ID: 4, Label: "￺BPM￻", Type: 0x85}},
			{name: "time", req: ask(0x1010, 0), row: 2, want: dbserver.Item{ID: 3, Type: 0x0b}},
			{name: "track", req: ask(0x1004, 0), row: 2, want: with(bravo, func(it *dbserver.Item) { it.Flags = 0 })},
			{name: "track-lossless", req: ask(0x1004, 0), row: 1, want: dbserver.Item{Artwork: 2, ID: 2, Label: "alpha", Label3: "C", Number2: 16, Number3: 52, Number4: 9000, Type: itemTitle, Unknown: 0x101}},
			{name: "track-sorted", req: ask(0x1004, sortBPM), row: 6, want: bravo},
			{name: "track-untagged", req: ask(0x1004, 0), row: 7, want: dbserver.Item{Artwork: 5, ID: 5, Label: "Élan", Type: itemTitle, Unknown: 0x100}},
			{name: "year", req: ask(0x1008, 0), want: dbserver.Item{ID: 2010, Type: 0x11}},
			{name: "year-of-decade", req: ask(0x1108, 0, 1990), row: 1, want: dbserver.Item{ID: 1999, Type: 0x11}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got, want := fmt.Sprint(list(t, small, tc.req)[tc.row].Args), row(tc.want); got != want {
					t.Fatalf("row %d\n got %s\nwant %s", tc.row, got, want)
				}
			})
		}
	})

	t.Run("Numbered", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  dbserver.Message
			want []uint32
		}{
			{name: "artist-album", req: ask(0x1202, 0, 11, 21), want: []uint32{2}},
			{name: "artist-every-album", req: ask(0x1202, 0, 11, every), want: []uint32{0, 0, 0}},
			{name: "genre-artist-every-album", req: ask(0x1301, 0, house, 11, every), want: []uint32{0, 1, 2}},
			{name: "genre-every-artist", req: ask(0x1301, 0, house, every, 21), want: []uint32{0, 0, 0}},
			{name: "sorted-by-bpm", req: ask(0x1103, sortBPM, 21), want: []uint32{1, 2, 3}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var got []uint32
				for _, m := range list(t, credits, tc.req) {
					got = append(got, m.Arg(9))
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("track numbers %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("Offset", func(t *testing.T) {
		for _, tc := range []struct {
			id   uint32
			menu dbserver.Message
			name string
			want uint32
		}{
			{id: 1014, menu: ask(0x1002, 0), name: "listed", want: 13},
			{id: 1014, menu: searchFor("ZZZZ"), name: "listed-before-an-empty-search", want: 0xffffffff},
			{id: unknownItem, menu: ask(0x1002, 0), name: "missing", want: 0xffffffff},
		} {
			t.Run(tc.name, func(t *testing.T) {
				openMenu(t, big, ask(0x1002, 0))
				openMenu(t, big, tc.menu)
				other := ask(0x1003, 0)
				other.Args[0] = dbserver.Number(dbserver.Rmst(1, 2, 4, 1))
				openMenu(t, big, other)
				if got := openMenu(t, big, ask(dbserver.TypeOffset, tc.id, 0, 1)); got != tc.want {
					t.Fatalf("row %d, want %d", got, tc.want)
				}
			})
		}
	})

	t.Run("Detail", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  dbserver.Message
			want []string
		}{
			{name: "metadata", req: ask(0x2002, 1), want: []string{
				"4 1 Bravo", "7 14 Zed", "2 22 Dawn", "b 200 ", "d 12800 ", "f 51 Am", "a 3 ", "13 0 ", "6 31 House",
				"2e 1 ", "23 1 ", "10 320 ", "11 2019 ", "e 42 Yours", "28 0 ", "29 0 ",
			}},
			{name: "track-info", req: ask(0x2102, 1), want: []string{"4 1 ", "b 200 ", "d 12800 ", "23 1 ", "0 1 /m/f.mp3", "2f 1 ", "f 51 Am"}},
			{name: "metadata-missing", req: ask(0x2002, unknownItem), want: []string{}},
			{name: "track-info-missing", req: ask(0x2102, unknownItem), want: []string{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := []string{}
				for _, m := range list(t, small, tc.req) {
					got = append(got, fmt.Sprintf("%x %d %s", m.Arg(6), m.Arg(1), m.Args[3].String))
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("columns\n got %q\nwant %q", got, tc.want)
				}
			})
		}
	})

	t.Run("Page", func(t *testing.T) {
		rising := func(kind string) func(int) string { return func(i int) string { return numbered(kind, i+1) } }
		number := func(at func(int) int) func(int) string { return func(i int) string { return strconv.Itoa(at(i)) } }
		falling := func(step int) func(int) string { return number(func(i int) int { return (bigRows - i) * step }) }
		for _, tc := range []struct {
			name  string
			req   dbserver.Message
			total int
			want  func(int) string
		}{
			{name: "album", req: ask(0x1003, 0), total: bigRows, want: rising("Album")},
			{name: "artist", req: ask(0x1002, 0), total: bigRows, want: rising("Artist")},
			{name: "bitrate", req: ask(0x1011, 0), total: bigRows, want: falling(1)},
			{name: "bpm", req: ask(0x1006, 0), total: bigRows, want: number(func(i int) int { return (i + 1) * 100 })},
			{name: "file-name", req: ask(0x1013, 0), total: bigRows, want: rising("File")},
			{name: "genre", req: ask(0x1001, 0), total: bigRows, want: rising("Genre")},
			{name: "history-tracks", req: ask(0x1112, 0, historySet), total: bigRows, want: rising("Track")},
			{name: "key", req: ask(0x1014, 0), total: 24, want: func(i int) string { return keyNames[i+1] }},
			{name: "label", req: ask(0x100a, 0), total: bigRows, want: rising("Label")},
			{name: "original-artist-albums", req: ask(0x1402, 0, origin), total: bigRows + 1, want: func(i int) string {
				if i == 0 {
					return all
				}
				return numbered("Album", i)
			}},
			{name: "original-artist-tracks", req: ask(0x1502, 0, origin, every), total: bigRows, want: rising("Track")},
			{name: "rating-tracks", req: ask(0x1107, 0, 0), total: bigRows, want: rising("Track")},
			{name: "remixer", req: ask(0x1602, 0), total: bigRows, want: rising("Remixer")},
			{name: "playlist-smart", req: ask(0x1105, 0, smartSet, 0), total: bigRows, want: rising("Track")},
			{name: "playlist-tracks", req: ask(0x1105, 0, entrySet, 0), total: bigRows, want: rising("Track")},
			{name: "playlist-tracks-by-bpm", req: ask(0x1105, sortBPM, entrySet, 0), total: bigRows, want: rising("Track")},
			{name: "playlists", req: ask(0x1105, 0, 0, 1), total: bigRows + 1, want: func(i int) string {
				if i == 0 {
					return "Folder"
				}
				return numbered("Playlist", i)
			}},
			{name: "search", req: searchFor("TRACK"), total: bigRows, want: rising("Track")},
			{name: "time", req: ask(0x1010, 0), total: bigRows, want: falling(1)},
			{name: "track", req: ask(0x1004, 0), total: bigRows, want: rising("Track")},
			{name: "track-by-artist", req: ask(0x1004, sortArtist), total: bigRows, want: rising("Track")},
			{name: "year", req: ask(0x1008, 0), total: bigRows, want: falling(10)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				total := openMenu(t, big, tc.req)
				if int(total) != tc.total {
					t.Fatalf("%d rows, want %d", total, tc.total)
				}
				for _, limit := range []uint32{1, 7, 16, 25, 64, total, total + 10} {
					for offset := uint32(0); offset < total; offset += limit {
						got := texts(page(t, big, offset, limit, total))
						if want := min(limit, total-offset); len(got) != int(want) {
							t.Fatalf("%d rows at %d, want %d", len(got), offset, want)
						}
						for i, s := range got {
							if want := tc.want(int(offset) + i); s != want {
								t.Fatalf("row %d in pages of %d is %q, want %q", int(offset)+i, limit, s, want)
							}
						}
					}
				}
			})
		}
	})

	t.Run("Scroll", func(t *testing.T) {
		for _, tc := range []struct {
			limit  uint32
			name   string
			offset uint32
			want   []string
		}{
			{limit: 2, name: "end", offset: bigRows - 1, want: []string{"Artist 150"}},
			{limit: 2, name: "jump-back", offset: 4, want: []string{"Artist 005", "Artist 006"}},
			{limit: 0, name: "no-rows", offset: 4, want: []string{}},
			{limit: 2, name: "past-end", offset: bigRows, want: []string{}},
			{limit: 2, name: "far-past-end", offset: 0xffffffff, want: []string{}},
			{limit: 0xffffffff, name: "whole-list", offset: bigRows - 2, want: []string{"Artist 149", "Artist 150"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				total := openMenu(t, big, ask(0x1002, 0))
				page(t, big, 100, 16, total)
				if got := texts(page(t, big, tc.offset, tc.limit, total)); !slices.Equal(got, tc.want) {
					t.Fatalf("rows %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("BankCues", func(t *testing.T) {
		for _, tc := range []struct {
			bank   uint32
			name   string
			slots  []byte
			status uint32
		}{
			{bank: bankSet, name: "cues", slots: []byte{1, 2, 3, 4}},
			{bank: unknownItem, name: "none", status: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := ask(0x2301, tc.bank, 8)
				msgs, err := small.Request(req.Type, req.Args...)
				if err != nil {
					t.Fatal(err)
				}
				r := msgs[0]
				if r.Type != 0x4e02 || r.Arg(1) != tc.status || r.Arg(4) != uint32(len(tc.slots)) {
					t.Fatalf("answered with %+v", r)
				}
				var slots []byte
				for b := r.Args[3].Blob; len(b) > 0; b = b[binary.LittleEndian.Uint32(b):] {
					slots = append(slots, b[4])
				}
				if !bytes.Equal(slots, tc.slots) {
					t.Fatalf("slots %v, want %v", slots, tc.slots)
				}
			})
		}
	})

	t.Run("Covered", func(t *testing.T) {
		if len(listed) == 0 {
			t.Skip("runs after the other groups")
		}
		for typ := range menus {
			if !listed[typ] {
				t.Errorf("no case lists menu %#x", typ)
			}
		}
	})
}
