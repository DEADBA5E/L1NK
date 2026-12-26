package library

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
)

type fake struct {
	artists []masterdb.Named
	entries []masterdb.Entry
	tracks  []masterdb.Track
}

func (f fake) All(table string) ([]masterdb.Named, error) {
	if table == "djmdArtist" {
		return f.artists, nil
	}
	return nil, nil
}

func (fake) Categories() ([]masterdb.Category, error) { return masterdb.DefaultCategories, nil }

func (fake) Colors() ([]masterdb.Color, error) { return nil, nil }

func (fake) AllCues(uint32) ([]masterdb.Cue, error) { return nil, nil }

func (f fake) Entries(uint32) ([]masterdb.Entry, error) { return f.entries, nil }

func (fake) Histories() ([]masterdb.History, error) { return nil, nil }

func (fake) HistoryEntries(uint32) ([]masterdb.Entry, error) { return nil, nil }

func (fake) ImagePath(string, uint32) (string, error) { return "", nil }

func (fake) Playlists() ([]masterdb.Playlist, error) { return nil, nil }

func (f fake) Tracks() ([]masterdb.Track, error) { return f.tracks, nil }

func TestRules(t *testing.T) {
	t.Run("Collation", func(t *testing.T) {
		for _, tc := range []struct {
			a, b string
			name string
			want int
		}{
			{a: "Above & Beyond", b: "Ace", name: "letters", want: -1},
			{a: "Alvvays", b: "Al B. Sure!", name: "space-after-letters", want: -1},
			{a: "Zongamin", b: "1Night Only", name: "digits-after-letters", want: -1},
			{a: "1Night Only", b: "10cc", name: "letter-before-digit", want: -1},
			{a: "Kurt Vile", b: "Kölsch", name: "accent-after-ascii", want: -1},
			{a: "RÜFÜS DU SOL", b: "Róisín Murphy", name: "accents-by-code-point", want: -1},
			{a: "St. Vincent", b: "Stèv", name: "punctuation-before-accent", want: -1},
			{a: "808 State", b: "付思超", name: "cjk-last", want: -1},
			{a: "ace", b: "ACE", name: "case", want: 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := compareNames(tc.a, tc.b); got != tc.want {
					t.Fatalf("compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
				}
			})
		}
	})
	t.Run("Neighbors", func(t *testing.T) {
		for _, tc := range []struct {
			code, distance uint32
			name           string
			want           []uint32
		}{
			{code: 1, distance: 0, name: "abm-0", want: []uint32{1}},
			{code: 1, distance: 1, name: "abm-1", want: []uint32{1, 2}},
			{code: 1, distance: 2, name: "abm-2", want: []uint32{1, 2, 23, 3}},
			{code: 2, distance: 2, name: "b-2", want: []uint32{2, 1, 24, 4}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := neighbors(tc.code, tc.distance); !slices.Equal(got, tc.want) {
					t.Fatalf("neighbors = %v, want %v", got, tc.want)
				}
			})
		}
	})
	t.Run("Smart", func(t *testing.T) {
		track := masterdb.Track{BPM: 12400, FolderPath: "/music/one.mp3", Title: "Night Drive"}
		for _, tc := range []struct {
			list string
			name string
			want bool
		}{
			{list: `<NODE LogicalOperator="1"><CONDITION PropertyName="fileName" Operator="2" ValueLeft=""/></NODE>`, name: "all", want: true},
			{list: `<NODE LogicalOperator="1"><CONDITION PropertyName="name" Operator="8" ValueLeft="drive"/></NODE>`, name: "contains", want: true},
			{list: `<NODE LogicalOperator="1"><CONDITION PropertyName="bpm" Operator="5" ValueLeft="12000" ValueRight="12500"/></NODE>`, name: "range", want: true},
			{list: `<NODE LogicalOperator="1"><CONDITION PropertyName="name" Operator="8" ValueLeft="drive"/><CONDITION PropertyName="bpm" Operator="3" ValueLeft="13000"/></NODE>`, name: "and", want: false},
			{list: `<NODE LogicalOperator="2"><CONDITION PropertyName="name" Operator="1" ValueLeft="x"/><CONDITION PropertyName="bpm" Operator="4" ValueLeft="13000"/></NODE>`, name: "or", want: true},
			{list: `<NODE LogicalOperator="1"><CONDITION PropertyName="myTag" Operator="1" ValueLeft="1"/></NODE>`, name: "unknown", want: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				node, err := parseSmart(tc.list)
				if err != nil {
					t.Fatal(err)
				}
				if got := node.match(track); got != tc.want {
					t.Fatalf("match = %v, want %v", got, tc.want)
				}
			})
		}
	})
	t.Run("CueColor", func(t *testing.T) {
		for _, tc := range []struct {
			cue     masterdb.Cue
			details int
			name    string
			want    byte
		}{
			{cue: masterdb.Cue{Color: -1, OutMsec: -1}, name: "memory-plain"},
			{cue: masterdb.Cue{Color: 255, OutMsec: -1}, name: "memory-255"},
			{cue: masterdb.Cue{Color: 3, OutMsec: -1}, details: 0x42, name: "memory-yellow", want: 4},
			{cue: masterdb.Cue{Color: -1, Kind: 1, OutMsec: -1}, details: 0x42, name: "hot"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, _ := cueEntries([]masterdb.Cue{tc.cue})
				if got := int(b[0x34]); got != tc.details {
					t.Fatalf("details of %#x bytes, want %#x", got, tc.details)
				}
				if tc.details > 0 && b[0x3a] != tc.want {
					t.Fatalf("color %d, want %d", b[0x3a], tc.want)
				}
			})
		}
	})
	t.Run("Search", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			tracks int
			verify func(t *testing.T, items []dbserver.Item)
		}{
			{name: "signed-order", tracks: 3, verify: func(t *testing.T, items []dbserver.Item) {
				if items[0].ID != 0x80000001 || items[1].ID != 5 || items[0].Type != itemArtist {
					t.Fatalf("artists %+v", items[:2])
				}
			}},
			{name: "first-1000-added", tracks: searchLimit + 5, verify: func(t *testing.T, items []dbserver.Item) {
				var ids []uint32
				for _, it := range items {
					if it.Type == itemTitle {
						ids = append(ids, it.ID)
					}
				}
				if len(ids) != searchLimit || slices.Contains(ids, searchLimit+5) || !slices.IsSorted(ids) {
					t.Fatalf("%d tracks, last %d", len(ids), ids[len(ids)-1])
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := fake{artists: []masterdb.Named{{ID: 5, Name: "Sander"}, {ID: 0x80000001, Name: "Saskia"}, {ID: 9, Name: "Bob"}}}
				for i := tc.tracks; i >= 1; i-- {
					f.tracks = append(f.tracks, masterdb.Track{CreatedAt: fmt.Sprintf("2026-01-01 00:%04d", i), ID: uint32(i), Title: "Salt"})
				}
				l := &Library{Source: f}
				if err := l.Load(); err != nil {
					t.Fatal(err)
				}
				req := dbserver.Message{Args: []dbserver.Field{dbserver.Number(0), dbserver.Number(0), dbserver.Number(6), dbserver.String("SA"), dbserver.Number(0)}, Type: 0x1300}
				reply, err := l.Handle(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				tc.verify(t, reply.Menu)
			})
		}
	})
	t.Run("Entries", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			sort uint32
			want []uint32
		}{
			{name: "playlist-order", sort: 0, want: []uint32{1, 2, 3}},
			{name: "bpm-order", sort: sortBPM, want: []uint32{2, 1, 3}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := fake{
					entries: []masterdb.Entry{{ContentID: 7, TrackNo: 1}, {ContentID: 8, TrackNo: 2}, {ContentID: 7, TrackNo: 3}},
					tracks:  []masterdb.Track{{BPM: 12000, ID: 7, Title: "Same"}, {BPM: 9000, ID: 8, Title: "Other"}},
				}
				l := &Library{Source: f}
				if err := l.Load(); err != nil {
					t.Fatal(err)
				}
				var got []uint32
				for _, it := range l.playlist(dbserver.Message{Args: []dbserver.Field{dbserver.Number(0), dbserver.Number(tc.sort), dbserver.Number(1), dbserver.Number(0)}}) {
					got = append(got, it.Position)
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("positions %v, want %v", got, tc.want)
				}
			})
		}
	})
	t.Run("Files", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			path string
			want int
		}{
			{name: "local", path: "/music/one.mp3", want: 1},
			{name: "streaming", path: "soundcloud:tracks:123", want: 0},
			{name: "empty", path: "", want: 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				l := &Library{Source: fake{tracks: []masterdb.Track{{FolderPath: tc.path, ID: 1}}}}
				if err := l.Load(); err != nil {
					t.Fatal(err)
				}
				if got := len(l.Files()); got != tc.want {
					t.Fatalf("%d files, want %d", got, tc.want)
				}
			})
		}
	})
}
