package l1nk

import (
	"cmp"
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"github.com/DEADBA5E/L1NK/cabinet"
	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/DEADBA5E/L1NK/nfs"
	"github.com/DEADBA5E/L1NK/session"
	"github.com/cockroachdb/errors"
)

type Mode string

const (
	ModeCDJ       Mode = "cdj"
	ModeEncrypted Mode = "encrypted"
	ModeRekordbox Mode = "rekordbox"
)

const (
	FirstCDJ       = 0x11
	FirstRekordbox = rekordboxDevice
	LastCDJ        = 0x14
	LastRekordbox  = rekordboxLastDevice
	portmapPort    = 111
)

func (m Mode) check(cabinet string) error {
	switch m {
	case "", ModeCDJ, ModeRekordbox:
		if cabinet != "" {
			return errors.Newf("l1nk: a cabinet is only used in %s mode", ModeEncrypted)
		}
	case ModeEncrypted:
		if cabinet == "" {
			return errors.Newf("l1nk: %s mode needs a cabinet", ModeEncrypted)
		}
	default:
		return errors.Newf("l1nk: unknown mode %q, want %s, %s or %s", string(m), ModeCDJ, ModeRekordbox, ModeEncrypted)
	}
	return nil
}

func (m Mode) rekordbox() bool {
	return m == ModeRekordbox || m == ModeEncrypted
}

type Config struct {
	Addr          netip.Addr
	Cabinet       string
	DB            string
	DiscoveryAddr string
	Export        string
	Interface     string
	Mode          Mode
	Name          string
	Number        byte
	Observer      Observer
	Share         string
	Source        library.Source
	Trace         func(event string)
	WaveformColor WaveformColor
	Waveforms     library.Waveforms
}

type Link struct {
	Addr      netip.Addr
	Broadcast netip.Addr
	MAC       [6]byte
	Mask      netip.Addr
}

func InterfaceLink(name string, want netip.Addr) (Link, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return Link{}, errors.Wrap(err, "l1nk: interface")
	}
	if len(iface.HardwareAddr) != 6 {
		return Link{}, errors.Newf("l1nk: %s has no MAC address", name)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return Link{}, errors.Wrap(err, "l1nk: interface addresses")
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil {
			continue
		}
		ip, mask := n.IP.To4(), net.IP(n.Mask).To4()
		if want.IsValid() && netip.AddrFrom4([4]byte(ip)) != want.Unmap() {
			continue
		}
		var bcast [4]byte
		for i := range bcast {
			bcast[i] = ip[i] | ^mask[i]
		}
		return Link{
			Addr: netip.AddrFrom4([4]byte(ip)), Broadcast: netip.AddrFrom4(bcast), MAC: [6]byte(iface.HardwareAddr),
			Mask: netip.AddrFrom4([4]byte(mask)),
		}, nil
	}
	if want.IsValid() {
		return Link{}, errors.Newf("l1nk: %s has no address %s", name, want)
	}
	return Link{}, errors.Newf("l1nk: %s has no IPv4 address", name)
}

type tracer struct {
	handler dbserver.Handler
	trace   func(string)
}

func (t tracer) Handle(ctx context.Context, req dbserver.Message) (dbserver.Reply, error) {
	reply, err := t.handler.Handle(ctx, req)
	event := "db " + strconv.FormatUint(uint64(req.Type), 16)
	for _, a := range req.Args {
		event += " " + strconv.FormatUint(uint64(a.Number), 16)
	}
	if err != nil {
		event += " error: " + err.Error()
	}
	t.trace(event)
	return reply, err
}

