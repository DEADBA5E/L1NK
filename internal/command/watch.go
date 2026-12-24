package command

import (
	"context"
	"fmt"
	"net"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/DEADBA5E/CDB/cli"

	"github.com/DEADBA5E/L1NK/nowplaying"
)

const browseTime = 3 * time.Second

func (t tool) watch() cli.Command {
	fl := cli.NewFlags("watch")
	addr := fl.String("addr", ":"+strconv.Itoa(nowplaying.DefaultPort), "ADDR|address to serve the feed on")
	advertise := fl.Bool("advertise", true, "advertise the feed over mDNS; -advertise=false turns it off")
	device := fl.Uint("device", 0, "N|player number to ask for track details as (default: the player's own,\nwhich CDJ-3000s answer)")
	iface := fl.String("interface", "", "NAME|network interface to find watchers on (default: all of them)")
	list := fl.Bool("list", false, "list the watchers found over mDNS and exit")
	name := fl.String("name", "", "NAME|name to advertise the feed under (default: this computer's)")
	var follow []string
	fl.Func("upstream", "ADDR|also show the decks another watcher sees, or auto for every watcher\nfound over mDNS; repeatable", func(v string) error {
		follow = append(follow, v)
		return nil
	})
	return cli.Command{
		About: `Serve what each deck is playing, with full-size cover art, to any device on the network,
without joining the link:

  GET /api/decks     every deck and the focus deck, as JSON
  GET /api/events    the same as server-sent events: snapshot, deck, focus, gone
  GET /art/{hash}    cover art by content hash

Players only send their full status to devices on the link, so this sees beats, tempo and
the players themselves. For track IDs, on-air and play state, use "l1nk serve -watch", or
follow one that does with -upstream.`,
		Flags: fl,
		Run: func(ctx context.Context, _ []string) error {
			if *list {
				return t.list(ctx, *iface)
			}
			if *device > 0xff {
				return cli.UsageError("watch: -device must be at most 255")
			}
			if *name == "" {
				*name = hostname()
			}
			w := nowplaying.NewWatcher(*name, byte(*device), t.log)
			w.Addr, w.Advertise, w.Follow, w.Interface, w.Version = *addr, *advertise, follow, *iface, version()
			return stopped(ctx, w.Run(ctx))
		},
		Summary: "Serve what each deck is playing",
	}
}

func (t tool) list(ctx context.Context, name string) error {
	var ifaces []net.Interface
	if name != "" {
		i, err := net.InterfaceByName(name)
		if err != nil {
			return err
		}
		ifaces = []net.Interface{*i}
	}
	ctx, cancel := context.WithTimeout(ctx, browseTime)
	defer cancel()
	return nowplaying.Browse(ctx, ifaces, func(p nowplaying.Peer) {
		fmt.Fprintf(t.out, "%s\t%s\trole=%s version=%s api=%s\n", p.Name, p.Addr, p.Role, p.Version, p.API)
	})
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
