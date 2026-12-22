package l1nk

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"github.com/cockroachdb/errors"
)

type Monitor struct {
	Discovery Discovery
	Observer  Observer
}

func (m *Monitor) Listen(ctx context.Context, addr string, ports ...int) error {
	if addr == "" {
		addr = "0.0.0.0"
	}
	if len(ports) == 0 {
		ports = []int{DiscoveryPort, BeatPort, MediaPort}
	}
	var conns []*net.UDPConn
	for _, port := range ports {
		c, err := shared.ListenPacket(ctx, "udp4", net.JoinHostPort(addr, strconv.Itoa(port)))
		if err != nil {
			for _, c := range conns {
				_ = c.Close()
			}
			return errors.Wrapf(err, "monitor: port %d", port)
		}
		conns = append(conns, c.(*net.UDPConn))
	}
	return m.Serve(ctx, conns...)
}

func (m *Monitor) Serve(ctx context.Context, conns ...*net.UDPConn) error {
	stop := context.AfterFunc(ctx, func() {
		for _, c := range conns {
			_ = c.Close()
		}
	})
	defer stop()
	errs := make(chan error, len(conns))
	for _, c := range conns {
		go func() { errs <- m.read(c) }()
	}
	var first error
	for range conns {
		if err := <-errs; err != nil && first == nil && ctx.Err() == nil {
			first = err
			for _, c := range conns {
				_ = c.Close()
			}
		}
	}
	return first
}

func (m *Monitor) read(conn *net.UDPConn) error {
	var buf [2048]byte
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf[:])
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return errors.Wrap(err, "monitor")
		}
		m.Observe(buf[:n], from.Addr())
	}
}

func (m *Monitor) Observe(packet []byte, from netip.Addr) {
	if m.Observer == nil {
		return
	}
	if d, ok := m.Discovery.Observe(packet, from); ok {
		m.Observer.Device(d)
	} else if b, ok := ParseBeat(packet); ok {
		m.Observer.Beat(b)
	} else if s, ok := ParseStatus(packet); ok {
		m.Observer.Status(s)
	}
}
