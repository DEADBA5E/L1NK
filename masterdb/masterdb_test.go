package masterdb

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/masterdb/masterdbtest"
	"github.com/cockroachdb/errors"
)

const testRounds = 2

func encrypt(plain []byte, pgno uint32) []byte {
	return masterdbtest.EncryptPage(plain, pgno, Key, testRounds)
}

func page(fill byte, first bool) []byte {
	p := make([]byte, pageSize)
	for i := range pageSize - reserve {
		p[i] = fill + byte(i)
	}
	if first {
		copy(p, "SQLite format 3\x00")
		p[18], p[19] = 1, 1
	}
	return p
}

func frame(pgno, commit uint32, salt, data []byte) []byte {
	f := binary.BigEndian.AppendUint32(nil, pgno)
	f = binary.BigEndian.AppendUint32(f, commit)
	f = append(f, salt...)
	f = append(f, make([]byte, 8)...)
	return append(f, data...)
}

var rows = []string{
	`INSERT INTO djmdArtist (ID, Name) VALUES ('11', 'Synth Artist'), ('12', 'Remix Artist'), ('13', 'Origin Artist')`,
	`INSERT INTO djmdArtist (ID, Name, rb_local_deleted) VALUES ('14', 'Deleted Artist', 1)`,
	`INSERT INTO djmdAlbum (ID, Name) VALUES ('21', 'Test Album')`,
	`INSERT INTO djmdGenre (ID, Name) VALUES ('31', 'House'), ('32', 'Unused')`,
	`INSERT INTO djmdKey (ID, ScaleName) VALUES ('41', 'Am'), ('42', 'C')`,
	`INSERT INTO djmdLabel (ID, Name) VALUES ('51', 'Test Label')`,
	`INSERT INTO djmdContent (ID, FolderPath, Title, ArtistID, AlbumID, GenreID, BPM, Length, BitRate, Commnt, Rating,
		ReleaseYear, RemixerID, LabelID, OrgArtistID, KeyID, ColorID, ImagePath, AnalysisDataPath, FileSize, SampleRate,
		DateCreated, rb_local_deleted) VALUES
		('100', '/music/one.flac', 'One', '11', '21', '31', 12800, 300, 1411, 'first', 3, 2024, '12', '51', '13', '41', '2',
			'/PIONEER/Artwork/00001/a1.jpg', '/PIONEER/USBANLZ/abc/0001/ANLZ0000.DAT', 41000000, 44100, '2025-02-03', 0),
		('4294967295', '/music/two.mp3', 'Two', '14', NULL, NULL, 9000, 200, 320, NULL, 0, 0, NULL, NULL, NULL, '42', '', '',
			'', 8000000, 48000, '', 0),
		('300', '/music/gone.mp3', 'Gone', '11', NULL, '32', 0, 0, 0, NULL, 0, 0, NULL, NULL, NULL, NULL, '', '', '', 0, 0, '', 1)`,
	`INSERT INTO djmdPlaylist (ID, Seq, Name, Attribute, ParentID, rb_local_deleted) VALUES ('1000', 1, 'Crate', 1, 'root', 0),
		('2861732262', 1, 'Set', 0, '1000', 0), ('1001', 2, 'Smart', 4, 'root', 0), ('1002', 3, 'Trash', 0, 'root', 1)`,
	`INSERT INTO djmdSongPlaylist VALUES ('1', '2861732262', '4294967295', 1, 0), ('2', '2861732262', '100', 2, 0),
		('3', '2861732262', '300', 3, 0), ('4', '2861732262', '100', 4, 1)`,
	`INSERT INTO djmdCue VALUES
		('900', '100', 1000, 150, 0, 0, -1, 0, 0, 0, 1, 0, 0, 0, 'CUE(Auto)', '2026-07-29 22:48:19.340 +00:00', 0),
		('901', '100', 2000, 300, 0, 0, -1, 0, 0, 0, 2, 0, 0, 0, 'CUE(Auto)', '2026-07-29 22:48:19.349 +00:00', 0),
		('902', '100', 1100, 165, 8, 310, -1, 0, 0, 0, 6, 0, 0, 0, 'CUE(Auto)', '2026-07-30 18:48:43.586 +00:00', 0),
		('903', '100', 2100, 315, 15, 610, -1, 0, 0, 0, 7, 0, 0, 0, 'CUE(Auto)', '2026-07-30 18:48:43.590 +00:00', 0),
		('904', '100', 5000, 750, 0, 0, 9000, 1350, 0, 0, 0, 255, 3, 1, 'drop', '2026-07-30 18:50:00.000 +00:00', 0),
		('905', '100', 7000, 1050, 0, 0, -1, 0, 0, 0, 3, 42, 5, 0, 'hot', '2026-07-30 18:50:01.000 +00:00', 0),
		('906', '100', 8000, 1200, 0, 0, -1, 0, 0, 0, 4, 0, 0, 0, 'gone', '2026-07-30 18:50:02.000 +00:00', 1)`,
	`UPDATE djmdContent SET created_at = '2026-07-29 22:27:13.538 +00:00', FileType = 5, TrackNo = 7, DJPlayCount = 2 WHERE ID = '100'`,
	`UPDATE djmdAlbum SET ImagePath = '/PIONEER/Artwork/00002/b1.jpg' WHERE ID = '21'`,
	`INSERT INTO djmdMenuItems VALUES ('2', -127, 'ARTIST', 0), ('11', -117, 'KEY', 0), ('1', -128, 'GENRE', 0)`,
	`INSERT INTO djmdCategory VALUES ('2', '2', 1, 0, 0), ('12', '11', 4, 0, 0), ('1', '1', 0, 1, 0)`,
	`INSERT INTO djmdRecommendLike VALUES ('1', '100', '300', 0), ('2', '4294967295', '100', 0), ('3', '100', '400', 1), ('4', '300', '400', 0)`,
	`INSERT INTO djmdHistory VALUES ('70', 1, 'HISTORY 001', 0, 'root', 0, '2026-07-01'), ('71', 2, 'gone', 0, 'root', 1, '2026-07-02'),
		('72', 1, 'HISTORY 002', 0, 'root', 0, '2026-07-03')`,
	`INSERT INTO djmdHotCueBanklist VALUES ('80', 1, 'Drops', 0, 'root', 0), ('81', 2, 'gone', 0, 'root', 1),
		('82', 3, 'Gigs', 1, 'root', 0), ('83', 1, 'Intros', 0, '82', 0)`,
	`INSERT INTO djmdSongHotCueBanklist VALUES ('1', '80', '4294967295', 2, 2000, 0, 0, 3000, 0, 0, 0, 0, 'Loop', 0),
		('2', '80', '100', 1, 1000, 5, 6, NULL, NULL, NULL, 0, 0, NULL, 0), ('3', '80', '300', 3, 0, 0, 0, NULL, NULL, NULL, 0, 0, NULL, 0),
		('4', '80', '100', 4, 0, 0, 0, NULL, NULL, NULL, 0, 0, NULL, 1)`,
	`INSERT INTO djmdSongHistory VALUES ('1', '70', '100', 2, 0), ('2', '70', '4294967295', 1, 0), ('3', '70', '300', 3, 0)`,
	`INSERT INTO djmdColor VALUES ('2', 'Red', 2, 0), ('1', 'Pink', 1, 0)`,
}

