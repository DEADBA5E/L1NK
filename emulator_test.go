//go:build darwin || linux

package l1nk_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/catalog"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

type deck struct {
	app  string
	slot int
	t    *testing.T
}

func (d deck) ctl(args ...string) (string, error) {
	out, err := exec.Command(d.app, append([]string{"ctl", "--slot", strconv.Itoa(d.slot + 4)}, args...)...).CombinedOutput()
	return string(out), err
}

func (d deck) must(args ...string) string {
	d.t.Helper()
	out, err := d.ctl(args...)
	if err != nil {
		d.t.Fatalf("ctl %v: %v: %s", args, err, out)
	}
	return out
}

func firstTrack(t *testing.T, db, playlist string) uint32 {
	t.Helper()
	lib, err := masterdb.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	playlists, err := lib.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(playlists, func(p masterdb.Playlist) bool { return p.Name == playlist })
	if i < 0 {
		t.Skipf("no %q playlist in %s", playlist, db)
	}
	entries, err := lib.Entries(playlists[i].ID)
	if err != nil || len(entries) == 0 {
		t.Fatalf("%q entries: %v", playlist, err)
	}
	slices.SortFunc(entries, func(a, b masterdb.Entry) int { return a.TrackNo - b.TrackNo })
	return entries[0].ContentID
}

func await(t *testing.T, events <-chan string, timeout time.Duration, match func(string) bool) string {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case e := <-events:
			if match(e) {
				return e
			}
		case <-deadline:
			return ""
		}
	}
}

func TestEmulatorLink(t *testing.T) {
	if testing.Short() {
		t.Skip("loads a track on an emulated CDJ-3000")
	}
	app, iface := os.Getenv("L1NK_EMULATOR"), os.Getenv("L1NK_INTERFACE")
	if app == "" || iface == "" {
		t.Skip("set L1NK_EMULATOR, L1NK_INTERFACE and L1NK_MASTERDB or L1NK_CATALOG, and quit rekordbox, to load a track from L1NK on an emulated CDJ-3000")
	}
	t.Run("Load", func(t *testing.T) {
		for _, tc := range []struct {
			catalog   bool
			name      string
			number    byte
			playlist  string
			slot      int
			waveforms library.Waveforms
		}{
			{name: "3.22", number: 0x11, playlist: "Wired", slot: 3, waveforms: library.WaveformsLibrary},
			{name: "3.30", number: 0x11, playlist: "Wired", slot: 4, waveforms: library.WaveformsLibrary},
			{name: "3.30-generated", number: 0x11, playlist: "Wired", slot: 4, waveforms: library.WaveformsGenerate},
			{catalog: true, name: "3.30-catalog", number: 0x11, playlist: "Set", slot: 4, waveforms: library.WaveformsLibrary},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg, track := emulatorSource(t, tc.catalog, tc.playlist)
				cfg.Interface, cfg.Name, cfg.Number, cfg.Waveforms = iface, "L1NK", tc.number, tc.waveforms
				testEmulatorLoad(t, app, iface, tc.slot, cfg, track)
			})
		}
	})
}

