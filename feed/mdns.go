package feed

import (
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/cockroachdb/errors"
	"github.com/grandcat/zeroconf"

	"github.com/DEADBA5E/L1NK/internal/nic"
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
	ips := addrs(ifaces)
	if len(ips) == 0 {
		return nil, errors.New("feed: advertise: no network address yet")
	}
	instance := Instance(name, port, ifaces)
	s, err := zeroconf.RegisterProxy(instance, Service, Domain, port, Host(name, port, ifaces), ips, TXT(name, version), ifaces)
	if err != nil {
		return nil, errors.Wrap(err, "feed: advertise")
	}
	return s.Shutdown, nil
}

func Instance(name string, port int, ifaces []net.Interface) string {
	if port != DefaultPort {
		name += "-" + strconv.Itoa(port)
	}
	if id := hardware(ifaces); id != "" {
		return name + "-" + id
	}
	return name
}

func Host(name string, port int, ifaces []net.Interface) string {
	host, _, _ := strings.Cut(name, ".")
	parts := []string{}
	for _, p := range []string{host, hardware(ifaces)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if port != DefaultPort {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(append(parts, "l1nk"), "-")
}

func hardware(ifaces []net.Interface) string {
	if len(ifaces) == 0 {
		ifaces, _ = nic.All()
	}
	for _, i := range ifaces {
		if i.Flags&net.FlagLoopback == 0 && len(i.HardwareAddr) == 6 {
			return hex.EncodeToString(i.HardwareAddr[3:])
		}
	}
	return ""
}

func addrs(ifaces []net.Interface) []string {
	if len(ifaces) == 0 {
		ifaces, _ = nic.All()
	}
	var ips []string
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := nic.Addrs(i)
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLinkLocalUnicast() {
				ips = append(ips, p.Addr().String())
			}
		}
	}
	return ips
}

func Browse(ctx context.Context, ifaces []net.Interface, found func(Peer)) error {
	var opts []zeroconf.ClientOption
	if len(ifaces) > 0 {
		opts = append(opts, zeroconf.SelectIfaces(ifaces))
	}
	r, err := zeroconf.NewResolver(opts...)
	if err != nil {
		return errors.Wrap(err, "feed: browse")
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
		return errors.Wrap(err, "feed: browse")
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
