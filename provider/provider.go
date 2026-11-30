package provider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
)

const (
	EnvPath = "L1NK_PLUGIN_PATH"
	Prefix  = "l1nk-provider-"
)

var ErrNotFound = errors.New("provider: no such provider")

type Info struct {
	Name    string
	Version string
}

type Playlist struct {
	Created time.Time
	ID      string
	Name    string
	Tracks  int
	Updated time.Time
}

type Track struct {
	Album    string
	Artist   string
	Artwork  string
	Duration time.Duration
	ID       string
	ISRC     string
	Label    string
	Number   int
	Title    string
	Year     int
}

type Provider interface {
	Close() error
	Fetch(ctx context.Context, trackID, dir string) (string, error)
	Info(ctx context.Context) (Info, error)
	Playlists(ctx context.Context) ([]Playlist, error)
	Tracks(ctx context.Context, playlistID string) ([]Track, error)
}

func dirs() []string {
	ds := filepath.SplitList(os.Getenv(EnvPath))
	if exe, err := os.Executable(); err == nil {
		ds = append(ds, filepath.Dir(exe))
	}
	return append(ds, filepath.SplitList(os.Getenv("PATH"))...)
}

func Find(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return "", errors.Mark(errors.Newf("provider: %q is not a provider name", name), ErrNotFound)
	}
	for _, d := range dirs() {
		if d == "" {
			continue
		}
		if p, err := exec.LookPath(filepath.Join(d, Prefix+name)); err == nil {
			return filepath.Abs(p)
		}
	}
	return "", errors.Mark(errors.Newf("provider: no %s%s in $%s, next to this program or on $PATH", Prefix, name, EnvPath), ErrNotFound)
}

func Within(dir, file string) (string, error) {
	if file == "" || file != filepath.Base(file) || file == "." || file == ".." || strings.ContainsAny(file, `/\`) {
		return "", errors.Newf("provider: fetched file %q is not a name inside %s", file, dir)
	}
	return filepath.Join(dir, file), nil
}
