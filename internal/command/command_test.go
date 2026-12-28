package command

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/cdbtest"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/cdbsource"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

func TestUsage(t *testing.T) {
	t.Run("args", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			name string
			want string
		}{
			{args: []string{"-interface", "en1"}, name: "old-flags", want: `unknown command "-interface"`},
			{args: []string{"serve", "a", "b"}, name: "two-sources", want: "want [SRC]"},
			{args: []string{"serve", "-mode", "encrypted"}, name: "mode", want: "want cdj, rekordbox"},
			{args: []string{"serve", "-cabinet", "certs", "-mode", "cdj"}, name: "cabinet-as-cdj", want: "can't be used with -mode cdj"},
			{args: []string{"serve", "-cabinet", "certs", "-number", "17"}, name: "cabinet-number", want: "-number must be 41 to 44"},
			{args: []string{"serve", "-color", "red"}, name: "color", want: "want blue, rgb, 3band"},
			{args: []string{"serve", "-number", "19"}, name: "cdj-number", want: "17, 18 or 41 to 44"},
			{args: []string{"serve", "-mode", "rekordbox", "-number", "17"}, name: "rekordbox-number", want: "-number must be 41 to 44"},
			{args: []string{"sync"}, name: "sync-nothing", want: "want PROVIDER:PLAYLIST..."},
			{args: []string{"sync", "tidal"}, name: "sync-no-playlist", want: `"tidal" is not PROVIDER:PLAYLIST`},
			{args: []string{"watch", "a"}, name: "watch-argument", want: `unexpected argument "a"`},
			{args: []string{"watch", "-link", "-number", "19"}, name: "watch-link-number", want: "17, 18 or 41 to 44"},
			{args: []string{"watch", "-link", "-interface", "en0", "-mode", "rekordbox", "-number", "17"}, name: "watch-link-rekordbox-number", want: "-number must be 41 to 44"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				if code := New(&stdout, &stderr).Run(t.Context(), tc.args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), tc.want) {
					t.Errorf("exit %d, stderr %q, want %q", code, stderr.String(), tc.want)
				}
			})
		}
	})
}

