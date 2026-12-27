package cdbsource

import (
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/source"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

const (
	catalogUUID = "01a2a9ad-8320-75e3-a3c8-058149089b5d"
	folderUUID  = "01a2a9ad-836c-7000-9b68-d046d6389c2a"
	goUUID      = "01a2a9ad-836c-7001-9b68-d046d6389c2a"
	otherUUID   = "01a2a9ad-836c-7002-9b68-d046d6389c2a"
	setUUID     = "01a2a9ad-836c-7003-9b68-d046d6389c2a"
)

func uuid(kind, i string) string { return "01a2a9ad-836c-7" + kind + "0" + i + "-9b68-d046d6389c2a" }

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "music.cdb")
	db, err := cdb.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO catalogs (kind, name, source_uri, uuid) VALUES ('folder', 'Music', 'file:///gone', ?)`, catalogUUID)
	exec(`INSERT INTO artists (name, uuid) VALUES ('Barker', ?)`, uuid("a", "1"))
	exec(`INSERT INTO albums (name, uuid) VALUES ('Utility', ?)`, uuid("d", "1"))
	for _, n := range []string{"1", "2", "3"} {
		exec(`INSERT INTO tracks (album_uuid, artist_uuid, bpm_100, color, "key", title, uuid) VALUES (?, ?, 9000, 'Red', '6B', ?, ?)`, uuid("d", "1"), uuid("a", "1"), "Track "+n, uuid("b", n))
		exec(`INSERT INTO catalog_tracks (catalog_uuid, file_path, file_uri, provider, track_uuid, uuid) VALUES (?, ?, ?, 'file', ?, ?)`, catalogUUID, n+".flac", "file:///gone/"+n+".flac", uuid("b", n), uuid("c", n))
	}
	for _, n := range []string{"1", "2"} {
		if err := os.WriteFile(filepath.Join(dir, n+".flac"), []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO analyses (bpm_100, "key", selected, track_uuid, uuid) VALUES (12000, '8A', 1, ?, ?), (6000, '1A', 0, ?, ?)`, uuid("b", "1"), goUUID, uuid("b", "1"), otherUUID)
	exec(`INSERT INTO cues (analysis_uuid, cue_index, hot_cue, kind, loop_time_ms, time_ms) VALUES (?, 0, 5, 'hot_cue', NULL, 1000), (?, 1, NULL, 'memory_cue', 3000, 2000), (?, 0, 1, 'hot_cue', NULL, 9)`, goUUID, goUUID, otherUUID)
	pqtz := append([]byte("PMAI\x00\x00\x00\x0c\x00\x00\x00\x00"), "PWV7\x00\x00\x00\x0c\x00\x00\x00\x0d!"...)
	exec(`INSERT INTO analysis_files (analysis_uuid, data, kind) VALUES (?, ?, '2EX'), (?, ?, '2EX')`, goUUID, pqtz, otherUUID, []byte("wrong"))
	exec(`INSERT INTO artwork_files (data, file_index, track_uuid) VALUES (?, 0, ?)`, []byte("jpeg"), uuid("b", "2"))
	exec(`INSERT INTO catalog_playlists (catalog_uuid, kind, name, position, uuid) VALUES (?, 'folder', 'Gigs', 1, ?)`, catalogUUID, folderUUID)
	exec(`INSERT INTO catalog_playlists (catalog_uuid, kind, name, parent_uuid, position, uuid) VALUES (?, 'playlist', 'NYE', ?, 1, ?)`, catalogUUID, folderUUID, setUUID)
	for i, n := range []string{"2", "3", "1", "2"} {
		exec(`INSERT INTO catalog_playlist_tracks (catalog_track_uuid, catalog_uuid, playlist_uuid, position) VALUES (?, ?, ?, ?)`, uuid("c", n), catalogUUID, setUUID, i+1)
	}
	return path
}

