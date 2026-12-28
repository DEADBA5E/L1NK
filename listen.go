package l1nk

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"github.com/cockroachdb/errors"
)

func Listen(ctx context.Context, cfg Config) error {
	if cfg.Trace == nil {
		cfg.Trace = func(string) {}
	}
	if err := cfg.Mode.check(cfg.Cabinet); err != nil {
		return err
	}
	if cfg.Mode == ModeEncrypted {
		return errors.Newf("l1nk: %s needs a library to serve", cfg.Mode)
	}
	if cfg.Interface == "" {
		cfg.Trace("waiting for a player")
		name, addr, err := hearPlayer(ctx, cfg.DiscoveryAddr, cfg.Trace)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		cfg.Interface = name
		if first, err := InterfaceLink(name, netip.Addr{}); err == nil && first.Addr != addr {
			cfg.Addr = addr
		}
		cfg.Trace("found a player on " + name)
	}
	for {
		err := listen(ctx, cfg)
		if !errors.Is(err, errNumberTaken) {
			return err
		}
		cfg.Trace("moving to another device number")
	}
}

func listen(ctx context.Context, cfg Config) error {
	link, err := InterfaceLink(cfg.Interface, cfg.Addr)
	if err != nil {
		return err
	}
	if cfg.Addr.IsValid() {
		ip := link.Addr.As4()
		link.MAC = [6]byte{0x02, 0x00, ip[0], ip[1], ip[2], ip[3]}
	}
	addr := link.Addr.String()
	discoveryAddr := cfg.DiscoveryAddr
	if discoveryAddr == "" {
		discoveryAddr = "0.0.0.0"
	}
	discovery, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(discoveryAddr, strconv.Itoa(DiscoveryPort)))
	if err != nil {
		return errors.Wrap(err, "l1nk: discovery port")
	}
	defer discovery.Close()
	var announce *net.UDPConn
	if discoveryAddr != "0.0.0.0" && discoveryAddr != addr {
		if c, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(addr, strconv.Itoa(DiscoveryPort))); err == nil {
			announce = c.(*net.UDPConn)
			defer announce.Close()
		}
	}
	media, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(addr, strconv.Itoa(MediaPort)))
	if err != nil {
		return errors.Wrap(err, "l1nk: media port")
	}
	defer media.Close()
	return join(ctx, cfg, link, discovery.(*net.UDPConn), media.(*net.UDPConn), announce)
}

func join(ctx context.Context, cfg Config, link Link, discovery, media, announce *net.UDPConn) error {
	trace := cfg.Trace
	if trace == nil {
		trace = func(string) {}
	}
	pool := automaticNumbers(cfg.Mode, cfg.Number)
	announcer := &Announcer{
		Addr: link.Addr, Announce: announce, Broadcast: link.Broadcast, MAC: link.MAC, Name: cfg.Name, Number: cfg.Number,
		Observer: cfg.Observer, Trace: trace, moves: pool != nil,
	}
	if pool != nil {
		if err := announcer.pickNumber(ctx, discovery, media, pool); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		cfg.Number = announcer.Number
	}
	announcer.Rekordbox = cfg.Mode.joinsAsRekordbox(cfg.Number)
	if cfg.Observer != nil {
		cfg.Observer.Device(Device{Address: link.Addr, Kind: Computer, MAC: link.MAC, Model: "L1NK", Number: cfg.Number})
	}
	trace("listening as " + cfg.Name + " on " + link.Addr.String() + ", device number " + strconv.Itoa(int(cfg.Number)))
	if err := announcer.Serve(ctx, discovery, media); err != nil {
		return err
	}
	return nil
}
