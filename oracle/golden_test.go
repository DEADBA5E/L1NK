package oracle_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/DEADBA5E/L1NK/masterdb/masterdbtest"
	"github.com/DEADBA5E/L1NK/oracle"
)

const goldenWidth = 100

const hideCategories = "UPDATE djmdCategory SET Disable = 1 WHERE MenuItemID IN ('2', '3', '4', '8', '9', '10', '13', '14', '16', '22')"

func recorded(t *testing.T, file string) []oracle.Record {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []oracle.Record
	for dec := json.NewDecoder(z); dec.More(); {
		var r oracle.Record
		if err := dec.Decode(&r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func probed(t *testing.T, width int, changes ...string) []oracle.Record {
	t.Helper()
	collection, err := os.ReadFile("testdata/collection.sql")
	if err != nil {
		t.Fatal(err)
	}
	db := masterdbtest.Create(t, t.TempDir(), masterdb.Key, masterdbtest.Rounds, append([]string{string(collection)}, changes...)...)
	host, port, stop, err := oracle.Serve(context.Background(), db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	}()
	c, err := dbserver.DialQuery(host, port, 1, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	return oracle.Probe(c, 1, "Set", width)
}

// ! TestGolden compares L1NK with the answers rekordbox 7 gave for testdata/collection.sql, an invented collection.
func TestGolden(t *testing.T) {
	want, got := recorded(t, "testdata/rekordbox.jsonl.gz"), probed(t, goldenWidth)
	t.Run("Menu", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			requests []string
		}{
			{name: "album", requests: []string{"0x001003", "0x001103"}},
			{name: "artist", requests: []string{"0x001002", "0x001102", "0x001202"}},
			{name: "bitrate", requests: []string{"0x001011", "0x001111"}},
			{name: "bpm", requests: []string{"0x001006", "0x001106", "0x001206"}},
			{name: "color", requests: []string{"0x00100d", "0x00110d"}},
			{name: "date-added", requests: []string{"0x001708", "0x001808", "0x001908", "0x001a08"}},
			{name: "file-name", requests: []string{"0x001013"}},
			{name: "genre", requests: []string{"0x001001", "0x001101", "0x001201", "0x001301"}},
			{name: "hot-cue-bank", requests: []string{"0x002001", "0x002301"}},
			{name: "key", requests: []string{"0x001014", "0x001114", "0x001214"}},
			{name: "label", requests: []string{"0x00100a", "0x00110a", "0x00120a", "0x00130a"}},
			{name: "matching", requests: []string{"0x001017"}},
			{name: "original-artist", requests: []string{"0x001302", "0x001402", "0x001502"}},
			{name: "playlist", requests: []string{"0x001105"}},
			{name: "rating", requests: []string{"0x001007", "0x001107"}},
			{name: "remixer", requests: []string{"0x001602", "0x001702", "0x001802"}},
			{name: "root", requests: []string{"0x001000"}},
			{name: "search", requests: []string{"0x001300"}},
			{name: "sort", requests: []string{"0x001400"}},
			{name: "time", requests: []string{"0x001010", "0x001110"}},
			{name: "track", requests: []string{"0x001004"}},
			{name: "year", requests: []string{"0x001008", "0x001108", "0x001208"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				compare(t, want, got, func(r oracle.Record) bool { return slices.Contains(tc.requests, r.Request) })
			})
		}
	})
	t.Run("Data", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			requests []string
		}{
			{name: "analysis", requests: []string{"0x002204", "0x002504", "0x002904", "0x002c04", "0x002d04"}},
			{name: "artwork", requests: []string{"0x002003", "0x002103"}},
			{name: "cues", requests: []string{"0x002b04"}},
			{name: "metadata", requests: []string{"0x002002"}},
			{name: "track-info", requests: []string{"0x002102"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				compare(t, want, got, func(r oracle.Record) bool { return slices.Contains(tc.requests, r.Request) })
			})
		}
	})
	t.Run("All", func(t *testing.T) {
		for _, tc := range []struct {
			name string
		}{
			{name: "requests"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				compare(t, want, got, func(oracle.Record) bool { return true })
			})
		}
	})
}

func TestGoldenHidden(t *testing.T) {
	t.Run("Categories", func(t *testing.T) {
		for _, tc := range []struct {
			changes string
			file    string
			name    string
		}{
			{changes: hideCategories, file: "testdata/rekordbox-hidden.jsonl.gz", name: "hidden"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				compare(t, recorded(t, tc.file), probed(t, 0, tc.changes), func(oracle.Record) bool { return true })
			})
		}
	})
}

func compare(t *testing.T, want, got []oracle.Record, keep func(oracle.Record) bool) {
	t.Helper()
	want = slices.DeleteFunc(slices.Clone(want), func(r oracle.Record) bool { return !keep(r) })
	if len(want) == 0 {
		t.Fatal("nothing recorded")
	}
	diffs, _ := oracle.Diff(want, got)
	for _, d := range diffs {
		t.Errorf("%s: %s", d.Key, d.Detail)
	}
}
