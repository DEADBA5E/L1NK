package catalog_test

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/catalog"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/provider"
	"github.com/cockroachdb/errors"
)

type fakeProvider struct {
	fail    string
	fetched map[string]int
}

func (*fakeProvider) Close() error { return nil }

func (p *fakeProvider) Fetch(_ context.Context, id, dir string) (string, error) {
	if id == p.fail {
		return "", errors.New("unavailable")
	}
	p.fetched[id]++
	return "track.flac", os.WriteFile(filepath.Join(dir, "track.flac"), []byte("audio "+id), 0o644)
}

func (*fakeProvider) Info(context.Context) (provider.Info, error) {
	return provider.Info{Name: "fake"}, nil
}

func (*fakeProvider) Playlists(context.Context) ([]provider.Playlist, error) {
	return []provider.Playlist{
		{Created: time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC), ID: "old", Name: "Set"},
		{Created: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), ID: "new", Name: "Set"},
		{Created: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), ID: "other", Name: "Hi-Fi"},
	}, nil
}

func (*fakeProvider) Tracks(_ context.Context, id string) ([]provider.Track, error) {
	if id != "new" {
		return nil, errors.Newf("unexpected playlist %s", id)
	}
	return []provider.Track{
		{Album: "Utility", Artist: "Barker", Duration: 240 * time.Second, ID: "t1", Title: "Reframing"},
		{Album: "Fantasy", Artist: "Anthony Naples", Duration: 338 * time.Second, ID: "t2", Title: "Scanners"},
		{Album: "Utility", Artist: "Barker", Duration: 240 * time.Second, ID: "t1", Title: "Reframing"},
		{Artist: "Nobody", ID: "../escape", Title: "Escape"},
	}, nil
}

func tag(name string, body ...byte) []byte {
	b := make([]byte, 12, 12+len(body))
	copy(b, name)
	binary.BigEndian.PutUint32(b[4:], 12)
	binary.BigEndian.PutUint32(b[8:], uint32(12+len(body)))
	return append(b, body...)
}

type fakeAnalyzer struct{}

func (fakeAnalyzer) Analyze(context.Context, string) (*catalog.Analysis, error) {
	tags := map[string][]byte{}
	for _, n := range []string{"PQTZ", "PQT2", "PSSI", "PWAV", "PWV2", "PWV3", "PWV4", "PWV5", "PWV6", "PWV7", "PWVC"} {
		tags[n] = tag(n, 1, 2, 3)
	}
	return &catalog.Analysis{BPM: 11200, Cues: []catalog.Cue{{InMsec: 1000, Kind: 1}}, Key: "Bm", Tags: tags}, nil
}

func TestCatalog(t *testing.T) {
	t.Run("Choose", func(t *testing.T) {
		ps, _ := (&fakeProvider{}).Playlists(context.Background())
		for _, tc := range []struct {
			match string
			name  string
			want  string
		}{
			{match: "set", name: "newest-word", want: "new"},
			{match: "old", name: "id", want: "old"},
			{match: "hi fi", name: "words", want: "other"},
			{match: "acid", name: "none", want: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p, err := catalog.Choose(ps, tc.match)
				if (err != nil) != (tc.want == "") || p.ID != tc.want {
					t.Fatalf("Choose(%q) = %q, %v; want %q", tc.match, p.ID, err, tc.want)
				}
			})
		}
	})
	t.Run("Sync", func(t *testing.T) {
		for _, tc := range []struct {
			fail   string
			name   string
			tracks int
		}{
			{name: "all", tracks: 3},
			{fail: "t2", name: "partial", tracks: 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				c, err := catalog.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				p := &fakeProvider{fail: tc.fail, fetched: map[string]int{}}
				s := catalog.Sync{Analyzer: fakeAnalyzer{}, Match: "set", Name: "fake", Provider: p, Workers: 2}
				pl, err := c.Sync(context.Background(), s)
				if err == nil || len(pl.Tracks) != tc.tracks || pl.Name != "Set" || pl.Tracks[0] != pl.Tracks[len(pl.Tracks)-1] {
					t.Fatalf("sync %+v %v", pl, err)
				}
				reopened, err := catalog.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := reopened.Sync(context.Background(), s); err == nil || p.fetched["t1"] != 1 {
					t.Fatalf("resync fetched t1 %d times: %v", p.fetched["t1"], err)
				}
				l := &library.Library{Share: reopened.Dir, Source: reopened}
				if err := l.Load(); err != nil {
					t.Fatal(err)
				}
				if tracks, playlists := l.Counts(); tracks != tc.tracks-1 || playlists != 1 || len(l.Files()) != tc.tracks-1 {
					t.Fatalf("library %d tracks, %d playlists", tracks, playlists)
				}
				ts, _ := reopened.Tracks()
				audio := map[string]bool{}
				for _, tr := range ts {
					b, err := os.ReadFile(tr.FolderPath)
					if err != nil {
						t.Fatal(err)
					}
					audio[string(b)] = true
				}
				if len(audio) != len(ts) {
					t.Fatalf("%d tracks share %d audio files", len(ts), len(audio))
				}
				cues, _ := reopened.AllCues(ts[0].ID)
				if ts[0].BPM != 11200 || ts[0].Key.Name != "Bm" || ts[0].FileType != 5 || len(cues) != 1 || cues[0].OutMsec != -1 {
					t.Fatalf("track %+v cues %+v", ts[0], cues)
				}
				dat := filepath.Join(reopened.Dir, filepath.FromSlash(ts[0].AnalysisDataPath))
				for ext, want := range map[string]int{".2EX": 3, ".DAT": 3, ".EXT": 6} {
					b, err := os.ReadFile(dat[:len(dat)-4] + ext)
					if err != nil || string(b[:4]) != "PMAI" || int(binary.BigEndian.Uint32(b[8:])) != len(b) || len(b) != 28+want*15 {
						t.Fatalf("%s: %d bytes, %v", ext, len(b), err)
					}
				}
			})
		}
	})
}
