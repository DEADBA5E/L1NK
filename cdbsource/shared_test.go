package cdbsource_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/DEADBA5E/CDB/cdbtest"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/source"

	"github.com/DEADBA5E/L1NK/cdbsource"
	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/nfs"
)

const (
	device       = 1
	labelArg     = 3
	menuBrowse   = 1
	menuData     = 2
	menuPlaylist = 0x1105
	menuTracks   = 0x1004
	slot         = 4
	trackAudio   = 1
	typeAlbum    = 0x02
	typeArtist   = 0x07
	typeColor    = 0x13
	typeColorEnd = 0x1b
	typeComment  = 0x23
	typeCues     = 0x2b04
	typeFolder   = 0x01
	typeGenre    = 0x06
	typeKey      = 0x0f
	typeLabel    = 0x0e
	typePath     = 0x00
	typeRating   = 0x0a
	typeRemixer  = 0x29
	typeTempo    = 0x0d
	typeTitle    = 0x04
	typeYear     = 0x11
)

var loopback = netip.MustParseAddr("127.0.0.1")

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func player(t *testing.T, l *library.Library) *dbserver.Client {
	t.Helper()
	query, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	db, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- (&dbserver.Server{Device: 0x11, Handler: l}).Serve(ctx, query, db) }()
	t.Cleanup(func() { cancel(); <-done })
	c, err := dbserver.DialQuery("127.0.0.1", query.Addr().(*net.TCPAddr).Port, device, 5*time.Second)
	check(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func mount(t *testing.T, fsys fs.FS, files []string) *nfs.Client {
	t.Helper()
	s := &nfs.Server{Addrs: []netip.Addr{loopback}, FS: fsys, Files: files}
	check(t, s.Listen())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	c, err := nfs.Dial(loopback, netip.AddrPortFrom(loopback, uint16(s.PortmapPort)), "/")
	check(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func cuesIn(b []byte) (out []cdbtest.Cue) {
	le := binary.LittleEndian
	for len(b) > 0 {
		size, details := int(le.Uint32(b)), int(le.Uint32(b[0x34:]))
		c := cdbtest.Cue{Slot: int64(b[4]), TimeMs: int64(le.Uint32(b[0x0c:]))}
		if b[6] == 2 {
			c.LoopMs = int64(le.Uint32(b[0x10:]))
		}
		if details > 0 {
			d := b[0x38 : 0x38+details]
			n := int(le.Uint16(d[0x10:]))
			u := make([]uint16, n/2)
			for i := range u {
				u[i] = le.Uint16(d[0x12+2*i:])
			}
			c.Color, c.Comment = int64(d[2]), strings.TrimRight(string(utf16.Decode(u)), "\x00")
			if c.Slot > 0 {
				c.Color = int64(d[0x12+n+4])
			}
		}
		out, b = append(out, c), b[size:]
	}
	return out
}

func browse(t *testing.T, c *dbserver.Client, root string) (tracks []cdbtest.Track, playlists []cdbtest.Playlist) {
	t.Helper()
	menu := func(typ uint16, args ...uint32) []dbserver.Message {
		items, err := c.Menu(typ, args...)
		check(t, err)
		return items
	}
	list, data := dbserver.Rmst(device, menuBrowse, slot, trackAudio), dbserver.Rmst(device, menuData, slot, trackAudio)
	for _, row := range menu(menuTracks, list, 0) {
		id := row.Arg(1)
		var out cdbtest.Track
		for _, it := range slices.Concat(menu(dbserver.TypeMetadata, data, id), menu(dbserver.TypeTrackInfo, data, id)) {
			label, value := it.Args[labelArg].String, int64(it.Arg(1))
			switch typ := it.Arg(6); {
			case typ == typeAlbum:
				out.Album = label
			case typ == typeArtist:
				out.Artist = label
			case typ >= typeColor && typ <= typeColorEnd:
				out.Color = label
			case typ == typeComment:
				out.Comment = label
			case typ == typeGenre:
				out.Genre = label
			case typ == typeKey:
				out.Key = label
			case typ == typeLabel:
				out.Label = label
			case typ == typePath:
				out.File = strings.TrimPrefix(label, root+"/")
			case typ == typeRating:
				out.Rating = value
			case typ == typeRemixer:
				out.Remixer = label
			case typ == typeTempo:
				out.BPM100 = value
			case typ == typeTitle && label != "":
				out.Title = label
			case typ == typeYear:
				out.Year = value
			}
		}
		reply, err := c.Request(typeCues, dbserver.Number(data), dbserver.Number(id), dbserver.Number(0))
		check(t, err)
		out.Cues = cuesIn(reply[0].Args[3].Blob)
		tracks = append(tracks, out)
	}
	var walk func(folder uint32, parent string)
	walk = func(folder uint32, parent string) {
		for _, it := range menu(menuPlaylist, list, 0, folder, 1) {
			out := cdbtest.Playlist{Name: it.Args[labelArg].String, Parent: parent}
			if it.Arg(6) == typeFolder {
				walk(it.Arg(1), out.Name)
			} else {
				for _, track := range menu(menuPlaylist, list, 0, it.Arg(1), 0) {
					out.Tracks = append(out.Tracks, track.Args[labelArg].String)
				}
			}
			playlists = append(playlists, out)
		}
	}
	walk(0, "")
	slices.SortFunc(playlists, func(a, b cdbtest.Playlist) int { return cmp.Compare(a.Name, b.Name) })
	return tracks, playlists
}

// ! TestShared browses CDB's shared library over the network as a player does, and reads its audio, from a .cdb and
// ! from drives with each of the databases.
func TestShared(t *testing.T) {
	music := t.TempDir()
	db, err := cdbtest.Shared(t.Context(), music)
	check(t, err)
	drives := map[string]string{export.Database: t.TempDir(), onelib.LibraryPath: t.TempDir()}
	for database, dir := range drives {
		check(t, cdbtest.Drive(t.Context(), db, music, dir, database))
	}
	check(t, db.Close())
	drive := func(database string) func(t *testing.T) (*library.Library, string) {
		return func(t *testing.T) (*library.Library, string) {
			s, err := export.Open(drives[database])
			check(t, err)
			return &library.Library{FS: s.FS, Share: s.Dir, Source: s}, drives[database]
		}
	}
	remote := func(database string) func(t *testing.T) (*library.Library, string) {
		return func(t *testing.T) (*library.Library, string) {
			fsys := os.DirFS(drives[database])
			var files []string
			check(t, fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					files = append(files, "/"+name)
				}
				return err
			}))
			c := mount(t, fsys, files)
			s, err := export.OpenFS(c, "/")
			check(t, err)
			return &library.Library{FS: c, Share: "/", Source: s}, ""
		}
	}
	want := cdbtest.SharedTracks()
	for i := range want {
		// ! Players are never told a track's number, only its place in an album.
		want[i].Number = 0
	}
	t.Run("source", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			open func(t *testing.T) (*library.Library, string)
		}{
			{name: "library", open: func(t *testing.T) (*library.Library, string) {
				s, err := cdbsource.Open(t.Context(), source.Source{Library: filepath.Join(music, source.DefaultLibrary), Root: music})
				check(t, err)
				t.Cleanup(func() { _ = s.Close() })
				return &library.Library{Source: s, Waveforms: library.WaveformsLibrary}, music
			}},
			{name: "OneLibrary-drive", open: drive(onelib.LibraryPath)},
			{name: "OneLibrary-player", open: remote(onelib.LibraryPath)},
			{name: "PDB-drive", open: drive(export.Database)},
			{name: "PDB-player", open: remote(export.Database)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				l, root := tc.open(t)
				check(t, l.Load())
				tracks, playlists := browse(t, player(t, l), root)
				if len(tracks) != len(want) {
					t.Fatalf("tracks %+v", tracks)
				}
				for i := range want {
					if tracks[i].File = strings.TrimPrefix(tracks[i].File, "/"); !reflect.DeepEqual(tracks[i], want[i]) {
						t.Errorf("track\n got %+v\nwant %+v", tracks[i], want[i])
					}
				}
				if !reflect.DeepEqual(playlists, cdbtest.SharedPlaylists()) {
					t.Errorf("playlists %+v", playlists)
				}
				audio := mount(t, l.FS, l.Files())
				for i, file := range l.Files() {
					got, err := fs.ReadFile(audio, strings.TrimPrefix(file, "/"))
					check(t, err)
					sent, err := os.ReadFile(filepath.Join(music, strings.TrimPrefix(file, root)))
					check(t, err)
					if len(got) == 0 || !bytes.Equal(got, sent) {
						t.Errorf("file %d: read %d bytes of %d", i, len(got), len(sent))
					}
				}
			})
		}
	})
}
