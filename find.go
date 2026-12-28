package l1nk

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/L1NK/internal/nic"
)

// ! hearPlayer waits for a player or mixer to announce itself and returns this computer's interface and address on its network.
func hearPlayer(ctx context.Context, discovery string, trace func(event string)) (string, netip.Addr, error) {
	if discovery == "" {
		discovery = "0.0.0.0"
	}
	conn, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(discovery, strconv.Itoa(DiscoveryPort)))
	if err != nil {
		return "", netip.Addr{}, errors.Wrap(err, "l1nk: discovery port")
	}
	defer conn.Close()
	return waitForPlayer(ctx, conn.(*net.UDPConn), interfaceTo, trace)
}

func waitForPlayer(ctx context.Context, conn *net.UDPConn, find func(netip.Addr) (string, netip.Addr), trace func(event string)) (string, netip.Addr, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var d Discovery
	unmatched := map[netip.Addr]bool{}
	for {
		dev, err := d.Read(conn)
		switch {
		case ctx.Err() != nil:
			return "", netip.Addr{}, ctx.Err()
		case errors.Is(err, net.ErrClosed):
			return "", netip.Addr{}, errors.Wrap(err, "l1nk: discovery")
		case err != nil || dev.Kind == Computer:
			continue
		}
		if name, addr := find(dev.Address); name != "" {
			return name, addr, nil
		}
		if !unmatched[dev.Address] {
			unmatched[dev.Address] = true
			trace("no interface shares a network with " + dev.Address.String() + "; name one to join it anyway")
		}
	}
}

func interfaceTo(player netip.Addr) (string, netip.Addr) {
	ifaces, err := nic.All()
	if err != nil {
		return "", netip.Addr{}
	}
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || len(i.HardwareAddr) != 6 {
			continue
		}
		addrs, err := nic.Addrs(i)
		if err != nil {
			continue
		}
		if addr := addressTo(player, addrs); addr.IsValid() {
			return i.Name, addr
		}
	}
	return "", netip.Addr{}
}

func addressTo(player netip.Addr, addrs []net.Addr) netip.Addr {
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || !n.Contains(player.AsSlice()) {
			continue
		}
		return netip.AddrFrom4([4]byte(n.IP.To4()))
	}
	return netip.Addr{}
}