func fixture(t *testing.T, statements ...string) string {
	t.Helper()
	return masterdbtest.Create(t, t.TempDir(), Key, testRounds, statements...)
}

func openFixture(t *testing.T, statements ...string) *Library {
	t.Helper()
	l, err := open(fixture(t, statements...), Key, testRounds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestDecrypt(t *testing.T) {
	p1, p2, p2new, p3 := page(1, true), page(2, false), page(7, false), page(3, false)
	db := slices.Concat(encrypt(p1, 1), encrypt(p2, 2))
	salt := []byte("saltsalt")
	walHeader := make([]byte, 32)
	binary.BigEndian.PutUint32(walHeader[8:], pageSize)
	copy(walHeader[16:], salt)
	t.Run("pages", func(t *testing.T) {
		for name, tc := range map[string]struct {
			wal  []byte
			want []byte
		}{
			"committed":   {slices.Concat(walHeader, frame(2, 0, salt, encrypt(p2new, 2)), frame(3, 3, salt, encrypt(p3, 3))), slices.Concat(p1, p2new, p3)},
			"no-wal":      {nil, slices.Concat(p1, p2)},
			"old-salt":    {slices.Concat(walHeader, frame(2, 2, []byte("oldsalt!"), encrypt(p2new, 2))), slices.Concat(p1, p2)},
			"uncommitted": {slices.Concat(walHeader, frame(2, 0, salt, encrypt(p2new, 2))), slices.Concat(p1, p2)},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := decryptFile(db, tc.wal, Key, testRounds)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, tc.want) {
					t.Error("decrypted pages differ")
				}
			})
		}
	})
	t.Run("reject", func(t *testing.T) {
		for name, tc := range map[string]struct {
			db   []byte
			key  string
			want error
		}{
			"key":      {db, "secret", ErrKey},
			"tampered": {slices.Concat(db[:pageSize+100], []byte{db[pageSize+100] ^ 1}, db[pageSize+101:]), Key, ErrKey},
		} {
			t.Run(name, func(t *testing.T) {
				if _, err := decryptFile(tc.db, nil, tc.key, testRounds); !errors.Is(err, tc.want) {
					t.Errorf("error %v, want %v", err, tc.want)
				}
			})
		}
	})
}