func open(t *testing.T, path string) *Source {
	t.Helper()
	s, err := Open(t.Context(), source.Source{Library: path, Root: filepath.Dir(path)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestSource(t *testing.T) {
	path := fixture(t)
	s := open(t, path)
	tracks, err := s.Tracks()
	if err != nil || len(tracks) != 2 || s.Missing != 1 {
		t.Fatalf("%d tracks, %d missing, %v", len(tracks), s.Missing, err)
	}
	one, two := tracks[0], tracks[1]
	t.Run("track", func(t *testing.T) {
		if one.BPM != 12000 || one.Key.Name != "Am" || one.Artist.Name != "Barker" || one.ColorID != 2 || one.FileType != 5 || one.FolderPath != filepath.Join(filepath.Dir(path), "1.flac") {
			t.Errorf("analyzed track %+v", one)
		}
		if two.BPM != 9000 || two.Key.Name != "Bb" {
			t.Errorf("track without analysis %+v", two)
		}
	})
	t.Run("same-ids", func(t *testing.T) {
		again, err := open(t, path).Tracks()
		if err != nil || again[0].ID != one.ID || again[1].ID != two.ID {
			t.Errorf("IDs changed: %+v, %v", again, err)
		}
	})
	t.Run("same-name", func(t *testing.T) {
		path := fixture(t)
		db, err := cdb.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.ExecContext(t.Context(), `INSERT INTO albums (name, uuid) VALUES ('Utility', ?)`, uuid("d", "2")); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(t.Context(), `UPDATE tracks SET album_uuid = ? WHERE uuid = ?`, uuid("d", "2"), uuid("b", "2")); err != nil {
			t.Fatal(err)
		}
		albums, err := open(t, path).All("djmdAlbum")
		if err != nil || len(albums) != 2 || albums[0].ID == albums[1].ID || albums[0].Name != albums[1].Name {
			t.Errorf("albums sharing a name: %+v, %v", albums, err)
		}
	})
	t.Run("playlists", func(t *testing.T) {
		ps, err := s.Playlists()
		if err != nil || len(ps) != 2 || ps[0].Attribute != masterdb.AttributeFolder || ps[1].ParentID != ps[0].ID {
			t.Fatalf("%+v, %v", ps, err)
		}
		order := func() (ids []uint32) {
			entries, err := s.Entries(ps[1].ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				ids = append(ids, e.ContentID)
			}
			return ids
		}
		if got := order(); len(got) != 3 || got[0] != two.ID || got[1] != one.ID || got[2] != two.ID {
			t.Errorf("order %v", got)
		}
		db, err := cdb.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := cdb.MovePlaylistTrack(t.Context(), db, setUUID, 3, 1); err != nil {
			t.Fatal(err)
		}
		if got := order(); len(got) != 3 || got[0] != one.ID {
			t.Errorf("order after moving a track %v", got)
		}
	})
	t.Run("cues", func(t *testing.T) {
		cues, err := s.AllCues(one.ID)
		if err != nil || len(cues) != 2 || cues[0].Kind != 5 || cues[0].OutMsec != -1 || cues[1].Kind != 0 || cues[1].OutMsec != 3000 {
			t.Errorf("%+v, %v", cues, err)
		}
		if cues, err := s.AllCues(two.ID); err != nil || len(cues) != 0 {
			t.Errorf("unanalyzed track: %+v, %v", cues, err)
		}
	})
	t.Run("stored", func(t *testing.T) {
		l := &library.Library{Source: s, Waveforms: library.WaveformsLibrary}
		if err := l.Load(); err != nil {
			t.Fatal(err)
		}
		tag := func(id uint32) dbserver.Field {
			reply, _ := l.Handle(t.Context(), dbserver.Message{Args: []dbserver.Field{dbserver.Number(0), dbserver.Number(id), dbserver.Number(0x37565750), dbserver.Number(0x584532)}, Type: dbserver.TypeAnlzTag2EX})
			return reply.Messages[0].Args[3]
		}
		art := func(id uint32) string {
			reply, err := l.Handle(t.Context(), dbserver.Message{Args: []dbserver.Field{dbserver.Number(0), dbserver.Number(id)}, Type: 0x2003})
			if err != nil {
				t.Fatal(err)
			}
			return string(reply.Messages[0].Args[3].Blob)
		}
		if got := tag(one.ID).Blob; len(got) != 20 || string(got[4:8]) != "PWV7" {
			t.Errorf("waveform %q", got)
		}
		if got := tag(two.ID).Blob; len(got) != 0 {
			t.Errorf("waveform of an unanalyzed track %q", got)
		}
		if art(one.ID) != "" || art(two.ID) != "jpeg" || art(one.Album.ID) != "jpeg" {
			t.Errorf("artwork %q, %q, album %q", art(one.ID), art(two.ID), art(one.Album.ID))
		}
	})
}
