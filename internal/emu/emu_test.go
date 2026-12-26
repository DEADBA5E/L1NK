//go:build darwin || linux

package emu_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/catalog"
	"github.com/DEADBA5E/L1NK/internal/emu"
)

var checkout = flag.String("emu", "", "run the player tests in this cdj-nxs2-qemu checkout")

const (
	stopBefore = 5 * time.Second
	tracks     = 60
)

func numbered(kind string, i int) string { return fmt.Sprintf("%s %03d", kind, i) }

func library(t *testing.T) string {
	t.Helper()
	keys := []string{"Am", "C", "Em", "G"}
	index := struct {
		Playlists []catalog.Playlist `json:"playlists"`
		Tracks    []catalog.Track    `json:"tracks"`
	}{}
	set := catalog.Playlist{ID: 1000, Name: numbered("Playlist", 1)}
	for i := 1; i <= tracks; i++ {
		id := uint32(i)
		index.Tracks = append(index.Tracks, catalog.Track{
			Album: numbered("Album", i), Artist: numbered("Artist", i), Audio: "audio.mp3", BPM: 9000 + (tracks-i)*100, BitRate: 320, FileType: 1,
			ID: id, Key: keys[i%len(keys)], Length: 60 + i, Remote: numbered("", i), Title: numbered("Track", i), Year: 1990 + i,
		})
		set.Tracks = append([]uint32{id}, set.Tracks...)
	}
	index.Playlists = append(index.Playlists, set)
	for i := 2; i <= tracks; i++ {
		index.Playlists = append(index.Playlists, catalog.Playlist{ID: 1000 + uint32(i), Name: numbered("Playlist", i), Tracks: []uint32{uint32(i)}})
	}
	b, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "anlz"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func stick(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("tar", "xzf", filepath.Join("..", "..", "export", "testdata", "export.tar.gz"), "-C", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return dir
}

func emulator(t *testing.T) *emu.Emulator {
	t.Helper()
	if *checkout == "" {
		t.Skip("run with -emu <cdj-nxs2-qemu checkout> to browse L1NK on emulated CDJ-3000 and OMNIS-DUO players")
	}
	dir, err := os.MkdirTemp("", "l1nk-emu-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("screens and logs are in %s", dir)
			return
		}
		_ = os.RemoveAll(dir)
	})
	e, err := emu.Open(*checkout, dir)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func boot(t *testing.T, e *emu.Emulator, target emu.Target, volumes emu.Volumes) (*emu.Deck, error) {
	t.Helper()
	d, err := e.Boot(target, volumes)
	if err != nil {
		return nil, err
	}
	t.Cleanup(d.Close)
	if deadline, ok := t.Deadline(); ok {
		time.AfterFunc(time.Until(deadline)-stopBefore, d.Close)
	}
	return d, nil
}

func decks(t *testing.T) func(*testing.T, emu.Target) *emu.Deck {
	t.Helper()
	e := emulator(t)
	volumes := emu.Volumes{Link: library(t), Stick: stick(t)}
	type booting struct {
		deck *emu.Deck
		err  error
		once sync.Once
	}
	var mu sync.Mutex
	booted := map[string]*booting{}
	return func(sub *testing.T, target emu.Target) *emu.Deck {
		sub.Helper()
		mu.Lock()
		b := booted[target.Model]
		if b == nil {
			b = &booting{}
			booted[target.Model] = b
		}
		mu.Unlock()
		b.once.Do(func() { b.deck, b.err = boot(t, e, target, volumes) })
		if b.err != nil {
			sub.Fatal(b.err)
		}
		return b.deck
	}
}

func row(kind string) *regexp.Regexp { return regexp.MustCompile(kind + ` \d{3}`) }

func TestPlayers(t *testing.T) {
	if testing.Short() {
		t.Skip("boots emulated players")
	}
	deck := decks(t)

	t.Run("Category", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target emu.Target
		}{
			{name: "cdj-3000", target: emu.CDJ3000},
			{name: "cdj-3000-aux", target: emu.CDJ3000Aux},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, "L1NK")
				for _, c := range []struct{ first, label, log, row string }{
					{first: "Album 001", label: "ALBUM", log: `^db 1003 `, row: "Album"},
					{first: "Track 001", label: "TRACK", log: `^db 1004 \w+ 0$`, row: "Track"},
					{first: "Playlist 001", label: "PLAYLIST", log: `^db 1105 \w+ 0 0 1$`, row: "Playlist"},
					{first: "Artist 001", label: "ARTIST", log: `^db 1002 `, row: "Artist"},
				} {
					d.Category(t, c.label)
					d.AwaitLog(t, regexp.MustCompile(c.log))
					rows := d.AwaitRows(t, row(c.row), c.first)
					for i, got := range rows {
						if want := numbered(c.row, i+1); got != want {
							t.Errorf("%s row %d is %q, want %q", c.label, i, got, want)
						}
					}
				}
				d.Category(t, "KEY")
				d.AwaitLog(t, regexp.MustCompile(`^db 1014 `))
				d.AwaitRows(t, regexp.MustCompile(`^(Am|C|Em|G)$`), "Am")
			})
		}
	})

	t.Run("Page", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target emu.Target
		}{
			{name: "cdj-3000", target: emu.CDJ3000},
			{name: "cdj-3000-aux", target: emu.CDJ3000Aux},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, "L1NK")
				for _, c := range []struct{ label, row string }{{label: "ARTIST", row: "Artist"}, {label: "TRACK", row: "Track"}} {
					d.Category(t, c.label)
					seen := d.AwaitRows(t, row(c.row), numbered(c.row, 1))
					for range tracks {
						if slices.Contains(seen, numbered(c.row, tracks)) {
							break
						}
						d.ScrollDown(t)
						seen = append(seen, d.Rows(t, row(c.row))...)
					}
					for i := 1; i <= tracks; i++ {
						if !slices.Contains(seen, numbered(c.row, i)) {
							t.Errorf("%s never listed %s", c.label, numbered(c.row, i))
						}
					}
				}
			})
		}
	})

	t.Run("Sort", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target emu.Target
		}{
			{name: "cdj-3000", target: emu.CDJ3000},
			{name: "cdj-3000-aux", target: emu.CDJ3000Aux},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, "L1NK")
				d.Category(t, "TRACK")
				d.AwaitRows(t, row("Track"), "Track 001")
				for _, c := range []struct{ first, label, log string }{
					{first: numbered("Track", tracks), label: "BPM", log: `^db 1004 \w+ 4$`},
					{first: "Track 004", label: "KEY", log: `^db 1004 \w+ c$`},
					{first: "Track 001", label: "TRACK", log: `^db 1004 \w+ [01]$`},
				} {
					if !slices.Contains(d.Target.Columns, c.label) {
						continue
					}
					d.Column(t, c.label)
					d.AwaitLog(t, regexp.MustCompile(c.log))
					d.AwaitRows(t, row("Track"), c.first)
				}
			})
		}
	})

	t.Run("Stick", func(t *testing.T) {
		for _, tc := range []struct {
			category string
			first    string
			name     string
			source   string
			target   emu.Target
		}{
			{category: "TRACK", first: "get it", name: "cdj-3000", source: "DigLab", target: emu.CDJ3000},
			{category: "TRACK", first: "get it", name: "cdj-3000-aux", source: "DigLab", target: emu.CDJ3000Aux},
			{category: "FOLDER", first: "mobygratis", name: "omnis-duo-1.23", source: "CDJ", target: emu.OmnisDuov123},
			{category: "FOLDER", first: "mobygratis", name: "omnis-duo-2.00", source: "CDJ", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, tc.source)
				d.Category(t, tc.category)
				d.AwaitRows(t, regexp.MustCompile(`get it|mobygratis`), tc.first)
			})
		}
	})
}