func TestWatch(t *testing.T) {
	t.Run("attached", func(t *testing.T) {
		in, app := io.Pipe()
		done := make(chan error, 1)
		go func() {
			quiet := tool{err: io.Discard, in: in, out: io.Discard}
			cmd := quiet.watch()
			if err := cmd.Flags.Parse([]string{"-addr", "127.0.0.1:0", "-advertise=false", "-attached"}); err != nil {
				done <- err
				return
			}
			done <- cmd.Run(t.Context(), nil)
		}()
		select {
		case err := <-done:
			t.Fatalf("stopped before its input closed: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		if err := app.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("still running after its input closed")
		}
	})
}

func TestPlay(t *testing.T) {
	t.Run("Playlist", func(t *testing.T) {
		src := &lists{playlists: []masterdb.Playlist{{Attribute: masterdb.AttributeFolder, ID: 1, Name: "House"}, {ID: 2, Name: "House", ParentID: 1}}}
		for _, tc := range []struct {
			name     string
			playlist string
			want     []uint32
		}{
			{name: "everything", want: []uint32{7, 8, 9}},
			{name: "in-a-folder-of-its-name", playlist: "House", want: []uint32{9, 7}},
			{name: "any-case", playlist: "hOUSE", want: []uint32{9, 7}},
			{name: "unknown", playlist: "Techno"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := playable(src, tc.playlist)
				if !slices.Equal(got, tc.want) || (err == nil) != (tc.want != nil) {
					t.Errorf("tracks %v %v, want %v", got, err, tc.want)
				}
			})
		}
	})
	t.Run("Collection", func(t *testing.T) {
		rekordbox := t.TempDir()
		if err := os.WriteFile(filepath.Join(rekordbox, "master.db"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := (tool{err: io.Discard, out: io.Discard}).play().Run(t.Context(), []string{rekordbox}); err == nil || !strings.Contains(err.Error(), "must be a music folder") {
			t.Fatalf("error %v", err)
		}
	})
	t.Run("Feed", func(t *testing.T) {
		if testing.Short() {
			t.Skip("analyzes a library")
		}
		music := t.TempDir()
		db, err := cdbtest.Shared(t.Context(), music)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		playing := make(chan struct{})
		var once sync.Once
		cmd := tool{err: tracer(func(line string) {
			if strings.Contains(line, "playing track") {
				once.Do(func() { close(playing) })
			}
		}), out: io.Discard}.play()
		if err := cmd.Flags.Parse([]string{"-addr", "127.0.0.1:0", "-playlist", "set"}); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Run(ctx, []string{music}) }()
		select {
		case err := <-done:
			t.Fatalf("stopped before playing: %v", err)
		case <-playing:
		case <-time.After(5 * time.Second):
			t.Fatal("nothing played")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("still running after it was stopped")
		}
	})
}

type lists struct {
	library.Source
	playlists []masterdb.Playlist
}

func (l *lists) Entries(id uint32) ([]masterdb.Entry, error) {
	if id == 1 {
		return nil, nil
	}
	return []masterdb.Entry{{ContentID: 9}, {ContentID: 7}}, nil
}

func (l *lists) Playlists() ([]masterdb.Playlist, error) { return l.playlists, nil }
func (l *lists) Tracks() ([]masterdb.Track, error) {
	return []masterdb.Track{{ID: 7}, {ID: 8}, {ID: 9}}, nil
}

type tracer func(string)

func (t tracer) Write(b []byte) (int, error) {
	t(string(b))
	return len(b), nil
}

func TestOpen(t *testing.T) {
	touch := func(names ...string) string {
		file := filepath.Join(names...)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}
	usb, stick, rekordbox, synced, music := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	touch(usb, "PIONEER", "rekordbox", "export.pdb")
	touch(stick, "PIONEER", "rekordbox", "exportLibrary.db")
	master := touch(rekordbox, "master.db")
	touch(synced, "index.json")
	touch(synced, "anlz", "1.DAT")
	touch(music, "index.json")
	lib := filepath.Join(music, "music.cdb")
	db, err := cdb.Open(t.Context(), lib)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	quiet := tool{err: io.Discard, out: io.Discard}
	t.Run("source", func(t *testing.T) {
		for _, tc := range []struct {
			check func(l1nk.Config) bool
			name  string
			src   string
		}{
			{check: func(c l1nk.Config) bool { return c.Export == usb && c.Source == nil }, name: "export", src: usb},
			{check: func(c l1nk.Config) bool { return c.Export == stick && c.Source == nil }, name: "OneLibrary-export", src: stick},
			{check: func(c l1nk.Config) bool { return c.Export == "nfs://10.0.0.1/C" }, name: "player", src: "nfs://10.0.0.1/C"},
			{check: func(c l1nk.Config) bool { return c.DB == master && c.Share == filepath.Join(rekordbox, "share") }, name: "rekordbox", src: rekordbox},
			{check: func(c l1nk.Config) bool { return c.DB == master && c.Share == filepath.Join(rekordbox, "share") }, name: "master.db", src: master},
			{check: func(c l1nk.Config) bool { return c.Share == synced && c.Waveforms == library.WaveformsLibrary }, name: "catalog", src: synced},
			{check: func(c l1nk.Config) bool { _, ok := c.Source.(*cdbsource.Source); return ok }, name: "library", src: lib},
			{check: func(c l1nk.Config) bool { _, ok := c.Source.(*cdbsource.Source); return ok }, name: "folder", src: music},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var cfg l1nk.Config
				c, err := quiet.open(t.Context(), tc.src, &cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				if !tc.check(cfg) {
					t.Errorf("config %+v", cfg)
				}
			})
		}
	})
	t.Run("nothing-there", func(t *testing.T) {
		if _, err := quiet.open(t.Context(), t.TempDir(), &l1nk.Config{}); err == nil || !strings.Contains(err.Error(), "deadbea7 analyze") {
			t.Errorf("error %v", err)
		}
	})
}

func TestScope(t *testing.T) {
	music := t.TempDir()
	db, err := cdbtest.Shared(t.Context(), music)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	quiet := tool{err: io.Discard, out: io.Discard}
	t.Run("serve", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			playlists []string
			src       string
			tracks    []string
		}{
			{name: "everything", playlists: []string{"Gigs", "NYE", "Set"}, tracks: []string{"Analysis wins", "No analysis", "Tags fill in"}},
			{name: "folder", playlists: []string{"Gigs", "NYE"}, src: "Techno", tracks: []string{"No analysis"}},
			{name: "file", playlists: []string{"Set"}, src: "House/two.wav", tracks: []string{"Tags fill in"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var cfg l1nk.Config
				c, err := quiet.open(t.Context(), filepath.Join(music, tc.src), &cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				var playlists, tracks []string
				found, _ := cfg.Source.Tracks()
				for _, track := range found {
					tracks = append(tracks, track.Title)
				}
				lists, _ := cfg.Source.Playlists()
				for _, list := range lists {
					playlists = append(playlists, list.Name)
				}
				slices.Sort(playlists)
				slices.Sort(tracks)
				if !slices.Equal(playlists, tc.playlists) || !slices.Equal(tracks, tc.tracks) {
					t.Errorf("playlists %q, tracks %q", playlists, tracks)
				}
			})
		}
	})
}