func emulatorSource(t *testing.T, fromCatalog bool, playlist string) (l1nk.Config, uint32) {
	t.Helper()
	if !fromCatalog {
		db := os.Getenv("L1NK_MASTERDB")
		if db == "" {
			t.Skip("set L1NK_MASTERDB to serve the rekordbox library")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		return l1nk.Config{DB: db, Share: filepath.Join(home, masterdb.DefaultShare)}, firstTrack(t, db, playlist)
	}
	dir := os.Getenv("L1NK_CATALOG")
	if dir == "" {
		t.Skip("set L1NK_CATALOG to serve a catalog synced with l1nk -sync")
	}
	c, err := catalog.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := c.Playlist(playlist)
	if !ok || len(p.Tracks) == 0 {
		t.Skipf("no %q playlist with tracks in %s", playlist, dir)
	}
	return l1nk.Config{Share: c.Dir, Source: c}, p.Tracks[0]
}

func testEmulatorLoad(t *testing.T, app, iface string, slot int, cfg l1nk.Config, track uint32) {
	number := cfg.Number
	emu := exec.Command(app, "--instance", strconv.Itoa(slot), "--ephemeral", "--headless", "--dev")
	if err := emu.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = emu.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = emu.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			_ = emu.Process.Kill()
		}
	}()
	d := deck{app: app, slot: slot, t: t}
	for i := 0; ; i++ {
		if _, err := d.ctl("hello"); err == nil {
			break
		}
		if i == 60 {
			t.Fatal("emulator control API never answered")
		}
		time.Sleep(time.Second)
	}
	if strings.Contains(d.must("setting", "network", iface), `"restarts":true`) {
		time.Sleep(5 * time.Second)
	}
	d.must("wait", "boot", "300000")
	inet := regexp.MustCompile(`inet (\d+\.\d+\.\d+\.\d+)/`)
	var addr []string
	for i := 0; addr == nil; i++ {
		if i == 120 {
			t.Fatal("deck never got an IPv4 address")
		}
		time.Sleep(time.Second)
		out, _ := d.ctl("sh", "ip -4 -o addr show eth0")
		addr = inet.FindStringSubmatch(out)
	}
	events := make(chan string, 4096)
	var seen []string
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	cfg.Trace = func(e string) {
		select {
		case events <- e:
		default:
		}
	}
	go func() { served <- l1nk.Serve(ctx, cfg) }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	if e := await(t, events, 2*time.Minute, func(e string) bool { return strings.HasPrefix(e, "status player 1 ") }); e == "" {
		t.Fatal("deck never sent L1NK a status packet")
	}
	time.Sleep(2 * l1nk.KeepAlive)
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	to, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(addr[1], strconv.Itoa(l1nk.MediaPort)))
	if err != nil {
		t.Fatal(err)
	}
	hexID := fmt.Sprintf(" %x", track)
	requested := func(e string) bool {
		seen = append(seen, e)
		return strings.HasPrefix(e, "db ") && strings.Contains(e, hexID)
	}
	for try := 0; ; try++ {
		if _, err := conn.WriteTo(l1nk.LoadTrackPacket(number, 1, track), to); err != nil {
			t.Fatal(err)
		}
		if await(t, events, 15*time.Second, requested) != "" {
			break
		}
		if try == 2 {
			t.Fatalf("deck never asked L1NK about track %d", track)
		}
		d.must("press", "ROTARY_PRESS")
	}
	loaded := fmt.Sprintf("status player 1 track %d from %d slot 4", track, number)
	if e := await(t, events, time.Minute, func(e string) bool { seen = append(seen, e); return strings.HasPrefix(e, loaded) }); e == "" {
		t.Fatalf("deck never reported track %d loaded from L1NK", track)
	}
	playing := loaded + " play 0x3"
	if !slices.Contains(seen, playing) {
		d.must("press", "PLAY")
		if await(t, events, 30*time.Second, func(e string) bool { seen = append(seen, e); return e == playing }) == "" {
			var statuses []string
			for _, e := range seen {
				if strings.HasPrefix(e, "status player 1 ") {
					statuses = append(statuses, e)
				}
			}
			t.Fatalf("deck never played track %d: %q", track, statuses)
		}
	}
	if _, err := d.ctl("press", "PLAY"); err != nil {
		t.Log(err)
	}
	for _, want := range []string{"db 2102 ", "db 2002 ", "db 2204 ", "db 2b04 ", "db 2004 ", "db 2904 ", " 35565750 545845", " 36565750 584532", " 37565750 584532"} {
		if !slices.ContainsFunc(seen, func(e string) bool { return strings.Contains(e, want) && strings.Contains(e, hexID) }) {
			t.Errorf("deck did not request %q for track %x", want, track)
		}
	}
	for _, e := range seen {
		if strings.Contains(e, hexID) && strings.Contains(e, "error") {
			t.Errorf("request failed: %s", e)
		}
	}
}
