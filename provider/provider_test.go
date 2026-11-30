package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/provider/pb"
	"github.com/cockroachdb/errors"
	goplugin "github.com/hashicorp/go-plugin"
)

type fake struct{}

func (fake) Close() error { return nil }

func (fake) Fetch(_ context.Context, trackID, dir string) (string, error) {
	if trackID == "missing" {
		return "", errors.New("no such track")
	}
	if trackID == "escape" {
		return "../escape.flac", nil
	}
	return trackID + ".flac", os.WriteFile(filepath.Join(dir, trackID+".flac"), []byte("fLaC"), 0o644)
}

func (fake) Info(context.Context) (Info, error) { return Info{Name: "fake", Version: "v1"}, nil }

func (fake) Playlists(context.Context) ([]Playlist, error) {
	return []Playlist{{Created: time.Unix(1700000000, 0).UTC(), ID: "p1", Name: "Set", Tracks: 2}}, nil
}

func (fake) Tracks(context.Context, string) ([]Track, error) {
	return []Track{{Artist: "Barker", Duration: 240 * time.Second, ID: "t1", Number: 3, Title: "Reframing", Year: 2019}}, nil
}

func connect(t *testing.T) Provider {
	t.Helper()
	c, s := goplugin.TestPluginGRPCConn(t, false, map[string]goplugin.Plugin{pluginName: &grpcPlugin{impl: fake{}}})
	t.Cleanup(func() { _ = c.Close(); s.Stop() })
	raw, err := c.Dispense(pluginName)
	if err != nil {
		t.Fatal(err)
	}
	return &client{path: "fake", rpc: raw.(pb.ProviderClient)}
}

func TestProvider(t *testing.T) {
	t.Run("Within", func(t *testing.T) {
		for _, tc := range []struct {
			file string
			name string
			ok   bool
		}{
			{file: "1.flac", name: "name", ok: true},
			{file: "../1.flac", name: "parent", ok: false},
			{file: "a/1.flac", name: "subdir", ok: false},
			{file: "", name: "empty", ok: false},
			{file: "..", name: "dotdot", ok: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := Within("/catalog/audio", tc.file); (err == nil) != tc.ok {
					t.Fatalf("Within(%q) = %v, want ok %v", tc.file, err, tc.ok)
				}
			})
		}
	})
	t.Run("Plugin", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			verify func(t *testing.T, p Provider)
		}{
			{name: "info", verify: func(t *testing.T, p Provider) {
				if i, err := p.Info(context.Background()); err != nil || i != (Info{Name: "fake", Version: "v1"}) {
					t.Fatalf("info %+v %v", i, err)
				}
			}},
			{name: "playlists", verify: func(t *testing.T, p Provider) {
				ps, err := p.Playlists(context.Background())
				if err != nil || len(ps) != 1 || ps[0].Name != "Set" || !ps[0].Created.Equal(time.Unix(1700000000, 0)) || !ps[0].Updated.IsZero() {
					t.Fatalf("playlists %+v %v", ps, err)
				}
			}},
			{name: "tracks", verify: func(t *testing.T, p Provider) {
				ts, err := p.Tracks(context.Background(), "p1")
				if err != nil || len(ts) != 1 || ts[0].Duration != 240*time.Second || ts[0].Number != 3 || ts[0].Year != 2019 {
					t.Fatalf("tracks %+v %v", ts, err)
				}
			}},
			{name: "fetch", verify: func(t *testing.T, p Provider) {
				dir := t.TempDir()
				file, err := p.Fetch(context.Background(), "t1", dir)
				if err != nil || file != "t1.flac" {
					t.Fatalf("fetch %q %v", file, err)
				}
			}},
			{name: "fetch-error", verify: func(t *testing.T, p Provider) {
				if _, err := p.Fetch(context.Background(), "missing", t.TempDir()); err == nil || err.Error() != "fake: no such track" {
					t.Fatalf("fetch error %v", err)
				}
			}},
			{name: "fetch-escape", verify: func(t *testing.T, p Provider) {
				if _, err := p.Fetch(context.Background(), "escape", t.TempDir()); err == nil {
					t.Fatal("fetch accepted a file outside its directory")
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.verify(t, connect(t)) })
		}
	})
}
