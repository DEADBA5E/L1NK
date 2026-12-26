package oracle_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/DEADBA5E/L1NK/oracle"
)

const probeWidth = 3

func TestRekordbox(t *testing.T) {
	if testing.Short() {
		t.Skip("probes a running rekordbox")
	}
	host, db := os.Getenv("L1NK_REKORDBOX"), os.Getenv("L1NK_MASTERDB")
	if host == "" || db == "" {
		t.Skip("set L1NK_REKORDBOX to a computer running rekordbox in LINK mode and L1NK_MASTERDB to its master.db")
	}
	t.Run("Probe", func(t *testing.T) {
		for _, tc := range []struct {
			device   byte
			name     string
			playlist string
		}{
			{device: 1, name: "player1", playlist: "Wired"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rb, err := dbserver.Dial(host, tc.device, 10*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				want := oracle.Probe(rb, tc.device, tc.playlist, probeWidth)
				_ = rb.Close()
				home, err := os.UserHomeDir()
				if err != nil {
					t.Fatal(err)
				}
				share := os.Getenv("L1NK_SHARE")
				if share == "" {
					share = filepath.Join(home, masterdb.DefaultShare)
				}
				local, port, stop, err := oracle.Serve(context.Background(), db, share)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := stop(); err != nil {
						t.Error(err)
					}
				}()
				c, err := dbserver.DialQuery(local, port, tc.device, 10*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				diffs, excused := oracle.Diff(want, oracle.Probe(c, tc.device, tc.playlist, probeWidth))
				for _, d := range excused {
					t.Logf("known: %s: %s", d.Key, d.Detail)
				}
				for _, d := range diffs {
					t.Errorf("%s: %s", d.Key, d.Detail)
				}
				t.Logf("%d requests, %d differences, %d known", len(want), len(diffs), len(excused))
			})
		}
	})
}
