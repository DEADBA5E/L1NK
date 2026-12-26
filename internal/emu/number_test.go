//go:build darwin || linux

package emu_test

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/internal/emu"
)

var names = map[byte]string{17: "Alpha", 18: "Bravo", 41: "Charlie", 42: "Delta", 43: "Echo", 44: "Foxtrot"}

func numbers() []byte { return []byte{17, 18, 41, 42, 43, 44} }

// ! A player that meets several sources at once may drop some, so they join it one by one.
const (
	apart  = 2 * time.Second
	linked = 17 * time.Second
)

func fixed(n byte) string { return fmt.Sprintf("-mode cdj -name %s -number %d", names[n], n) }

func TestNumbers(t *testing.T) {
	if testing.Short() {
		t.Skip("boots emulated players")
	}
	e := emulator(t)
	link := library(t)

	t.Run("Supported", func(t *testing.T) {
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
				volumes := emu.Volumes{Link: link}
				for i, n := range numbers() {
					volumes.L1NKs = append(volumes.L1NKs, emu.L1NK{After: linked + time.Duration(i)*apart, Flags: fixed(n)})
				}
				d, err := boot(t, e, tc.target, volumes)
				if err != nil {
					t.Fatal(err)
				}
				for _, n := range tc.target.Numbers {
					d.Source(t, names[n])
					d.Category(t, "ARTIST")
					d.AwaitRows(t, row("Artist"), "Artist 001")
				}
				listed := d.Sources(t)
				for _, n := range numbers() {
					if !slices.Contains(tc.target.Numbers, n) && listed.Has(names[n]) {
						t.Errorf("lists a source on %d", n)
					}
				}
			})
		}
	})

	t.Run("Assigned", func(t *testing.T) {
		for _, tc := range []struct {
			mode   string
			name   string
			taken  byte
			target emu.Target
			want   []int
		}{
			{mode: "cdj", name: "cdj-3000", taken: 17, target: emu.CDJ3000, want: []int{18, 41}},
			{mode: "cdj", name: "cdj-3000-aux", taken: 17, target: emu.CDJ3000Aux, want: []int{18, 41}},
			{mode: "rekordbox", name: "omnis-duo-1.23", taken: 41, target: emu.OmnisDuov123, want: []int{42, 43}},
			{mode: "rekordbox", name: "omnis-duo-2.00", taken: 41, target: emu.OmnisDuov200, want: []int{42, 43}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				automatic := []string{"Golf", "Hotel"}
				volumes := emu.Volumes{L1NKs: []emu.L1NK{{Flags: fixed(tc.taken)}}, Link: link}
				for _, name := range automatic {
					volumes.L1NKs = append(volumes.L1NKs, emu.L1NK{After: linked, Flags: "-mode " + tc.mode + " -name " + name})
				}
				d, err := boot(t, e, tc.target, volumes)
				if err != nil {
					t.Fatal(err)
				}
				var got []int
				for _, name := range automatic {
					d.Source(t, name)
					serving := regexp.MustCompile(`as ` + name + ` on .*device number (\d+)$`)
					n, err := strconv.Atoi(serving.FindStringSubmatch(d.Log(t, serving))[1])
					if err != nil {
						t.Fatal(err)
					}
					got = append(got, n)
				}
				if slices.Sort(got); !slices.Equal(got, tc.want) {
					t.Errorf("picked %d, want %d", got, tc.want)
				}
				d.Source(t, names[tc.taken])
			})
		}
	})
}
