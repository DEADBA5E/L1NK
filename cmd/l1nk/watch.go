package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/DEADBA5E/L1NK/nowplaying"
)

type watchFlags struct {
	addr      string
	advertise bool
	device    uint
	follow    []string
	iface     string
	name      string
}

func (w *watchFlags) register(fs *flag.FlagSet, prefix string) {
	host, _ := os.Hostname()
	fs.StringVar(&w.addr, prefix+"addr", ":"+strconv.Itoa(nowplaying.DefaultPort), "address the now-playing feed is served on: GET /api/decks, /api/events (SSE) and /art/{hash}")
	fs.BoolVar(&w.advertise, prefix+"advertise", true, "advertise the feed over mDNS as "+nowplaying.Service)
	fs.UintVar(&w.device, prefix+"device", 0, "device number to pose as when asking a dbserver for track metadata; 0 poses as the source player itself, which CDJ-3000s answer")
	fs.Func(prefix+"upstream", "another watcher to merge in the decks it sees itself (not ones it follows), as host:port, or auto for every "+nowplaying.Service+" watcher found over mDNS; repeatable", func(v string) error {
		w.follow = append(w.follow, v)
		return nil
	})
	fs.StringVar(&w.name, prefix+"name", host, "name the feed is advertised under")
}

func (w *watchFlags) watcher(iface string, trace func(string)) *nowplaying.Watcher {
	v := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		v = info.Main.Version
	}
	wt := nowplaying.NewWatcher(w.name, byte(w.device), trace)
	wt.Addr, wt.Advertise, wt.Follow, wt.Interface, wt.Version = w.addr, w.advertise, w.follow, iface, v
	return wt
}

func watch(args []string) {
	fs := flag.NewFlagSet("l1nk watch", flag.ExitOnError)
	var w watchFlags
	w.register(fs, "")
	iface := fs.String("interface", "", "network interface to advertise and browse for watchers on; all of them when empty")
	list := fs.Bool("list", false, "list the "+nowplaying.Service+" watchers found over mDNS for a few seconds, then exit")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Usage: l1nk watch [flags]

Watch the Pro DJ Link without joining it and serve what each deck is playing,
with full-size cover art, to any device on the network:

  GET /api/decks     every deck and the focus deck, as JSON
  GET /api/events    the same as server-sent events: snapshot, deck, focus, gone
  GET /art/{hash}    cover art by content hash

Players send their full status only to devices on the link, so a watcher on
its own sees beats, tempo and the players themselves. For track IDs, on-air
and play state, run it inside a serving L1NK with l1nk -watch, or follow one
that is with -upstream.

Flags:
`)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	trace := logEvent
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var ifaces []net.Interface
	if *iface != "" {
		i, err := net.InterfaceByName(*iface)
		if err != nil {
			fmt.Fprintln(os.Stderr, "l1nk:", err)
			os.Exit(2)
		}
		ifaces = []net.Interface{*i}
	}
	if *list {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := nowplaying.Browse(ctx, ifaces, func(p nowplaying.Peer) {
			fmt.Printf("%s\t%s\trole=%s version=%s api=%s\n", p.Name, p.Addr, p.Role, p.Version, p.API)
		}); err != nil {
			fmt.Fprintln(os.Stderr, "l1nk:", err)
			os.Exit(1)
		}
		return
	}
	if err := w.watcher(*iface, trace).Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "l1nk:", err)
		os.Exit(1)
	}
}

func logEvent(event string) {
	fmt.Fprintln(os.Stderr, time.Now().Format("15:04:05.000"), "l1nk:", event)
}
