package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/oracle"
	"github.com/cockroachdb/errors"
)

func load(path string) ([]oracle.Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []oracle.Record
	dec := json.NewDecoder(f)
	for dec.More() {
		var r oracle.Record
		if err := dec.Decode(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

var errDifferent = errors.New("replies differ from rekordbox")

func run() error {
	host := flag.String("host", "", "dbserver host to probe, such as a computer running rekordbox")
	device := flag.Uint("device", 1, "device number to pose as")
	out := flag.String("out", "", "write the probe as JSON lines")
	compare := flag.String("compare", "", "JSON lines from a rekordbox probe to compare this probe with")
	playlist := flag.String("sorted-playlist", "Wired", "playlist to list under every sort order")
	db := flag.String("db", "", "probe L1NK serving this master.db in-process instead of -host")
	share := flag.String("share", "", "rekordbox share folder for -db")
	width := flag.Int("width", 3, "how many rows of each list to open")
	flag.Parse()
	queryPort := dbserver.PortQueryPort
	if *db != "" {
		var stop func() error
		var err error
		if *host, queryPort, stop, err = oracle.Serve(context.Background(), *db, *share); err != nil {
			return err
		}
		defer func() { _ = stop() }()
	}
	c, err := dbserver.DialQuery(*host, queryPort, byte(*device), 10*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	records := oracle.Probe(c, byte(*device), *playlist, *width)
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		for _, r := range records {
			if err := enc.Encode(r); err != nil {
				return err
			}
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	if *compare == "" {
		return nil
	}
	want, err := load(*compare)
	if err != nil {
		return err
	}
	diffs, excused := oracle.Diff(want, records)
	for _, d := range excused {
		fmt.Println("known", d.Key, "-", d.Detail)
	}
	for _, d := range diffs {
		fmt.Println("DIFF", d.Key, "-", d.Detail)
	}
	fmt.Printf("%d requests, %d differences, %d known\n", len(want), len(diffs), len(excused))
	if len(diffs) > 0 {
		return errDifferent
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "dbprobe:", err)
		os.Exit(1)
	}
}
