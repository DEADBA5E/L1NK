//go:build darwin || linux

package emu_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/DEADBA5E/CDB/cdbtest"

	"github.com/DEADBA5E/L1NK/internal/emu"
)

// ! shared is CDB's shared library, with the index.json that the emulator looks for in a folder to serve.
func shared(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	db, err := cdbtest.Shared(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLibrary(t *testing.T) {
	if testing.Short() {
		t.Skip("boots emulated players")
	}
	e, volumes := emulator(t), emu.Volumes{Link: shared(t)}
	t.Run("Browse", func(t *testing.T) {
		for _, tc := range []struct {
			loads  bool
			name   string
			target emu.Target
		}{
			{loads: true, name: "cdj-3000-3.22", target: emu.CDJ3000v322},
			{loads: true, name: "cdj-3000-3.30", target: emu.CDJ3000v330},
			{name: "omnis-duo-1.23", target: emu.OmnisDuov123},
			{name: "omnis-duo-2.00", target: emu.OmnisDuov200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				d, err := boot(t, e, tc.target, volumes)
				if err != nil {
					t.Fatal(err)
				}
				d.Source(t, "L1NK")
				d.Category(t, "PLAYLIST")
				d.AwaitText(t, "Gigs")
				d.Open(t, "Gigs", "NYE")
				d.Open(t, "NYE", "No analysis")
				d.Category(t, "TRACK")
				d.AwaitRows(t, regexp.MustCompile(`Analysis wins|No analysis|Tags fill in`), "Analysis wins")
				for _, tempo := range []string{"128", "174", "90"} {
					d.AwaitText(t, tempo)
				}
				if tc.loads {
					d.Load(t, "QUANTIZE")
				}
			})
		}
	})
}
