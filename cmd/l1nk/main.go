package main

import (
	"context"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/catalog"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/DEADBA5E/L1NK/provider"
	"github.com/cockroachdb/errors"
)

type syncSpec struct {
	match    string
	provider string
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "watch" {
		watch(os.Args[2:])
		return
	}
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	cfg := l1nk.Config{}
	mode := flag.String("mode", string(l1nk.ModeCDJ), "how L1NK shows up on the link: cdj, rekordbox or encrypted (see Modes below)")
	number := flag.Uint("number", 0x11, "Pro DJ Link device number. cdj mode: 0x11 to 0x14 show as a wired LINK source, 0x29 to 0x2c as a wireless one players must permit. rekordbox modes: 0x29 to 0x2c, a different one for each L1NK on the link")
	flag.Func("addr", "address on -interface to serve from when it has several, such as a second address on a player's own network", func(v string) error {
		a, err := netip.ParseAddr(v)
		cfg.Addr = a
		return err
	})
	flag.StringVar(&cfg.Cabinet, "cabinet", "", "encrypted mode's cabinet: the folder of Pro DJ Link certificates copied from your own player (cacert.pem, serverCert.pem, serverPrivateKey.pem)")
	flag.StringVar(&cfg.DB, "db", filepath.Join(home, masterdb.DefaultPath), "rekordbox master.db")
	flag.StringVar(&cfg.DiscoveryAddr, "discovery", "", "address to bind UDP 50000 on, such as the broadcast address when rekordbox holds the port")
	flag.StringVar(&cfg.Export, "export", "", "a rekordbox USB or SD export to serve instead of master.db: the folder holding PIONEER/rekordbox/export.pdb, such as /Volumes/USB, or a player's media slot read over its Pro DJ Link NFS server, such as nfs://10.0.0.186/B for a CDJ's SD card (B) or USB stick (C)")
	flag.StringVar(&cfg.Interface, "interface", "en0", "network interface the players are on")
	flag.StringVar(&cfg.Name, "name", host, "name players show for this source")
	flag.StringVar(&cfg.Share, "share", filepath.Join(home, masterdb.DefaultShare), "rekordbox share folder holding the analysis files")
	var catalogDefault, assetsDefault string
	if support, err := os.UserConfigDir(); err == nil {
		catalogDefault, assetsDefault = filepath.Join(support, "L1NK", "catalog"), filepath.Join(support, "L1NK", "deadbea7-assets")
	}
	catalogDir := flag.String("catalog", catalogDefault, "L1NK's own library of synced provider playlists, served instead of master.db with -sync or when set")
	assetDir := flag.String("assets", assetsDefault, "DEADBEA7 asset pack (deadbea7 assets -out) that analyzes synced tracks")
	workers := flag.Int("workers", 4, "tracks to fetch and analyze at once while syncing")
	var syncs []syncSpec
	flag.Func("sync", "sync a provider playlist into the catalog before serving, as PROVIDER:WORDS (the newest playlist whose name has those words) or PROVIDER:ID; repeatable", func(v string) error {
		name, match, ok := strings.Cut(v, ":")
		if !ok || name == "" || match == "" {
			return errors.New("want PROVIDER:PLAYLIST")
		}
		syncs = append(syncs, syncSpec{match: match, provider: name})
		return nil
	})
	verbose := flag.Bool("v", false, "log each request")
	color := flag.String("waveform-color", "3band", "waveform colour players draw, which they take from L1NK when they link: blue, rgb or 3band")
	waveforms := flag.String("waveforms", "auto", "where waveforms come from: library (rekordbox's analysis files), generate (DEADBEA7, from the audio), or auto (the files, generating what is missing)")
	watching := flag.Bool("watch", false, "also serve the now-playing feed, as l1nk watch does, with the full player status L1NK receives on the link")
	var w watchFlags
	w.register(flag.CommandLine, "watch-")
	flag.Usage = usage
	flag.Parse()
	cfg.Mode = l1nk.Mode(*mode)
	numberSet := false
	flag.Visit(func(f *flag.Flag) { numberSet = numberSet || f.Name == "number" })
	if numberSet && cfg.Mode != l1nk.ModeCDJ && (*number < 0x29 || *number > 0x2c) {
		fmt.Fprintln(os.Stderr, "l1nk: in rekordbox and encrypted modes -number must be 0x29 to 0x2c")
		os.Exit(2)
	}
	modes := map[string]library.Waveforms{"auto": library.WaveformsAuto, "generate": library.WaveformsGenerate, "library": library.WaveformsLibrary}
	waveMode, ok := modes[*waveforms]
	if !ok {
		fmt.Fprintln(os.Stderr, "l1nk: -waveforms must be auto, library or generate")
		os.Exit(2)
	}
	colors := map[string]l1nk.WaveformColor{"3band": l1nk.Waveform3Band, "blue": l1nk.WaveformBlue, "rgb": l1nk.WaveformRGB}
	waveColor, ok := colors[*color]
	if !ok {
		fmt.Fprintln(os.Stderr, "l1nk: -waveform-color must be blue, rgb or 3band")
		os.Exit(2)
	}
	cfg.WaveformColor = waveColor
	cfg.Waveforms = waveMode
	cfg.Number = byte(*number)
	cfg.Trace = func(event string) {
		if *verbose || !strings.HasPrefix(event, "db ") {
			fmt.Fprintln(os.Stderr, "l1nk:", event)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	catalogSet := len(syncs) > 0
	flag.Visit(func(f *flag.Flag) { catalogSet = catalogSet || f.Name == "catalog" })
	if catalogSet && cfg.Export != "" {
		fmt.Fprintln(os.Stderr, "l1nk: serve either -export or the catalog, not both")
		os.Exit(2)
	}
	if catalogSet {
		if *catalogDir == "" || (len(syncs) > 0 && *assetDir == "") {
			fmt.Fprintln(os.Stderr, "l1nk: no config folder for the default catalog and assets; set -catalog and -assets")
			os.Exit(2)
		}
		c, err := catalog.Open(*catalogDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "l1nk:", err)
			os.Exit(1)
		}
		if err := syncAll(ctx, c, syncs, &catalog.DEADBEA7{Assets: *assetDir}, *workers, cfg.Trace); err != nil {
			fmt.Fprintln(os.Stderr, "l1nk:", err)
		}
		cfg.Share, cfg.Source, cfg.Waveforms = c.Dir, c, library.WaveformsLibrary
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watched := make(chan error, 1)
	if *watching {
		wt := w.watcher(cfg.Interface, cfg.Trace)
		wt.Ports, cfg.Observer = []int{l1nk.BeatPort}, wt.Store
		go func() {
			err := wt.Run(ctx)
			cancel()
			watched <- err
		}()
	} else {
		watched <- nil
	}
	err := l1nk.Serve(ctx, cfg)
	cancel()
	if werr := <-watched; werr != nil && (err == nil || errors.Is(err, context.Canceled)) {
		err = werr
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "l1nk:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(flag.CommandLine.Output(), `Usage: l1nk [-mode cdj|rekordbox|encrypted] [flags]
       l1nk watch [flags]    serve what each deck is playing (l1nk watch -h)

L1NK serves a rekordbox library, or a rekordbox USB or SD export (-export), to Pro DJ Link players.

Modes:
  cdj        Default. Joins as a CDJ (-number, 0x11) sharing its library as a LINK source.
             For CDJs such as the CDJ-3000. The OMNIS-DUO doesn't list it.
  rekordbox  Joins as rekordbox (device 0x29) over the plaintext link.
             Use this for the OMNIS-DUO: it browses and loads tracks without a cabinet.
  encrypted  Joins as rekordbox over the encrypted link, as rekordbox 7 does with the OMNIS-DUO.
             Optional: only for players that refuse plaintext. Needs -cabinet, copied from
             your own player (/home/root/settings/cabinet/encryption on the OMNIS-DUO).
             L1NK doesn't ship one.

Examples:
  l1nk -interface en1                    # CDJ-3000s
  l1nk -interface en1 -mode rekordbox    # OMNIS-DUO
  l1nk -interface en1 -mode encrypted -cabinet my-duo-cabinet
  l1nk -interface en1 -export /Volumes/USB   # a USB or SD stick exported by rekordbox
  l1nk -interface en1 -mode rekordbox -export nfs://10.0.0.186/B   # the SD card in the CDJ at 10.0.0.186
  l1nk -interface eth0 -mode rekordbox -watch   # on an OMNIS-DUO, also serving now playing on :8791
  l1nk watch -upstream auto                     # on a Mac, merging every watcher found over mDNS

Flags:
`)
	flag.PrintDefaults()
}

func syncAll(ctx context.Context, c *catalog.Catalog, syncs []syncSpec, a catalog.Analyzer, workers int, trace func(string)) error {
	providers := map[string]provider.Provider{}
	defer func() {
		for _, p := range providers {
			_ = p.Close()
		}
	}()
	var failed []string
	for _, s := range syncs {
		p, ok := providers[s.provider]
		if !ok {
			var err error
			if p, err = provider.Open(s.provider); err != nil {
				failed = append(failed, err.Error())
				continue
			}
			providers[s.provider] = p
		}
		pl, err := c.Sync(ctx, catalog.Sync{Analyzer: a, Match: s.match, Name: s.provider, Provider: p, Trace: trace, Workers: workers})
		if err != nil {
			failed = append(failed, err.Error())
		}
		if pl.ID != 0 {
			trace(fmt.Sprintf("synced %s playlist %q: %d tracks", s.provider, pl.Name, len(pl.Tracks)))
		}
	}
	if len(failed) > 0 {
		return errors.Newf("sync: %s", strings.Join(failed, "; "))
	}
	return nil
}
