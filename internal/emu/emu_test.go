//go:build darwin || linux

package emu_test

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/internal/emu"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/DEADBA5E/L1NK/masterdb/masterdbtest"
)

const (
	stopBefore = 5 * time.Second
	tracks     = 60
)

func numbered(kind string, i int) string { return fmt.Sprintf("%s %03d", kind, i) }

// ! library is a rekordbox collection whose tracks each have their own artist and album, but share the rest, so
// ! every other category has a single row that leads to all of them.
func library(t *testing.T) string {
	t.Helper()
	keys := []string{"Abm", "B", "Ebm", "F#"}
	add := []string{
		`INSERT INTO djmdGenre (ID, Name) VALUES ('1', 'House')`,
		`INSERT INTO djmdLabel (ID, Name) VALUES ('1', 'Ours')`,
		`INSERT INTO djmdArtist (ID, Name) VALUES ('1001', 'Origin'), ('1002', 'Remixer')`,
	}
	for i, k := range keys {
		add = append(add, fmt.Sprintf(`INSERT INTO djmdKey (ID, ScaleName) VALUES ('%d', '%s')`, i+1, k))
	}
	for i, c := range masterdb.DefaultColors {
		add = append(add, fmt.Sprintf(`INSERT INTO djmdColor (ID, Commnt, SortKey) VALUES ('%d', '%s', %d)`, c.ID, c.Comment, i+1))
	}
	for _, c := range masterdb.DefaultCategories {
		add = append(add, fmt.Sprintf(`INSERT INTO djmdMenuItems (ID, Class, Name) VALUES ('%d', %d, '%s')`, c.ID, c.Class, c.Name),
			fmt.Sprintf(`INSERT INTO djmdCategory (ID, MenuItemID, Seq, Disable) VALUES ('%[1]d', '%[1]d', %[2]d, 0)`, c.ID, c.Seq))
	}
	for i := 1; i <= tracks; i++ {
		add = append(add,
			fmt.Sprintf(`INSERT INTO djmdArtist (ID, Name) VALUES ('%d', '%s')`, i, numbered("Artist", i)),
			fmt.Sprintf(`INSERT INTO djmdAlbum (ID, Name) VALUES ('%d', '%s')`, i, numbered("Album", i)),
			fmt.Sprintf(`INSERT INTO djmdPlaylist (ID, Seq, Name, Attribute, ParentID) VALUES ('%d', %d, '%s', 0, 'root')`, 1000+i, i, numbered("Playlist", i)),
			fmt.Sprintf(`INSERT INTO djmdSongPlaylist (ID, PlaylistID, ContentID, TrackNo) VALUES ('%d', '1001', '%d', %d)`, i, i, tracks+1-i),
			fmt.Sprintf(`INSERT INTO djmdContent (ID, FolderPath, Title, ArtistID, AlbumID, GenreID, BPM, Length, BitRate, Commnt, Rating, ReleaseYear, RemixerID,
				LabelID, OrgArtistID, KeyID, ColorID, ImagePath, AnalysisDataPath, FileSize, SampleRate, DateCreated, created_at, FileType, TrackNo)
				VALUES ('%[1]d', '/music/%[2]s.mp3', '%[2]s', '%[1]d', '%[1]d', '1', %[3]d, %[4]d, 320, '', 3, %[5]d, '1002', '1', '1001', '%[6]d', '1', '', '', 1, 44100, '', '2026-12-29 12:00:00.000 +00:00', 1, 1)`,
				i, numbered("Track", i), 9000+(tracks-i)*100, 180+i, 2010+i%2, i%len(keys)+1))
	}
	add = append(add,
		`INSERT INTO djmdHistory (ID, Seq, Name, Attribute, ParentID, created_at) VALUES ('1', 1, 'HISTORY A', 0, 'root', '2026-07-29'), ('2', 1, 'HISTORY B', 0, 'root', '2026-08-06')`,
		`INSERT INTO djmdSongHistory (ID, HistoryID, ContentID, TrackNo) VALUES ('1', '2', '7', 1)`,
		`INSERT INTO djmdHotCueBanklist (ID, Seq, Name, Attribute, ParentID) VALUES ('1', 1, 'Drops', 0, 'root')`,
		`INSERT INTO djmdSongHotCueBanklist (ID, HotCueBanklistID, ContentID, TrackNo, InMsec) VALUES ('1', '1', '8', 1, 1000)`,
	)
	dir := t.TempDir()
	masterdbtest.Create(t, dir, masterdb.Key, masterdbtest.Rounds, add...)
	return dir
}

