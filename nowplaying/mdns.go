package nowplaying

import (
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/cockroachdb/errors"
	"github.com/grandcat/zeroconf"
)

const (
	Domain  = "local."
	Role    = "watch"
	Service = "_l1nk._tcp"
)

type Peer struct {
	API      string `json:"api"`
	Addr     string `json:"addr"`
	Instance string `json:"instance"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Version  string `json:"version"`
}

func TXT(name, version string) []string {
	return []string{"name=" + name, "role=" + Role, "version=" + version, "api=" + APIPath}
}

func Advertise(name, version string, port int, ifaces []net.Interface) (func(), error) {
	s, err := zeroconf.Register(Instance(name, port, ifaces), Service, Domain, port, TXT(name, version), ifaces)
	if err != nil {
		return nil, errors.Wrap(err, "nowplaying: advertise")
	}
	return s.Shutdown, nil
}

func Instance(name string, port int, ifaces []net.Interface) string {
	if port != DefaultPort {
		name += "-" + strconv.Itoa(port)
	}
	if len(ifaces) == 0 {
		ifaces, _ = net.Interfaces()
	}
	for _, i := range ifaces {
		if i.Flags&net.FlagLoopback == 0 && len(i.HardwareAddr) == 6 {
			return name + "-" + hex.EncodeToString(i.HardwareAddr[3:])
		}
	}
	return name
}

func Browse(ctx context.Context, ifaces []net.Interface, found func(Peer)) error {
	var opts []zeroconf.ClientOption
	if len(ifaces) > 0 {
		opts = append(opts, zeroconf.SelectIfaces(ifaces))
	}
	r, err := zeroconf.NewResolver(opts...)
	if err != nil {
		return errors.Wrap(err, "nowplaying: browse")
	}
	entries := make(chan *zeroconf.ServiceEntry)
	go func() {
		for e := range entries {
			if p, ok := peer(e); ok {
				found(p)
			}
		}
	}()
	if err := r.Browse(ctx, Service, Domain, entries); err != nil {
		return errors.Wrap(err, "nowplaying: browse")
	}
	<-ctx.Done()
	return nil
}

func peer(e *zeroconf.ServiceEntry) (Peer, bool) {
	p := Peer{Instance: e.Instance}
	for _, kv := range e.Text {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "api":
			p.API = v
		case "name":
			p.Name = v
		case "role":
			p.Role = v
		case "version":
			p.Version = v
		}
	}
	for _, ip := range e.AddrIPv4 {
		if a, ok := netip.AddrFromSlice(ip.To4()); ok {
			p.Addr = netip.AddrPortFrom(a, uint16(e.Port)).String()
			return p, true
		}
	}
	for _, ip := range e.AddrIPv6 {
		if a, ok := netip.AddrFromSlice(ip); ok && !a.IsLinkLocalUnicast() {
			p.Addr = net.JoinHostPort(a.String(), strconv.Itoa(e.Port))
			return p, true
		}
	}
	return p, false
}