func TestLibrary(t *testing.T) {
	l := openFixture(t, rows...)
	t.Run("Tracks", func(t *testing.T) {
		tracks, err := l.Tracks()
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []Track{
			{
				Album:            Named{ID: 21, Name: "Test Album"},
				AnalysisDataPath: "/PIONEER/USBANLZ/abc/0001/ANLZ0000.DAT",
				Artist:           Named{ID: 11, Name: "Synth Artist"},
				AutoLoadUnset:    true,
				BPM:              12800,
				BitRate:          1411,
				ColorID:          2,
				Comment:          "first",
				CreatedAt:        "2026-07-29 22:27:13.538 +00:00",
				DateCreated:      time.Date(2025, 2, 3, 0, 0, 0, 0, time.UTC),
				FileSize:         41000000,
				FileType:         5,
				FolderPath:       "/music/one.flac",
				Genre:            Named{ID: 31, Name: "House"},
				ID:               100,
				ImagePath:        "/PIONEER/Artwork/00001/a1.jpg",
				Key:              Named{ID: 41, Name: "Am"},
				Label:            Named{ID: 51, Name: "Test Label"},
				Length:           300,
				OriginalArtist:   Named{ID: 13, Name: "Origin Artist"},
				PlayCount:        2,
				Rating:           3,
				ReleaseYear:      2024,
				Remixer:          Named{ID: 12, Name: "Remix Artist"},
				SampleRate:       44100,
				Title:            "One",
				TrackNo:          7,
			},
			{
				Artist:        Named{ID: 14},
				AutoLoadUnset: true,
				BPM:           9000,
				BitRate:       320,
				FileSize:      8000000,
				FolderPath:    "/music/two.mp3",
				ID:            4294967295,
				Key:           Named{ID: 42, Name: "C"},
				Length:        200,
				SampleRate:    48000,
				Title:         "Two",
			},
		} {
			t.Run(want.Title, func(t *testing.T) {
				if len(tracks) != 2 {
					t.Fatalf("%d tracks, want 2", len(tracks))
				}
				if !reflect.DeepEqual(tracks[i], want) {
					t.Errorf("%+v, want %+v", tracks[i], want)
				}
				got, err := l.Track(want.ID)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("Track(%d) = %+v, %v", want.ID, got, err)
				}
			})
		}
	})
	t.Run("Track", func(t *testing.T) {
		for name, id := range map[string]uint32{"deleted": 300, "missing": 7} {
			t.Run(name, func(t *testing.T) {
				if _, err := l.Track(id); !errors.Is(err, ErrNotFound) {
					t.Errorf("error %v, want %v", err, ErrNotFound)
				}
			})
		}
	})
	t.Run("Playlists", func(t *testing.T) {
		playlists, err := l.Playlists()
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []Playlist{
			{Attribute: AttributePlaylist, ID: 2861732262, Name: "Set", ParentID: 1000, Seq: 1},
			{Attribute: AttributeFolder, ID: 1000, Name: "Crate", ParentID: RootID, Seq: 1},
			{Attribute: AttributeSmart, ID: 1001, Name: "Smart", ParentID: RootID, Seq: 2},
		} {
			t.Run(want.Name, func(t *testing.T) {
				if len(playlists) != 3 {
					t.Fatalf("%d playlists, want 3", len(playlists))
				}
				if playlists[i] != want {
					t.Errorf("%+v, want %+v", playlists[i], want)
				}
			})
		}
	})
	t.Run("Entries", func(t *testing.T) {
		for name, tc := range map[string]struct {
			id   uint32
			want []Entry
		}{
			"empty": {1001, nil},
			"set":   {2861732262, []Entry{{ContentID: 4294967295, PlaylistID: 2861732262, TrackNo: 1}, {ContentID: 100, PlaylistID: 2861732262, TrackNo: 2}}},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := l.Entries(tc.id)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("%+v, want %+v", got, tc.want)
				}
			})
		}
	})
	t.Run("Names", func(t *testing.T) {
		for name, tc := range map[string]struct {
			list func() ([]Named, error)
			want []Named
		}{
			"albums":  {l.Albums, []Named{{ID: 21, Name: "Test Album"}}},
			"artists": {l.Artists, []Named{{ID: 11, Name: "Synth Artist"}}},
			"genres":  {l.Genres, []Named{{ID: 31, Name: "House"}}},
			"keys":    {l.Keys, []Named{{ID: 41, Name: "Am"}, {ID: 42, Name: "C"}}},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := tc.list()
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("%+v, want %+v", got, tc.want)
				}
			})
		}
	})
	t.Run("Menus", func(t *testing.T) {
		for name, tc := range map[string]struct {
			got  func() (any, error)
			want any
		}{
			"album-image": {func() (any, error) { return l.ImagePath("djmdAlbum", 21) }, "/PIONEER/Artwork/00002/b1.jpg"},
			"all-artists": {func() (any, error) { return l.All("djmdArtist") }, []Named{
				{ID: 11, Name: "Synth Artist"}, {ID: 12, Name: "Remix Artist"}, {ID: 13, Name: "Origin Artist"},
			}},
			"all-cues": {func() (any, error) {
				cues, err := l.AllCues(100)
				var kinds []int
				for _, c := range cues {
					kinds = append(kinds, c.Kind)
				}
				return kinds, err
			}, []int{0, 1, 2, 3, 6, 7}},
			"bank-cues": {func() (any, error) { return l.BankCues(80) }, []BankCue{
				{Cue: Cue{ContentID: 100, InMpegAbs: 6, InMpegFrame: 5, InMsec: 1000, OutMsec: -1}, TrackNo: 1},
				{Cue: Cue{Comment: "Loop", ContentID: 4294967295, InMsec: 2000, OutMsec: 3000}, TrackNo: 2},
			}},
			"categories": {func() (any, error) { return l.Categories() }, []Category{
				{Class: -128, Disable: 1, ID: 1, Name: "GENRE", Seq: 0},
				{Class: -127, ID: 2, Name: "ARTIST", Seq: 1},
				{Class: -117, ID: 12, Name: "KEY", Seq: 4},
			}},
			"colors":    {func() (any, error) { return l.Colors() }, []Color{{Comment: "Pink", ID: 1, SortKey: 1}, {Comment: "Red", ID: 2, SortKey: 2}}},
			"histories": {func() (any, error) { return l.Histories() }, []History{{ID: 72, Name: "HISTORY 002", Seq: 1}, {ID: 70, Name: "HISTORY 001", Seq: 1}}},
			"history-entries": {func() (any, error) { return l.HistoryEntries(70) }, []Entry{
				{ContentID: 4294967295, PlaylistID: 70, TrackNo: 1}, {ContentID: 100, PlaylistID: 70, TrackNo: 2},
			}},
			"hot-cue-banks": {func() (any, error) { return l.HotCueBanks() }, []HotCueBank{
				{Attribute: AttributeFolder, ID: 82, Name: "Gigs", Seq: 3}, {ID: 80, Name: "Drops", Seq: 1}, {ID: 83, Name: "Intros", ParentID: 82, Seq: 1},
			}},
			"track-image": {func() (any, error) { return l.ImagePath("djmdContent", 100) }, "/PIONEER/Artwork/00001/a1.jpg"},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := tc.got()
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%+v, want %+v", got, tc.want)
				}
			})
		}
	})
	t.Run("Cues", func(t *testing.T) {
		for name, tc := range map[string]struct {
			id   uint32
			want []Cue
		}{
			"none": {4294967295, nil},
			"one": {100, []Cue{
				{ActiveLoop: 1, Color: 255, ColorTableIndex: 3, Comment: "drop", ContentID: 100, ID: 904, InFrame: 750, InMsec: 5000, OutFrame: 1350, OutMsec: 9000},
				{Color: 42, ColorTableIndex: 5, Comment: "hot", ContentID: 100, ID: 905, InFrame: 1050, InMsec: 7000, Kind: 3, OutMsec: -1},
				{Comment: autoCue, ContentID: 100, ID: 902, InFrame: 165, InMpegAbs: 310, InMpegFrame: 8, InMsec: 1100, Kind: 6, OutMsec: -1},
				{Comment: autoCue, ContentID: 100, ID: 903, InFrame: 315, InMpegAbs: 610, InMpegFrame: 15, InMsec: 2100, Kind: 7, OutMsec: -1},
			}},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := l.Cues(tc.id)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("%+v, want %+v", got, tc.want)
				}
			})
		}
	})
	t.Run("Matches", func(t *testing.T) {
		for _, tc := range []struct {
			id   uint32
			name string
			want []uint32
		}{
			{id: 100, name: "either-side", want: []uint32{300, 4294967295}},
			{id: 7, name: "none"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := l.Matches(tc.id)
				if err != nil {
					t.Fatal(err)
				}
				if slices.Sort(got); !slices.Equal(got, tc.want) {
					t.Errorf("%v, want %v", got, tc.want)
				}
			})
		}
	})
	t.Run("AnalysisFiles", func(t *testing.T) {
		for name, tc := range map[string]struct {
			err  error
			path string
			want AnalysisFiles
		}{
			"missing": {ErrNotFound, "", AnalysisFiles{}},
			"resolved": {nil, "/PIONEER/USBANLZ/abc/0001/ANLZ0000.DAT", AnalysisFiles{
				DAT:   "/share/PIONEER/USBANLZ/abc/0001/ANLZ0000.DAT",
				EXT:   "/share/PIONEER/USBANLZ/abc/0001/ANLZ0000.EXT",
				TwoEX: "/share/PIONEER/USBANLZ/abc/0001/ANLZ0000.2EX",
			}},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := Track{AnalysisDataPath: tc.path}.AnalysisFiles("/share")
				if got != tc.want || !errors.Is(err, tc.err) {
					t.Errorf("%+v, %v, want %+v, %v", got, err, tc.want, tc.err)
				}
			})
		}
	})
}

