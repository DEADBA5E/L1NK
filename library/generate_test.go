package library

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

type fakeGenerator struct {
	calls int
}

func (g *fakeGenerator) Waveforms(string) (map[string][]byte, error) {
	g.calls++
	tags := map[string][]byte{}
	for _, names := range waveformTags {
		for _, n := range names {
			tags[n] = []byte(n + "-generated")
		}
	}
	return tags, nil
}

func TestWaveforms(t *testing.T) {
	t.Run("Modes", func(t *testing.T) {
		file := map[string][]byte{"PWV5": []byte("PWV5-file")}
		for _, tc := range []struct {
			calls   int
			fileErr error
			mode    Waveforms
			name    string
			want    string
		}{
			{calls: 1, mode: WaveformsAuto, name: "auto-fills-missing", want: "PWV5-file"},
			{calls: 0, mode: WaveformsLibrary, name: "library-only", want: "PWV5-file"},
			{calls: 1, mode: WaveformsGenerate, name: "generate-replaces", want: "PWV5-generated"},
			{calls: 1, fileErr: errors.New("no analysis"), mode: WaveformsAuto, name: "auto-unanalyzed", want: "PWV5-generated"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := &fakeGenerator{}
				l := &Library{Generator: g, Waveforms: tc.mode}
				in := file
				if tc.fileErr != nil {
					in = nil
				}
				got, err := l.overlay(7, "/music/one.mp3", "EXT", in, tc.fileErr)
				if err != nil && tc.mode != WaveformsLibrary {
					t.Fatal(err)
				}
				if string(got["PWV5"]) != tc.want || g.calls != tc.calls {
					t.Fatalf("PWV5 %q after %d calls, want %q after %d", got["PWV5"], g.calls, tc.want, tc.calls)
				}
				if tc.mode != WaveformsLibrary && string(got["PWV3"]) != "PWV3-generated" {
					t.Fatalf("PWV3 %q", got["PWV3"])
				}
			})
		}
	})
	t.Run("Cache", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			requests []string
		}{
			{name: "one-generation-per-track", requests: []string{"DAT", "EXT", "2EX", "EXT"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := &fakeGenerator{}
				l := &Library{Generator: g, Source: fake{tracks: []masterdb.Track{{FolderPath: "/music/one.mp3", ID: 7}}}, Waveforms: WaveformsGenerate}
				if err := l.Load(); err != nil {
					t.Fatal(err)
				}
				for _, ext := range tc.requests {
					if _, err := l.tags(7, ext); err != nil {
						t.Fatal(err)
					}
				}
				if g.calls != 1 {
					t.Fatalf("%d generations, want 1", g.calls)
				}
				reply, err := l.Handle(context.Background(), dbserver.Message{Args: []dbserver.Field{dbserver.Number(0), dbserver.Number(7), dbserver.Number(0x37565750), dbserver.Number(0x584532)}, Type: dbserver.TypeAnlzTag2EX})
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
			name     string
			playlist string
		}{
			{name: "wired", playlist: "Wired"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				testParity(t, lib, share, tc.playlist)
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

func testParity(t *testing.T, lib *masterdb.Library, share, playlist string) {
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
				if d := differing(gen[n], file[n]); d > 0 {
					t.Errorf("%s %s: %d of %d bytes differ from rekordbox's", track.Title, n, d, len(file[n]))
				}
			}
		}
	}
}
