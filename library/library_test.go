package library_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

type source struct {
	cues      map[uint32][]masterdb.Cue
	entries   map[uint32][]masterdb.Entry
	playlists []masterdb.Playlist
	tracks    []masterdb.Track
}

func (s source) AllCues(id uint32) ([]masterdb.Cue, error) { return s.cues[id], nil }

func (s source) Entries(id uint32) ([]masterdb.Entry, error) { return s.entries[id], nil }

func (s source) Playlists() ([]masterdb.Playlist, error) { return s.playlists, nil }

func (s source) Tracks() ([]masterdb.Track, error) { return s.tracks, nil }

func (s source) All(string) ([]masterdb.Named, error) { return nil, nil }

func (s source) Categories() ([]masterdb.Category, error) {
	return []masterdb.Category{
		{Class: -128, Disable: 1, ID: 1, Name: "GENRE"},
		{Class: -127, ID: 2, Name: "ARTIST", Seq: 1},
		{Class: -124, ID: 5, Name: "PLAYLIST", Seq: 5},
		{Class: -86, Disable: 2, ID: 26, Name: "MATCHING", Seq: 8},
		{Class: -112, ID: 17, Name: "FOLDER", Seq: 9},
	}, nil
}

func (s source) Colors() ([]masterdb.Color, error) {
	return []masterdb.Color{{Comment: "Pink", ID: 1, SortKey: 1}, {Comment: "Red", ID: 2, SortKey: 2}}, nil
}

func (s source) Histories() ([]masterdb.History, error) { return nil, nil }

func (s source) HistoryEntries(uint32) ([]masterdb.Entry, error) { return nil, nil }

func (s source) ImagePath(table string, id uint32) (string, error) {
	if table == "djmdContent" && id == 7 {
		return "/PIONEER/Artwork/abc/artwork.jpg", nil
	}
	return "", nil
}

func tag(name string, header int, body []byte) []byte {
	b := []byte(name)
	b = binary.BigEndian.AppendUint32(b, uint32(header))
	b = binary.BigEndian.AppendUint32(b, uint32(12+len(body)))
	return append(b, body...)
}

func anlz(t *testing.T, path string, tags ...[]byte) {
	t.Helper()
	b := []byte("PMAI")
	b = binary.BigEndian.AppendUint32(b, 28)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, make([]byte, 16)...)
	for _, tg := range tags {
		b = append(b, tg...)
	}
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) *library.Library {
	t.Helper()
	share := t.TempDir()
	dir := filepath.Join(share, "PIONEER", "USBANLZ", "abc")
	pqtz := tag("PQTZ", 24, []byte{0, 0, 0, 0, 0, 8, 0, 0, 0, 0, 0, 2, 0, 1, 0x30, 0x34, 0, 0, 0x01, 0xf4, 0, 2, 0x30, 0x34, 0, 0, 0x03, 0x9e})
	pwav := tag("PWAV", 20, []byte{0, 0, 0, 2, 0, 1, 0, 0, 0xa2, 0x3f})
	pwv2 := tag("PWV2", 20, []byte{0, 0, 0, 1, 0, 1, 0, 0, 7})
	pvbr := tag("PVBR", 16, []byte{0, 0, 0, 0, 0, 0, 0x0b, 0xe9, 0, 0, 0x28, 0x6b})
	anlz(t, filepath.Join(dir, "ANLZ0000.DAT"), pqtz, pwav, pwv2, pvbr)
	pwv3 := tag("PWV3", 24, []byte{0, 0, 0, 1, 0, 0, 0, 2, 0, 0x96, 0, 0, 0xe0, 0xe1})
	pqt2 := tag("PQT2", 12, []byte{1, 2})
	anlz(t, filepath.Join(dir, "ANLZ0000.EXT"), pwv3, pqt2)
	pwv6 := tag("PWV6", 12, []byte{9, 9, 9, 9})
	anlz(t, filepath.Join(dir, "ANLZ0000.2EX"), pwv6)
	lib := &library.Library{Share: share, Source: source{
		cues: map[uint32][]masterdb.Cue{7: {
			{Comment: "CUE(Auto)", InMpegAbs: 20309, InMpegFrame: 129, InMsec: 1727, Kind: 1, OutMsec: -1},
			{ColorTableIndex: 3, InMsec: 500, Kind: 0, OutMsec: 900},
		}},
		entries: map[uint32][]masterdb.Entry{20: {{ContentID: 8, PlaylistID: 20, TrackNo: 2}, {ContentID: 7, PlaylistID: 20, TrackNo: 1}}},
		playlists: []masterdb.Playlist{
			{Attribute: masterdb.AttributeFolder, ID: 10, Name: "Folder", ParentID: masterdb.RootID, Seq: 1},
			{Attribute: masterdb.AttributePlaylist, ID: 20, Name: "Set", ParentID: masterdb.RootID, Seq: 2},
			{Attribute: masterdb.AttributePlaylist, ID: 30, Name: "Inner", ParentID: 10, Seq: 1},
		},
		tracks: []masterdb.Track{
			{
				AnalysisDataPath: "/PIONEER/USBANLZ/abc/ANLZ0000.DAT", Artist: masterdb.Named{ID: 3, Name: "Artist"}, BPM: 12400,
				Comment: "hello", DateCreated: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC), FileSize: 1234,
				FolderPath: "/music/one.mp3", ID: 7, Key: masterdb.Named{ID: 99, Name: "Gm"}, Length: 200, Title: "One",
			},
			{FolderPath: "/music/two.mp3", ID: 8, Key: masterdb.Named{ID: 98, Name: "Em"}, Title: "Two"},
		},
	}}
	if err := lib.Load(); err != nil {
		t.Fatal(err)
	}
	return lib
}