func TestOpen(t *testing.T) {
	t.Run("close", func(t *testing.T) {
		for _, name := range []string{"temp-removed"} {
			t.Run(name, func(t *testing.T) {
				src := fixture(t)
				before, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				l, err := open(src, Key, testRounds)
				if err != nil {
					t.Fatal(err)
				}
				dir := l.dir
				if err := l.Close(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("temp dir remains: %v", err)
				}
				after, err := os.ReadFile(src)
				if err != nil || !bytes.Equal(before, after) {
					t.Errorf("source changed: %v", err)
				}
			})
		}
	})
	t.Run("reject", func(t *testing.T) {
		for name, tc := range map[string]struct {
			key        string
			statements []string
			use        func(*Library) error
			want       string
		}{
			"key":      {"secret", nil, nil, ErrKey.Error()},
			"overflow": {Key, []string{`INSERT INTO djmdContent (ID) VALUES ('4294967296')`}, func(l *Library) error { _, err := l.Tracks(); return err }, "value out of range"},
		} {
			t.Run(name, func(t *testing.T) {
				l, err := open(fixture(t, tc.statements...), tc.key, testRounds)
				if err == nil {
					defer func() { _ = l.Close() }()
					err = tc.use(l)
				}
				if err == nil || !bytes.Contains([]byte(err.Error()), []byte(tc.want)) {
					t.Errorf("error %v, want %q", err, tc.want)
				}
			})
		}
	})
}

