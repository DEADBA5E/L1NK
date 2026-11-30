package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/masterdb"
)

func main() {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	cfg := l1nk.Config{}
	number := flag.Uint("number", 0x11, "Pro DJ Link device number: 0x11 to 0x14 show as a wired LINK source, 0x29 to 0x2c as a wireless one players must permit")
	flag.StringVar(&cfg.DB, "db", filepath.Join(home, masterdb.DefaultPath), "rekordbox master.db")
	flag.StringVar(&cfg.DiscoveryAddr, "discovery", "", "address to bind UDP 50000 on, such as the broadcast address when rekordbox holds the port")
	flag.StringVar(&cfg.Interface, "interface", "en0", "network interface the players are on")
	flag.StringVar(&cfg.Name, "name", host, "name players show for this source")
	flag.StringVar(&cfg.Share, "share", filepath.Join(home, masterdb.DefaultShare), "rekordbox share folder holding the analysis files")
	verbose := flag.Bool("v", false, "log each request")
	flag.Parse()
	cfg.Number = byte(*number)
	cfg.Trace = func(event string) {
		if *verbose || !strings.HasPrefix(event, "db ") {
			fmt.Fprintln(os.Stderr, "l1nk:", event)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := l1nk.Serve(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "l1nk:", err)
		os.Exit(1)
	}
}
