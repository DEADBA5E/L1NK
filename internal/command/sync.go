package command

import (
	"context"
	"fmt"
	"strings"

	"github.com/DEADBA5E/CDB/cli"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/L1NK/catalog"
	"github.com/DEADBA5E/L1NK/provider"
)

const syncWorkers = 4

type syncSpec struct {
	match    string
	provider string
}

func (t tool) sync() cli.Command {
	fl := cli.NewFlags("sync")
	assets := fl.String("assets", "", "DIR|DEADBEA7 asset pack that analyzes the tracks (default: deadbea7-assets\nin L1NK's settings folder)")
	out := fl.String("o", "", "DIR|catalog to save in (default: catalog in L1NK's settings folder)")
	return cli.Command{
		About: `Download playlists from a streaming provider into a catalog and analyze their tracks, for
"l1nk serve" to serve without rekordbox. PLAYLIST is a provider's playlist ID, or words of
its name: the newest playlist whose name has all of them.`,
		Args:    "PROVIDER:PLAYLIST...",
		Flags:   fl,
		MinArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			var specs []syncSpec
			for _, arg := range args {
				name, match, ok := strings.Cut(arg, ":")
				if !ok || name == "" || match == "" {
					return cli.UsageError("sync: %q is not PROVIDER:PLAYLIST", arg)
				}
				specs = append(specs, syncSpec{match: match, provider: name})
			}
			dir, pack := *out, *assets
			if dir == "" {
				dir = support("catalog")
			}
			if pack == "" {
				pack = support("deadbea7-assets")
			}
			if dir == "" || pack == "" {
				return cli.UsageError("sync: no settings folder on this computer; give -o and -assets")
			}
			c, err := catalog.Open(dir)
			if err != nil {
				return err
			}
			if err := t.syncAll(ctx, c, specs, &catalog.DEADBEA7{Assets: pack}); err != nil {
				return err
			}
			fmt.Fprintln(t.out, c.Dir)
			return nil
		},
		Summary: "Download and analyze streaming playlists",
	}
}

func (t tool) syncAll(ctx context.Context, c *catalog.Catalog, specs []syncSpec, a catalog.Analyzer) error {
	providers := map[string]provider.Provider{}
	defer func() {
		for _, p := range providers {
			_ = p.Close()
		}
	}()
	var failed []string
	for _, s := range specs {
		p, ok := providers[s.provider]
		if !ok {
			var err error
			if p, err = provider.Open(s.provider); err != nil {
				failed = append(failed, err.Error())
				continue
			}
			providers[s.provider] = p
		}
		pl, err := c.Sync(ctx, catalog.Sync{Analyzer: a, Match: s.match, Name: s.provider, Provider: p, Trace: t.log, Workers: syncWorkers})
		if err != nil {
			failed = append(failed, err.Error())
		}
		if pl.ID != 0 {
			t.log(fmt.Sprintf("synced %s playlist %q: %d tracks", s.provider, pl.Name, len(pl.Tracks)))
		}
	}
	if len(failed) > 0 {
		return errors.Newf("sync: %s", strings.Join(failed, "; "))
	}
	return nil
}
