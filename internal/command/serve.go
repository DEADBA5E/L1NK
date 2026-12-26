package command

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/source"
	"github.com/cockroachdb/errors"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/catalog"
	"github.com/DEADBA5E/L1NK/cdbsource"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/nowplaying"
)

const (
	masterDB = "master.db"
)

type choice[T any] struct {
	name   string
	names  []string
	set    bool
	value  T
	values map[string]T
}

func choose[T any](fl *flag.FlagSet, name, initial, usage string, values map[string]T, names ...string) *choice[T] {
	c := &choice[T]{name: initial, names: names, value: values[initial], values: values}
	fl.Var(c, name, "NAME|"+usage)
	return c
}

func (c *choice[T]) String() string { return c.name }

func (c *choice[T]) Set(v string) error {
	value, ok := c.values[v]
	if !ok {
		return errors.Newf("want %s", strings.Join(c.names, ", "))
	}
	c.name, c.set, c.value = v, true, value
	return nil
}

func (t tool) serve() cli.Command {
	fl := cli.NewFlags("serve")
	cfg := l1nk.Config{}
	fl.Func("addr", "ADDR|address on -interface to serve from, when it has several", func(v string) (err error) {
		cfg.Addr, err = netip.ParseAddr(v)
		return err
	})
	fl.StringVar(&cfg.Cabinet, "cabinet", "", "DIR|join over the encrypted link, as rekordbox 7 does, with the certificates\ncopied from your own player; only for players that refuse plaintext")
	color := choose(fl, "color", "3band", "waveform color players draw: blue, rgb or 3band", map[string]l1nk.WaveformColor{"3band": l1nk.Waveform3Band, "blue": l1nk.WaveformBlue, "rgb": l1nk.WaveformRGB}, "blue", "rgb", "3band")
	fl.StringVar(&cfg.DiscoveryAddr, "discovery", "", "ADDR|address to listen for players on, such as the network's broadcast\naddress when rekordbox is running too")
	fl.StringVar(&cfg.Interface, "interface", "en0", "NAME|network interface the players are on")
	mode := choose(fl, "mode", "cdj", "how to join: cdj, or rekordbox for an OMNIS-DUO", map[string]l1nk.Mode{"cdj": l1nk.ModeCDJ, "rekordbox": l1nk.ModeRekordbox}, "cdj", "rekordbox")
	fl.StringVar(&cfg.Name, "name", "", "NAME|name players show (default: this computer's)")
	number := fl.Uint("number", 0, "N|device number to use instead of the first free one: 17 or 18, which players\nlist as LINK, then 41 to 44, which they list as WLAN; -mode rekordbox has\nonly 41 to 44")
	verbose := fl.Bool("v", false, "log every request")
	watch := fl.String("watch", "", "ADDR|also serve the now-playing feed there, such as :"+strconv.Itoa(nowplaying.DefaultPort)+"; see \"l1nk watch -h\"")
	waveforms := choose(fl, "waveforms", "auto", "where a rekordbox library's waveforms come from: library, generate (from\nthe audio) or auto (generate what the library lacks)", map[string]library.Waveforms{"auto": library.WaveformsAuto, "generate": library.WaveformsGenerate, "library": library.WaveformsLibrary}, "auto", "generate", "library")
	return cli.Command{
		About: `Serve a library to the players on a Pro DJ Link network until stopped. It is only read.
On a player, choose it as a LINK or WLAN source.

SRC can be:
  a music folder or a .cdb library
  a rekordbox USB or SD export, such as /Volumes/USB
  a player's own USB (C) or SD (B) slot, such as nfs://192.168.1.20/C
  the rekordbox collection's folder, ~/Library/Pioneer/rekordbox
  a catalog made by "l1nk sync"

For an OMNIS-DUO, use -mode rekordbox.`,
		Args:    "[SRC]",
		Flags:   fl,
		MaxArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			cfg.Mode, cfg.WaveformColor, cfg.Waveforms = mode.value, color.value, waveforms.value
			if cfg.Cabinet != "" {
				if mode.set && mode.value == l1nk.ModeCDJ {
					return cli.UsageError("serve: -cabinet joins as rekordbox does, so it can't be used with -mode cdj")
				}
				cfg.Mode = l1nk.ModeEncrypted
			}
			if err := checkNumber(cfg.Mode, *number); err != nil {
				return err
			}
			cfg.Number = byte(*number)
			if cfg.Name == "" {
				cfg.Name = hostname()
			}
			cfg.Trace = func(event string) {
				if *verbose || !strings.HasPrefix(event, "db ") {
					t.log(event)
				}
			}
			closer, err := t.open(ctx, source.OrCurrent(args)[0], &cfg)
			if err != nil {
				return err
			}
			defer closer.Close()
			return serveWatched(ctx, cfg, *watch)
		},
		Summary: "Serve a library to players",
	}
}

