package l1nk

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"github.com/cockroachdb/errors"
)

// ! PlayerInterface waits for a player or mixer to announce itself and returns the network interface it is on.
func PlayerInterface(ctx context.Context, addr string, trace func(event string)) (string, error) {
	if addr == "" {
		addr = "0.0.0.0"
	}
	conn, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(addr, strconv.Itoa(DiscoveryPort)))
	if err != nil {
		return "", errors.Wrap(err, "l1nk: discovery port")
	}
	defer conn.Close()
	return playerInterface(ctx, conn.(*net.UDPConn), interfaceTo, trace)
}

func playerInterface(ctx context.Context, conn *net.UDPConn, find func(netip.Addr) string, trace func(event string)) (string, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var d Discovery
	unmatched := map[netip.Addr]bool{}
	for {
		dev, err := d.Read(conn)
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case errors.Is(err, net.ErrClosed):
			return "", errors.Wrap(err, "l1nk: discovery")
		case err != nil || dev.Kind == Computer:
			continue
		}
		if name := find(dev.Address); name != "" {
			return name, nil
		}
		if !unmatched[dev.Address] {
			unmatched[dev.Address] = true
			trace("no interface shares a network with " + dev.Address.String() + "; name one to join it anyway")
		}
	}
}

func interfaceTo(player netip.Addr) string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		link, err := InterfaceLink(i.Name, netip.Addr{})
		if err == nil && link.reaches(player) {
			return i.Name
		}
	}
	return ""
}

func (l Link) reaches(a netip.Addr) bool {
	bits, _ := net.IPMask(l.Mask.AsSlice()).Size()
	return netip.PrefixFrom(l.Addr, bits).Contains(a)
}
