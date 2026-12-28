package command

import (
	"context"
	"io"
	"io/fs"
	"math"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/source"
	"github.com/cockroachdb/errors"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/feed"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

func (t tool) play() cli.Command {
	fl := cli.NewFlags("play")
	addr := fl.String("addr", ":"+strconv.Itoa(feed.DefaultPort), "ADDR|address to serve the feed on")
	advertise := fl.Bool("advertise", false, "advertise the feed over mDNS, so visuals and other watchers follow it")
	around := fl.Uint("around", 0, "N|play only the N beats before and after each cue point (default: whole tracks)")
	name := fl.String("name", "", "NAME|name of the feed (default: this computer's, with \" (play)\")")
	playlist := fl.String("playlist", "", "NAME|playlist to play (default: every track)")
	return cli.Command{
		About: `Try out visuals without players: a stand-in CDJ plays a library into a feed like the one of
"l1nk watch", over and over, with its beats, cue points and covers. It makes no sound, and
sends nothing to the players on the network.`,
		Args:    "[SRC]",
		Flags:   fl,
		MaxArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			if *name == "" {
				*name = hostname() + " (play)"
			}
			var cfg l1nk.Config
			closer, err := t.open(ctx, source.OrCurrent(args)[0], &cfg)
			if err != nil {
				return err
			}
			defer closer.Close()
			lib := &library.Library{FS: os.DirFS("/"), Share: cfg.Share, Source: cfg.Source}
			if lib.Source == nil && cfg.Export != "" && !strings.HasPrefix(cfg.Export, "nfs://") {
				src, err := export.Open(cfg.Export)
				if err != nil {
					return err
				}
				lib.FS, lib.Share, lib.Source = src.FS, src.Dir, src
			}
			if lib.Source == nil {
				return cli.UsageError("play: SRC must be a music folder, a .cdb library or an exported drive")
			}
			tracks, err := playable(lib.Source, *playlist)
			if err != nil {
				return err
			}
			if err := lib.Load(); err != nil {
				return err
			}
			w := feed.NewWatcher(*name, 0, t.log)
			w.Addr, w.Advertise, w.Version = *addr, *advertise, version()
			return stopped(ctx, rehearse(ctx, w, lib, &feed.Player{Around: int(*around), Trace: t.log, Tracks: tracks}))
		},
		Summary: "Play a library into the feed, without players",
	}
}

func playable(src library.Source, playlist string) ([]uint32, error) {
	var ids []uint32
	if playlist == "" {
		tracks, err := src.Tracks()
		for _, t := range tracks {
			ids = append(ids, t.ID)
		}
		return ids, err
	}
	playlists, err := src.Playlists()
	if err != nil {
		return nil, err
	}
	for _, p := range playlists {
		if p.Attribute == masterdb.AttributeFolder || !strings.EqualFold(p.Name, playlist) {
			continue
		}
		entries, err := src.Entries(p.ID)
		for _, e := range entries {
			ids = append(ids, e.ContentID)
		}
		return ids, err
	}
	return nil, errors.Newf("play: no playlist is named %q", playlist)
}

func rehearse(ctx context.Context, w *feed.Watcher, lib *library.Library, p *feed.Player) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	query, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.Wrap(err, "play")
	}
	defer query.Close()
	db, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.Wrap(err, "play")
	}
	defer db.Close()
	// ! A port query that answers 0xffff means the dbserver isn't ready.
	if db.Addr().(*net.TCPAddr).Port == math.MaxUint16 {
		query, db = db, query
	}
	served := make(chan error, 1)
	go func() {
		served <- (&dbserver.Server{Device: l1nk.FirstCDJ, Handler: lib}).Serve(ctx, query, db)
		cancel()
	}()
	p.Addr, p.QueryPort = netip.AddrFrom4([4]byte{127, 0, 0, 1}), query.Addr().(*net.TCPAddr).Port
	w.Play, w.Resolver.QueryPort = p, p.QueryPort
	w.Resolver.Mount = func(context.Context, feed.Media) (fs.FS, io.Closer, error) { return lib.FS, nil, nil }
	err = w.Run(ctx)
	cancel()
	if serr := <-served; err == nil {
		err = serr
	}
	return err
}