func checkNumber(mode l1nk.Mode, n uint) error {
	cdj := mode == l1nk.ModeCDJ
	if n == 0 || cdj && n >= l1nk.FirstCDJ && n <= l1nk.LastCDJ || n >= l1nk.FirstRekordbox && n <= l1nk.LastRekordbox {
		return nil
	}
	if cdj {
		return cli.UsageError("serve: -number must be %d, %d or %d to %d", l1nk.FirstCDJ, l1nk.LastCDJ, l1nk.FirstRekordbox, l1nk.LastRekordbox)
	}
	return cli.UsageError("serve: -number must be %d to %d", l1nk.FirstRekordbox, l1nk.LastRekordbox)
}

func serveWatched(ctx context.Context, cfg l1nk.Config, addr string) error {
	if addr == "" {
		return stopped(ctx, l1nk.Serve(ctx, cfg))
	}
	w := nowplaying.NewWatcher(cfg.Name, 0, cfg.Trace)
	w.Addr, w.Advertise, w.Interface, w.Ports, w.Version = addr, true, cfg.Interface, []int{l1nk.BeatPort}, version()
	cfg.Observer = w.Store
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	watched := make(chan error, 1)
	go func() {
		err := w.Run(inner)
		cancel()
		watched <- err
	}()
	err := l1nk.Serve(inner, cfg)
	cancel()
	if werr := <-watched; werr != nil && (err == nil || errors.Is(err, context.Canceled)) {
		err = werr
	}
	return stopped(ctx, err)
}

func stopped(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

type nothing struct{}

func (nothing) Close() error { return nil }

func isFile(names ...string) bool {
	st, err := os.Stat(filepath.Join(names...))
	return err == nil && st.Mode().IsRegular()
}

func (t tool) open(ctx context.Context, src string, cfg *l1nk.Config) (io.Closer, error) {
	switch {
	case strings.HasPrefix(src, "nfs://"), isFile(src, filepath.FromSlash(export.Database)):
		cfg.Export = src
		return nothing{}, nil
	case filepath.Base(src) == masterDB && isFile(src):
		src = filepath.Dir(src)
		fallthrough
	case isFile(src, masterDB):
		cfg.DB, cfg.Share = filepath.Join(src, masterDB), filepath.Join(src, "share")
		return nothing{}, nil
	case source.IsLibrary(src):
		return t.openLibrary(ctx, src, cfg)
	case catalog.Is(src):
		c, err := catalog.Open(src)
		if err != nil {
			return nil, err
		}
		cfg.Share, cfg.Source, cfg.Waveforms = c.Dir, c, library.WaveformsLibrary
		return nothing{}, nil
	}
	found, err := source.Resolve(ctx, []string{src})
	if err != nil {
		return nil, err
	}
	if !found[0].Exists {
		return nil, errors.Newf("%s has no library yet; run \"deadbea7 analyze\" on it first", found[0].Root)
	}
	return t.openLibrary(ctx, found[0].Library, cfg)
}

func (t tool) openLibrary(ctx context.Context, file string, cfg *l1nk.Config) (io.Closer, error) {
	s, err := cdbsource.Open(ctx, file)
	if err != nil {
		return nil, err
	}
	cfg.Source, cfg.Waveforms = s, library.WaveformsLibrary
	t.log("serving " + file)
	if s.Missing > 0 {
		t.log(fmt.Sprintf("%d tracks have no file and are left out", s.Missing))
	}
	return s, nil
}