func stick(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("tar", "xzf", filepath.Join("testdata", "stick.tar.gz"), "-C", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return dir
}

func emulator(t *testing.T) *emu.Emulator {
	t.Helper()
	checkout := os.Getenv("CDJ_EMULATOR")
	if checkout == "" {
		t.Skip("CDJ_EMULATOR doesn't name a cdj-nxs2-qemu checkout to browse L1NK on emulated CDJ-3000 and OMNIS-DUO players")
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
	e, err := emu.Open(checkout, dir)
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

func ordered(rank func(i int) int) []string {
	numbers := make([]int, tracks)
	for i := range numbers {
		numbers[i] = i + 1
	}
	slices.SortFunc(numbers, func(a, b int) int { return cmp.Compare(rank(a), rank(b)) })
	out := make([]string, tracks)
	for i, n := range numbers {
		out[i] = numbered("Track", n)
	}
	return out
}

type step struct{ log, shows, tap string }

// ! drills open one row after another in every category that leads to more than tracks. Each row of a menu but the
// ! first is only right if its request carried the rows chosen before it.
var drills = []struct {
	category string
	steps    []step
}{
	{category: "BPM", steps: []step{
		{log: "1006 ", shows: "91"}, {log: "1106 ", shows: "6%", tap: "91"}, {log: "1206 ", shows: "Track 059", tap: "0%"},
	}},
	{category: "GENRE", steps: []step{
		{log: "1001 ", shows: "House"}, {log: "1101 ", shows: "Artist 002", tap: "House"},
		{log: "1201 ", shows: "Album 002", tap: "Artist 002"}, {log: "1301 ", shows: "Track 002", tap: "Album 002"},
	}},
	{category: "RATING", steps: []step{{log: "1107 ", shows: "Track 001"}}},
	{category: "YEAR", steps: []step{
		{log: "1008 ", shows: "2010s"}, {log: "1108 ", shows: "2011", tap: "2010s"}, {log: "1208 ", shows: "Track 001", tap: "2011"},
	}},
	{category: "REMIXER", steps: []step{
		{log: "1602 ", shows: "Remixer"}, {log: "1702 ", shows: "Album 002", tap: "Remixer"}, {log: "1802 ", shows: "Track 002", tap: "Album 002"},
	}},
	{category: "LABEL", steps: []step{
		{log: "100a ", shows: "Ours"}, {log: "110a ", shows: "Artist 002", tap: "Ours"},
		{log: "120a ", shows: "Album 002", tap: "Artist 002"}, {log: "130a ", shows: "Track 002", tap: "Album 002"},
	}},
	{category: "O.ARTIST", steps: []step{
		{log: "1302 ", shows: "Origin"}, {log: "1402 ", shows: "Album 002", tap: "Origin"}, {log: "1502 ", shows: "Track 002", tap: "Album 002"},
	}},
	{category: "COLOR", steps: []step{{log: "100d ", shows: "Pink"}, {log: "110d ", shows: "Track 001", tap: "Pink"}}},
	{category: "TIME", steps: []step{{log: "1010 ", shows: "3 min"}, {log: "1110 ", shows: "Track 001", tap: "3 min"}}},
	{category: "BITRATE", steps: []step{{log: "1011 ", shows: "320"}, {log: "1111 ", shows: "Track 001", tap: "320"}}},
	{category: "FILE NAME", steps: []step{{log: "1013 ", shows: "Track 001.mp3"}}},
	{category: "HOT CUE", steps: []step{{log: `2001 \w+ 0 1 0`, shows: "Drops"}, {log: `2001 \w+ 1 0 `, shows: "Track 008", tap: "Drops"}}},
	{category: "KEY", steps: []step{
		{log: "1014 ", shows: "Abm"}, {log: "1114 ", shows: "Abm, B", tap: "Abm"}, {log: "1214 ", shows: "Track 001", tap: "Abm, B"},
	}},
	{category: "DATE ADDED", steps: []step{
		{log: "1708 ", shows: "2026"}, {log: "1808 ", shows: "12", tap: "2026"}, {log: "1908 ", shows: "29", tap: "12"}, {log: "1a08 ", shows: "Track 001", tap: "29"},
	}},
	{category: "HISTORY", steps: []step{{log: "1012 ", shows: "HISTORY A"}, {log: "1112 ", shows: "Track 007", tap: "HISTORY B"}}},
}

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
			{name: "cdj-3000-3.22", target: emu.CDJ3000v322},
			{name: "cdj-3000-3.30", target: emu.CDJ3000v330},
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
				d.AwaitRows(t, regexp.MustCompile(`^(Abm|B|Ebm|F#)$`), "Abm")
			})
		}
	})

	t.Run("Page", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target emu.Target
		}{
			{name: "cdj-3000-3.22", target: emu.CDJ3000v322},
			{name: "cdj-3000-3.30", target: emu.CDJ3000v330},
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
			{name: "cdj-3000-3.22", target: emu.CDJ3000v322},
			{name: "cdj-3000-3.30", target: emu.CDJ3000v330},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, "L1NK")
				d.Category(t, "TRACK")
				d.AwaitRows(t, row("Track"), "Track 001")
				for _, c := range []struct {
					label, log string
					order      func(i int) int
				}{
					{label: "BPM", log: `^db 1004 \w+ 4$`, order: func(i int) int { return -i }},
					{label: "KEY", log: `^db 1004 \w+ c$`, order: func(i int) int { return i%4*tracks + i }},
					{label: "TRACK", log: `^db 1004 \w+ [01]$`, order: func(i int) int { return i }},
				} {
					if !slices.Contains(d.Target.Columns, c.label) {
						continue
					}
					d.Column(t, c.label)
					d.AwaitLog(t, regexp.MustCompile(c.log))
					d.AwaitOrder(t, row("Track"), ordered(c.order), "Track 001")
				}
			})
		}
	})

	t.Run("Drill", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target emu.Target
		}{
			{name: "cdj-3000-3.22", target: emu.CDJ3000v322},
			{name: "cdj-3000-3.30", target: emu.CDJ3000v330},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, "L1NK")
				for _, c := range drills {
					if slices.Contains(d.Target.Lacks, c.category) {
						continue
					}
					d.Category(t, c.category)
					for _, s := range c.steps {
						if s.tap == "" {
							d.AwaitText(t, s.shows)
						} else {
							d.Open(t, s.tap, s.shows)
						}
						d.AwaitLog(t, regexp.MustCompile(`^db `+s.log))
					}
				}
			})
		}
	})

	t.Run("Stick", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target emu.Target
		}{
			{name: "cdj-3000-3.22", target: emu.CDJ3000v322},
			{name: "cdj-3000-3.30", target: emu.CDJ3000v330},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d := deck(t, tc.target)
				d.Source(t, "TESTSTICK")
				d.Category(t, "TRACK")
				d.AwaitRows(t, regexp.MustCompile(`Grid \d+`), "Grid 100")
			})
		}
	})
}