func request(typ uint16, args ...uint32) dbserver.Message {
	m := dbserver.Message{Type: typ}
	for _, a := range args {
		m.Args = append(m.Args, dbserver.Number(a))
	}
	return m
}

func blob(t *testing.T, r dbserver.Reply) []byte {
	t.Helper()
	if len(r.Messages) != 1 || len(r.Messages[0].Args) < 4 {
		t.Fatalf("reply %+v", r)
	}
	b := r.Messages[0].Args[3].Blob
	if got := r.Messages[0].Args[2].Number; int(got) != len(b) {
		t.Fatalf("length %d for %d bytes", got, len(b))
	}
	return b
}

func TestLibrary(t *testing.T) {
	t.Run("Menu", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			req    dbserver.Message
			verify func(t *testing.T, items []dbserver.Item)
		}{
			{name: "root", req: request(0x1000, 0x1010401, 0, 0xffffff), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 3 || items[1].Label != "￺PLAYLIST￻" || items[1].Type != 0x84 || items[2].ID != 26 {
					t.Fatalf("root %+v", items)
				}
			}},
			{name: "playlists", req: request(0x1105, 0x1010401, 0, 0, 1), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 2 || items[0].Type != 1 || items[0].Label != "Folder" || items[1].Type != 8 || items[1].Position != 2 {
					t.Fatalf("playlists %+v", items)
				}
			}},
			{name: "folder", req: request(0x1105, 0x1020401, 0, 10, 1), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 1 || items[0].ID != 30 {
					t.Fatalf("folder %+v", items)
				}
			}},
			{name: "playlist", req: request(0x1105, 0x1020401, 0, 20, 0), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 2 || items[0].ID != 7 || items[1].ID != 8 || items[0].Number2 != 11 || items[0].Number4 != 12400 || items[0].Flags != 0x1000000 {
					t.Fatalf("playlist %+v", items)
				}
			}},
			{name: "artist-without-album", req: request(0x1102, 0x1020401, 0, 3), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 1 || items[0].ID != 0 || items[0].Label != "Unknown" || items[0].Type != 2 {
					t.Fatalf("albums %+v", items)
				}
			}},
			{name: "artist-without-album-tracks", req: request(0x1202, 0x1020401, 0, 3, 0), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 1 || items[0].ID != 7 {
					t.Fatalf("tracks %+v", items)
				}
			}},
			{name: "metadata", req: request(0x2002, 0x1020401, 7), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 16 || items[0].Label != "One" || items[1].Label != "Artist" || items[1].Number != 1 || items[9].Label != "2026-11-29" {
					t.Fatalf("metadata %+v", items)
				}
			}},
			{name: "track-info", req: request(0x2102, 0x1080401, 7), verify: func(t *testing.T, items []dbserver.Item) {
				if len(items) != 7 || items[4].Label != "/music/one.mp3" || items[4].Number != 1234 || items[4].Type != 0 {
					t.Fatalf("track info %+v", items)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, err := fixture(t).Handle(context.Background(), tc.req)
				if err != nil {
					t.Fatal(err)
				}
				tc.verify(t, r.Menu)
			})
		}
	})
	t.Run("Data", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  dbserver.Message
			want []byte
		}{
			{name: "tag-padded", req: request(0x2c04, 0x1080401, 7, 0x32545150, 0x545845), want: append([]byte{16, 0, 0, 0}, append(tag("PQT2", 12, []byte{1, 2}), 0, 0)...)},
			{name: "tag-2ex", req: request(0x2d04, 0x1080401, 7, 0x36565750, 0x584532), want: append([]byte{16, 0, 0, 0}, tag("PWV6", 12, []byte{9, 9, 9, 9})...)},
			{name: "beat-grid", req: request(0x2204, 0x1080401, 7), want: []byte{
				0, 0, 8, 0, 2, 0, 0, 0, 32, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0,
				1, 0, 0x34, 0x30, 0xf4, 0x01, 0, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
				2, 0, 0x34, 0x30, 0x9e, 0x03, 0, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
			}},
			{name: "seek-index", req: request(0x2504, 0x1080401, 7), want: []byte{0xe9, 0x0b, 0, 0, 0x6b, 0x28, 0, 0}},
			{name: "wave-preview", req: request(0x2004, 0x1080401, 0, 7, 0), want: []byte{2, 5, 0x1f, 1, 7, 0, 0, 0, 0}},
			{name: "user-info", req: request(0x3006, 0x1090401), want: make([]byte, 0xa0)},
			{name: "wave-detail", req: request(0x2904, 0x1080401, 7, 0), want: []byte{2, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 0x96, 0, 0, 0, 1, 0, 0, 0, 0xe0, 0xe1}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, err := fixture(t).Handle(context.Background(), tc.req)
				if err != nil {
					t.Fatal(err)
				}
				if got := blob(t, r); !bytes.Equal(got, tc.want) {
					t.Fatalf("blob\n got % x\nwant % x", got, tc.want)
				}
			})
		}
	})
	t.Run("Cues", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			verify func(t *testing.T, b []byte)
		}{
			{name: "hot-cue", verify: func(t *testing.T, b []byte) {
				le := binary.LittleEndian
				if le.Uint32(b) != 0x90 || b[4] != 1 || b[6] != 1 || le.Uint32(b[0x0c:]) != 1727 || le.Uint32(b[0x24:]) != 129 || le.Uint32(b[0x2c:]) != 20309 {
					t.Fatalf("hot cue % x", b[:0x40])
				}
				if le.Uint16(b[0x48:]) != 20 || !bytes.Equal(b[0x63:0x66], []byte{0xff, 0x00, 0x17}) {
					t.Fatalf("hot cue comment and color % x", b[0x40:0x70])
				}
			}},
			{name: "memory-loop", verify: func(t *testing.T, b []byte) {
				e := b[0x90:]
				le := binary.LittleEndian
				if le.Uint32(e) != 0x7c || e[4] != 0 || e[6] != 2 || le.Uint32(e[0x0c:]) != 500 || le.Uint32(e[0x10:]) != 900 || le.Uint32(e[0x20:]) != 0xffffffff {
					t.Fatalf("memory loop % x", e[:0x40])
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, err := fixture(t).Handle(context.Background(), request(0x2b04, 0x1080401, 7, 0))
				if err != nil {
					t.Fatal(err)
				}
				if n := r.Messages[0].Args[4].Number; n != 2 {
					t.Fatalf("%d cue entries", n)
				}
				tc.verify(t, blob(t, r))
			})
		}
	})
	t.Run("RekordboxEmpty", func(t *testing.T) {
		r, err := fixture(t).Handle(context.Background(), request(0x3007, 0xb080401, 0))
		if err != nil || r.Menu != nil || r.Messages != nil {
			t.Fatalf("reply %+v %v", r, err)
		}
	})
	t.Run("Missing", func(t *testing.T) {
		for _, tc := range []struct {
			fails bool
			name  string
			req   dbserver.Message
		}{
			{fails: false, name: "tag", req: request(0x2c04, 0x1080401, 7, 0x35565750, 0x545845)},
			{fails: true, name: "track", req: request(0x2204, 0x1080401, 404)},
			{fails: true, name: "no-analysis", req: request(0x2904, 0x1080401, 8, 0)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, err := fixture(t).Handle(context.Background(), tc.req)
				if (err != nil) != tc.fails {
					t.Fatalf("error %v, want failure %v", err, tc.fails)
				}
				if len(blob(t, r)) != 0 {
					t.Fatalf("reply %+v", r)
				}
			})
		}
	})
}
