package command

import (
	"context"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/DEADBA5E/CDB/cli"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/feed"
	"github.com/DEADBA5E/L1NK/internal/nic"
)

const browseTime = 3 * time.Second

func (t tool) watch() cli.Command {
	fl := cli.NewFlags("watch")
	attached := fl.Bool("attached", false, "stop when standard input closes, for apps that run l1nk themselves")
	addr := fl.String("addr", ":"+strconv.Itoa(feed.DefaultPort), "ADDR|address to serve the feed on")
	advertise := fl.Bool("advertise", true, "advertise the feed over mDNS; -advertise=false turns it off")
	device := fl.Uint("device", 0, "N|player number to ask for track details as (default: the player's own,\nwhich CDJ-3000s answer)")
	discovery := fl.String("discovery", "", "ADDR|address to listen for players on with -link, such as the network's\nbroadcast address when rekordbox is running too")
	iface := fl.String("interface", "", "NAME|network interface for -link and to find watchers on (default: the one\nthe first player is heard on, and all of them)")
	link := fl.Bool("link", false, "join the link with no library, so the feed has track IDs, on-air and play state")
	list := fl.Bool("list", false, "list the watchers found over mDNS and exit")
	mode := choose(fl, "mode", "cdj", "how to join with -link: cdj, or rekordbox for an OMNIS-DUO", map[string]l1nk.Mode{"cdj": l1nk.ModeCDJ, "rekordbox": l1nk.ModeRekordbox}, "cdj", "rekordbox")
	name := fl.String("name", "", "NAME|name to advertise the feed under (default: this computer's)")
	number := fl.Uint("number", 0, "N|device number to use with -link instead of the first free one")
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
  GET /waveform/{hash}
                     waveform overview: the red, green and blue of each column, up to 127
  GET /play          visuals that follow the decks, from https://deadv1z.com

Players only send their full status to devices on the link, so a passive watch sees beats,
tempo and the players themselves. Use -link to join the link with no library, which also
brings track IDs, on-air and play state, or follow a watcher that did with -upstream.`,
		Flags: fl,
		Run: func(ctx context.Context, _ []string) error {
			if *list {
				return t.list(ctx, *iface)
			}
			if *device > 0xff {
				return cli.UsageError("watch: -device must be at most 255")
			}
			if *link {
				if err := checkNumber("watch", mode.value, *number); err != nil {
					return err
				}
			}
			if *name == "" {
				*name = hostname()
			}
			w := feed.NewWatcher(*name, byte(*device), t.log)
			w.Addr, w.Advertise, w.Follow, w.Interface, w.Version = *addr, *advertise, follow, *iface, version()
			if *link {
				w.Join = &l1nk.Config{DiscoveryAddr: *discovery, Interface: *iface, Mode: mode.value, Name: *name, Number: byte(*number)}
			}
			if *attached {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				go func() {
					_, _ = io.Copy(io.Discard, t.in)
					cancel()
				}()
			}
			return stopped(ctx, w.Run(ctx))
		},
		Summary: "Serve what each deck is playing",
	}
}

func (t tool) list(ctx context.Context, name string) error {
	ifaces := nic.Multicast()
	if name != "" {
		i, err := nic.ByName(name)
		if err != nil {
			return err
		}
		ifaces = []net.Interface{*i}
	}
	ctx, cancel := context.WithTimeout(ctx, browseTime)
	defer cancel()
	return feed.Browse(ctx, ifaces, func(p feed.Peer) {
		fmt.Fprintf(t.out, "%s\t%s\trole=%s version=%s api=%s\n", p.Name, p.Addr, p.Role, p.Version, p.API)
	})
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
