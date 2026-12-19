package export_test

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

func unpack(t *testing.T) string {
	t.Helper()
	f, err := os.Open("testdata/export.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return dir
		}
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, filepath.FromSlash(h.Name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExport(t *testing.T) {
	dir := unpack(t)
	s, err := export.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	tracks, _ := s.Tracks()
	t.Run("Open", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			verify func(t *testing.T)
		}{
			{name: "tracks", verify: func(t *testing.T) {
				if len(tracks) != 4 {
					t.Fatalf("%d tracks", len(tracks))
				}
				got := tracks[0]
				want := masterdb.Track{
					Album: masterdb.Named{ID: 1, Name: "catalog"}, AnalysisDataPath: "/PIONEER/USBANLZ/P05C/00011ED2/ANLZ0000.DAT",
					Artist: masterdb.Named{ID: 1, Name: "mobygratis"}, BPM: 10000, BitRate: 320, DateCreated: got.DateCreated, FileSize: 11553272,
					FileType: 1, FolderPath: filepath.Join(dir, "Contents", "mobygratis", "catalog", "get-it.mp3"),
					Genre: masterdb.Named{ID: 1, Name: "house"}, ID: 1, ImagePath: "/PIONEER/Artwork/00001/a1.jpg",
					Key: masterdb.Named{ID: 1, Name: "Am"}, Length: 286, PlayCount: 1, Rating: 4, ReleaseYear: 2020, SampleRate: 44100,
					Title: "get it", TrackNo: 1,
				}
				if got != want || got.DateCreated.Format(time.DateOnly) != "2026-03-29" {
					t.Fatalf("track\n got %+v\nwant %+v", got, want)
				}
			}},
			{name: "playlists", verify: func(t *testing.T) {
				ps, _ := s.Playlists()
				var names []string
				for _, p := range ps {
					names = append(names, p.Name)
				}
				entries, _ := s.Entries(3)
				if !slices.Equal(names, []string{"house", "CUE Analysis Playlist", "techno"}) || len(entries) != 2 || entries[0].ContentID != 3 || entries[1].TrackNo != 2 {
					t.Fatalf("playlists %v, techno %+v", names, entries)
				}
			}},
			{name: "names", verify: func(t *testing.T) {
				artists, _ := s.All("djmdArtist")
				albums, _ := s.All("djmdAlbum")
				colors, _ := s.Colors()
				if len(artists) != 1 || len(albums) != 1 || len(colors) != 8 || colors[0].Comment != "Pink" {
					t.Fatalf("artists %+v albums %+v colors %+v", artists, albums, colors)
				}
			}},
			{name: "missing", verify: func(t *testing.T) {
				if _, err := export.Open(t.TempDir()); err == nil {
					t.Fatal("opened a folder without an export")
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.verify(t) })
		}
	})
	t.Run("Cues", func(t *testing.T) {
		for _, tc := range []struct {
			id   uint32
			name string
			want []masterdb.Cue
		}{
			{id: 1, name: "extended", want: []masterdb.Cue{
				{InMsec: 203097, Kind: 3, OutMsec: -1},
				{Comment: "outro loop", InMsec: 260697, Kind: 8, OutMsec: 265497},
				{Comment: "verse", InMsec: 20697, Kind: 2, OutMsec: -1},
				{Comment: "1.1Bars", InMsec: 1497, Kind: 1, OutMsec: -1},
			}},
			{id: 2, name: "classic", want: []masterdb.Cue{{InMsec: 299, Kind: 1, OutMsec: -1}}},
			{id: 3, name: "unanalyzed"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cues, err := s.AllCues(tc.id)
				if err != nil || len(cues) != len(tc.want) {
					t.Fatalf("cues %+v %v", cues, err)
				}
				for i, c := range cues {
					w := tc.want[i]
					if c.ContentID != tc.id || c.Comment != w.Comment || c.InMsec != w.InMsec || c.Kind != w.Kind || c.OutMsec != w.OutMsec {
						t.Fatalf("cue %d\n got %+v\nwant %+v", i, c, w)
					}
				}
			})
		}
	})
	t.Run("Library", func(t *testing.T) {
		l := &library.Library{Share: s.Dir, Source: s}
		if err := l.Load(); err != nil {
			t.Fatal(err)
		}
		exists := func(t *testing.T, paths ...string) {
			t.Helper()
			for _, p := range paths {
				if _, err := os.Stat(p); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, tc := range []struct {
			name   string
			verify func(t *testing.T)
		}{
			{name: "counts", verify: func(t *testing.T) {
				if tracks, playlists := l.Counts(); tracks != 4 || playlists != 3 {
					t.Fatalf("%d tracks, %d playlists", tracks, playlists)
				}
			}},
			{name: "files", verify: func(t *testing.T) {
				files := l.Files()
				if len(files) != 4 {
					t.Fatalf("files %v", files)
				}
				exists(t, files...)
			}},
			{name: "analysis", verify: func(t *testing.T) {
				files, err := tracks[0].AnalysisFiles(s.Dir)
				if err != nil {
					t.Fatal(err)
				}
				exists(t, files.DAT, files.EXT)
			}},
			{name: "artwork", verify: func(t *testing.T) {
				for _, table := range []string{"djmdContent", "djmdAlbum"} {
					image, _ := s.ImagePath(table, 1)
					if image == "" {
						t.Fatalf("no %s image", table)
					}
					exists(t, filepath.Join(s.Dir, filepath.FromSlash(image)))
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.verify(t) })
		}
	})
}