func Serve(ctx context.Context, cfg Config) error {
	trace := cfg.Trace
	if trace == nil {
		trace = func(string) {}
	}
	if err := cfg.Mode.check(cfg.Cabinet); err != nil {
		return err
	}
	link, err := InterfaceLink(cfg.Interface, cfg.Addr)
	if err != nil {
		return err
	}
	if cfg.Addr.IsValid() {
		ip := link.Addr.As4()
		link.MAC = [6]byte{0x02, 0x00, ip[0], ip[1], ip[2], ip[3]}
	}
	cfg.Number = cmp.Or(cfg.Number, FirstCDJ)
	if cfg.Mode.rekordbox() && (cfg.Number < rekordboxDevice || cfg.Number > rekordboxLastDevice) {
		cfg.Number = rekordboxDevice
	}
	lib := &library.Library{Share: cfg.Share, Source: cfg.Source, Trace: trace, Waveforms: cfg.Waveforms}
	if lib.Source == nil && cfg.Export != "" {
		src, remote, err := openExport(link.Addr, cfg.Export)
		if err != nil {
			return err
		}
		lib.FS, lib.Share, lib.Source = src.FS, src.Dir, src
		if remote == nil {
			lib.Generator = library.DEADBEA7{}
		} else {
			defer func() { _ = remote.Close() }()
			trace("reading export " + cfg.Export + " from " + remote.LocalAddr().String())
		}
	}
	if lib.Source == nil {
		db, err := masterdb.Open(cfg.DB)
		if err != nil {
			return err
		}
		defer db.Close()
		lib.Generator, lib.Source = library.DEADBEA7{}, db
	}
	if err := lib.Load(); err != nil {
		return err
	}
	var peers *controlLink
	if cfg.Cabinet != "" {
		cab, err := cabinet.Load(cfg.Cabinet)
		if err != nil {
			return err
		}
		peers = newLink(cab, trace)
		if raw, err := os.ReadFile(filepath.Join(cfg.Cabinet, "link50002.key")); err == nil {
			k, err := session.ParseKey(string(raw))
			if err != nil {
				return errors.Wrap(err, "l1nk: link50002.key")
			}
			peers.addStatic(k)
			trace("loaded static 50002 key from cabinet")
		}
	}
	tracks, playlists := lib.Counts()
	trace("library " + strconv.Itoa(tracks) + " tracks, " + strconv.Itoa(playlists) + " playlists")
	addr := link.Addr.String()
	discoveryAddr := cfg.DiscoveryAddr
	if discoveryAddr == "" {
		discoveryAddr = "0.0.0.0"
	}
	discovery, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(discoveryAddr, strconv.Itoa(DiscoveryPort)))
	if err != nil {
		return errors.Wrap(err, "l1nk: discovery port")
	}
	var announce *net.UDPConn
	if discoveryAddr != "0.0.0.0" && discoveryAddr != addr {
		if c, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(addr, strconv.Itoa(DiscoveryPort))); err == nil {
			announce = c.(*net.UDPConn)
		}
	}
	media, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(addr, strconv.Itoa(MediaPort)))
	if err != nil {
		_ = discovery.Close()
		return errors.Wrap(err, "l1nk: media port")
	}
	query, err := shared.Listen(ctx, "tcp4", net.JoinHostPort(addr, strconv.Itoa(dbserver.PortQueryPort)))
	if err != nil {
		_ = discovery.Close()
		_ = media.Close()
		return errors.Wrap(err, "l1nk: port query")
	}
	dbl, err := shared.Listen(ctx, "tcp4", net.JoinHostPort(addr, "0"))
	if err != nil {
		_ = discovery.Close()
		_ = media.Close()
		_ = query.Close()
		return errors.Wrap(err, "l1nk: database port")
	}
	fs := &nfs.Server{
		Addrs: []netip.Addr{link.Addr}, FS: lib.FS, Files: lib.Files(), Groups: []string{link.Addr.String() + "/" + link.Mask.String()},
		NFSPort: nfs.NFSPort, PortmapPort: nfs.PortmapPort,
	}
	if err := fs.Listen(); err != nil {
		_ = discovery.Close()
		_ = media.Close()
		_ = query.Close()
		_ = dbl.Close()
		return err
	}
	announcer := &Announcer{
		Addr: link.Addr, Announce: announce, Broadcast: link.Broadcast, Encrypted: peers != nil, MAC: link.MAC, Name: cfg.Name, Number: cfg.Number, Observer: cfg.Observer,
		Playlists: playlists, Rekordbox: cfg.Mode.rekordbox(), Trace: trace, Tracks: tracks, Waveform: cfg.WaveformColor,
		link: peers,
	}
	if cfg.Observer != nil {
		cfg.Observer.Device(Device{Address: link.Addr, Kind: Computer, MAC: link.MAC, Model: "L1NK", Number: cfg.Number})
	}
	if announcer.Encrypted {
		fs.Cipher = func(from netip.AddrPort, request []byte) ([]byte, func([]byte) []byte, bool) {
			plain, seal, _, ok := announcer.link.open(from.Addr().Unmap().String(), request)
			if ok {
				trace("nfs rx sealed from " + from.String() + " " + hex.EncodeToString(plain))
			}
			return plain, seal, ok
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := 3
	errs := make(chan error, 4)
	go func() { errs <- announcer.Serve(ctx, discovery.(*net.UDPConn), media.(*net.UDPConn)) }()
	go func() {
		db := &dbserver.Server{Device: cfg.Number, Handler: tracer{handler: lib, trace: trace}}
		if announcer.Encrypted {
			db.Cipher = func(peer net.Addr) dbserver.Cipher {
				ap, err := netip.ParseAddrPort(peer.String())
				if err != nil {
					return nil
				}
				k, ok := announcer.link.tx.get(ap.Addr().Unmap().String())
				if !ok {
					return nil
				}
				trace("dbserver: sealing fields for " + peer.String())
				return k
			}
		}
		errs <- db.Serve(ctx, query, dbl)
	}()
	go func() { errs <- fs.Serve(ctx) }()
	if peers != nil {
		control, err := shared.Listen(ctx, "tcp4", net.JoinHostPort(addr, strconv.Itoa(ControlPort)))
		if err != nil {
			return errors.Wrap(err, "l1nk: control port")
		}
		workers++
		go func() { errs <- peers.serve(ctx, control) }()
	}
	trace("serving " + strconv.Itoa(tracks) + " tracks as " + cfg.Name + " on " + addr)
	var first error
	for range workers {
		if err := <-errs; err != nil && first == nil {
			first = err
			cancel()
		}
	}
	return first
}

func openExport(local netip.Addr, root string) (*export.Source, *nfs.Client, error) {
	u, err := url.Parse(root)
	if err != nil || u.Scheme != "nfs" {
		src, err := export.Open(root)
		return src, nil, err
	}
	server, err := netip.ParseAddrPort(net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), strconv.Itoa(portmapPort))))
	if err != nil {
		return nil, nil, errors.Wrapf(err, "l1nk: export %s", root)
	}
	// ! A CDJ mounts only a media slot, named with its trailing slash: /B/ for SD, /C/ for USB.
	dir := path.Clean("/" + u.Path)
	if dir != "/" {
		dir += "/"
	}
	c, err := nfs.Dial(local, server, dir)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "l1nk: export %s", root)
	}
	src, err := export.OpenFS(c, "/")
	if err != nil {
		_ = c.Close()
		return nil, nil, errors.Wrapf(err, "l1nk: export %s", root)
	}
	return src, c, nil
}