func TestLive(t *testing.T) {
	if testing.Short() {
		t.Skip("decrypts a full rekordbox library")
	}
	path := os.Getenv("L1NK_MASTERDB")
	if path == "" {
		t.Skip("set L1NK_MASTERDB to a rekordbox master.db")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	share := filepath.Join(home, DefaultShare)
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	playlists, err := l.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(playlists, func(p Playlist) bool { return p.Name == "Wired" && p.Attribute == AttributePlaylist })
	if i < 0 {
		t.Fatal("no playlist named Wired")
	}
	entries, err := l.Entries(playlists[i].ID)
	if err != nil {
		t.Fatal(err)
	}
	exists := func(t *testing.T, path string) {
		t.Helper()
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
	t.Run("Wired", func(t *testing.T) {
		for name, check := range map[string]func(*testing.T, Track){
			"analysis": func(t *testing.T, track Track) {
				files, err := track.AnalysisFiles(share)
				if err != nil {
					t.Fatal(err)
				}
				exists(t, files.DAT)
				exists(t, files.EXT)
				exists(t, files.TwoEX)
			},
			"file": func(t *testing.T, track Track) { exists(t, track.FolderPath) },
		} {
			t.Run(name, func(t *testing.T) {
				if len(entries) != 16 {
					t.Fatalf("%d entries, want 16", len(entries))
				}
				for _, e := range entries {
					track, err := l.Track(e.ContentID)
					if err != nil {
						t.Fatal(err)
					}
					check(t, track)
				}
			})
		}
	})
}
