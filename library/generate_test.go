package library

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

type fakeGenerator struct {
	calls int
	err   error
	omit  string
}

func (g *fakeGenerator) Waveforms(string) (map[string][]byte, error) {
	g.calls++
	if g.err != nil {
		return nil, g.err
	}
	tags := map[string][]byte{}
	for _, names := range waveformTags {
		for _, n := range names {
			if n != g.omit {
				tags[n] = []byte(n + "-generated")
			}
		}
	}
	return tags, nil
}

func TestWaveforms(t *testing.T) {
	t.Run("Modes", func(t *testing.T) {
		file := map[string][]byte{"PQTZ": []byte("PQTZ-file"), "PWV5": []byte("PWV5-file")}
		for _, tc := range []struct {
			calls   int
			fileErr error
			genErr  error
			mode    Waveforms
			name    string
			omit    string
			tag     string
			want    string
		}{
			{calls: 1, mode: WaveformsAuto, name: "auto-fills-missing", tag: "PWV3", want: "PWV3-generated"},
			{calls: 0, mode: WaveformsAuto, name: "auto-keeps-file", tag: "PWV5", want: "PWV5-file"},
			{calls: 0, mode: WaveformsLibrary, name: "library-only", tag: "PWV3", want: ""},
			{calls: 1, mode: WaveformsGenerate, name: "generate-replaces", tag: "PWV5", want: "PWV5-generated"},
			{calls: 1, fileErr: errors.New("no analysis"), mode: WaveformsAuto, name: "auto-unanalyzed", tag: "PWV5", want: "PWV5-generated"},
			{calls: 0, mode: WaveformsGenerate, name: "beat-grid-skips", tag: "PQTZ", want: "PQTZ-file"},
			{calls: 1, genErr: errors.New("undecodable"), mode: WaveformsGenerate, name: "failure-keeps-file", tag: "PQTZ", want: "PQTZ-file"},
			{calls: 1, mode: WaveformsAuto, name: "absent-stays-absent", omit: "PWV3", tag: "PWV3", want: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := &fakeGenerator{err: tc.genErr, omit: tc.omit}
				var traced []string
				l := &Library{Generator: g, Trace: func(e string) { traced = append(traced, e) }, Waveforms: tc.mode}
				in := file
				if tc.fileErr != nil {
					in = nil
				}
				wanted := []string{tc.tag}
				if tc.genErr != nil {
					wanted = append(wanted, "PWV5")
				}
				got, err := l.overlay(7, "/music/one.mp3", "EXT", wanted, in, tc.fileErr)
				if err != nil {
					t.Fatal(err)
				}
				v, ok := got[tc.tag]
				if string(v) != tc.want || ok != (tc.want != "") || g.calls != tc.calls {
					t.Fatalf("%s %q (present %v) after %d calls, want %q after %d", tc.tag, v, ok, g.calls, tc.want, tc.calls)
				}
				if (tc.genErr != nil) != (len(traced) == 1) {
					t.Fatalf("traced %q", traced)
				}
			})
		}
	})
	t.Run("Cache", func(t *testing.T) {
		for _, tc := range []struct {
			calls    int
			err      error
			name     string
			requests []string
			tracks   int
		}{
			{calls: 1, name: "one-generation-per-track", requests: []string{"DAT", "EXT", "2EX", "EXT"}, tracks: 1},
			{calls: 1, err: errors.New("undecodable"), name: "failures-retry-later", requests: []string{"DAT", "EXT", "2EX"}, tracks: 1},
			{calls: generatedTracks + 2, name: "bounded", requests: []string{"EXT"}, tracks: generatedTracks + 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := &fakeGenerator{err: tc.err}
				f := fake{}
				for i := range tc.tracks {
					f.tracks = append(f.tracks, masterdb.Track{FolderPath: "/music/one.mp3", ID: uint32(i + 1)})
				}
				l := &Library{Generator: g, Source: f, Waveforms: WaveformsGenerate}
				if err := l.Load(); err != nil {
					t.Fatal(err)
				}
				for id := range tc.tracks {
					for _, ext := range tc.requests {
						if _, err := l.tags(uint32(id+1), ext, waveformTags[ext][0]); err != nil && tc.err == nil {
							t.Fatal(err)
						}
					}
				}
				if tc.tracks > generatedTracks {
					if _, err := l.tags(1, "EXT", "PWV3"); err != nil {
						t.Fatal(err)
					}
				}
				if g.calls != tc.calls || len(l.cache) > generatedTracks || len(l.cache) != len(l.recent) {
					t.Fatalf("%d generations and %d cached, want %d generations", g.calls, len(l.cache), tc.calls)
				}
				if tc.err != nil {
					l.cache[1].retryAt = time.Now().Add(-time.Second)
					if _, err := l.tags(1, "EXT", "PWV3"); err == nil {
						t.Fatal("tags without analysis or generation")
					}
					if g.calls != tc.calls+1 {
						t.Fatalf("%d generations after the retry delay, want %d", g.calls, tc.calls+1)
					}
					return
				}
				reply, err := l.Handle(context.Background(), dbserver.Message{Args: []dbserver.Field{dbserver.Number(0), dbserver.Number(1), dbserver.Number(0x37565750), dbserver.Number(0x584532)}, Type: dbserver.TypeAnlzTag2EX})
				if err != nil || !bytes.Contains(reply.Messages[0].Args[3].Blob, []byte("PWV7-generated")) {
					t.Fatalf("tag reply %+v %v", reply, err)
				}
			})
		}
	})
}

func TestGeneratedParity(t *testing.T) {
	if testing.Short() {
		t.Skip("decodes and analyzes real tracks")
	}
	db := os.Getenv("L1NK_MASTERDB")
	if db == "" {
		t.Skip("set L1NK_MASTERDB to compare DEADBEA7's waveforms with the library's analysis files")
	}
	lib, err := masterdb.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	share := filepath.Join(home, masterdb.DefaultShare)
	t.Run("Tags", func(t *testing.T) {
		for _, tc := range []struct {
			known    map[string]int
			name     string
			playlist string
		}{
			{known: map[string]int{"Sister Saviour (Blackstrobe Remix) PWV5": 2, "Sister Saviour (Blackstrobe Remix) PWV7": 1}, name: "wired", playlist: "Wired"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				testParity(t, lib, share, tc.playlist, tc.known)
			})
		}
	})
}

func differing(a, b []byte) int {
	n := max(len(a), len(b)) - min(len(a), len(b))
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

func testParity(t *testing.T, lib *masterdb.Library, share, playlist string, known map[string]int) {
	playlists, err := lib.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(playlists, func(p masterdb.Playlist) bool { return p.Name == playlist })
	if i < 0 {
		t.Skipf("no %s playlist", playlist)
	}
	entries, err := lib.Entries(playlists[i].ID)
	if err != nil {
		t.Fatal(err)
	}
	l := &Library{Share: share}
	for _, e := range entries {
		track, err := lib.Track(e.ContentID)
		if err != nil {
			t.Fatal(err)
		}
		gen, err := DEADBEA7{}.Waveforms(track.FolderPath)
		if err != nil {
			t.Fatalf("%s: %v", track.Title, err)
		}
		for ext, names := range waveformTags {
			file, err := l.fileTags(track, ext)
			if err != nil {
				t.Fatalf("%s: %v", track.Title, err)
			}
			for _, n := range names {
				if d, want := differing(gen[n], file[n]), known[track.Title+" "+n]; d != want {
					t.Errorf("%s %s: %d of %d bytes differ from rekordbox's, want %d", track.Title, n, d, len(file[n]), want)
				}
			}
		}
	}
}
