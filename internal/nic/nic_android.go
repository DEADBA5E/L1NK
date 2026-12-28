// ! Android refuses the netlink requests package net makes to list interfaces, but its own getifaddrs works. It leaves out MAC addresses, so each interface gets a locally administered one made from its IPv4 address.
package nic

/*
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <sys/socket.h>
*/
import "C"

import (
	"net"
	"unsafe"

	"github.com/cockroachdb/errors"
)

type entry struct {
	iface net.Interface
	addrs []net.Addr
}

func Addrs(i net.Interface) ([]net.Addr, error) {
	entries, err := read()
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.iface.Name == i.Name {
			return e.addrs, nil
		}
	}
	return nil, nil
}

func All() ([]net.Interface, error) {
	entries, err := read()
	if err != nil {
		return nil, err
	}
	ifaces := make([]net.Interface, 0, len(entries))
	for _, e := range entries {
		ifaces = append(ifaces, e.iface)
	}
	return ifaces, nil
}

func Multicast() []net.Interface {
	const want = net.FlagUp | net.FlagMulticast
	all, _ := All()
	var ifaces []net.Interface
	for _, i := range all {
		if i.Flags&want == want && i.Flags&net.FlagLoopback == 0 && len(i.HardwareAddr) == 6 {
			ifaces = append(ifaces, i)
		}
	}
	return ifaces
}

func read() ([]*entry, error) {
	var list *C.struct_ifaddrs
	if r, err := C.getifaddrs(&list); r != 0 {
		return nil, errors.Wrap(err, "getifaddrs")
	}
	defer C.freeifaddrs(list)
	var entries []*entry
	byName := map[string]*entry{}
	for a := list; a != nil; a = a.ifa_next {
		name := C.GoString(a.ifa_name)
		e := byName[name]
		if e == nil {
			e = &entry{iface: net.Interface{Flags: flags(uint(a.ifa_flags)), Index: int(C.if_nametoindex(a.ifa_name)), Name: name}}
			byName[name] = e
			entries = append(entries, e)
		}
		if n := prefix(a.ifa_addr, a.ifa_netmask); n != nil {
			e.addrs = append(e.addrs, n)
			if ip := n.IP.To4(); ip != nil && e.iface.HardwareAddr == nil && !ip.IsLoopback() {
				e.iface.HardwareAddr = net.HardwareAddr{0x02, 0x00, ip[0], ip[1], ip[2], ip[3]}
			}
		}
	}
	return entries, nil
}

func prefix(addr, mask *C.struct_sockaddr) *net.IPNet {
	if addr == nil || mask == nil {
		return nil
	}
	switch addr.sa_family {
	case C.AF_INET:
		ip := (*C.struct_sockaddr_in)(unsafe.Pointer(addr))
		m := (*C.struct_sockaddr_in)(unsafe.Pointer(mask))
		return &net.IPNet{IP: C.GoBytes(unsafe.Pointer(&ip.sin_addr), 4), Mask: C.GoBytes(unsafe.Pointer(&m.sin_addr), 4)}
	case C.AF_INET6:
		ip := (*C.struct_sockaddr_in6)(unsafe.Pointer(addr))
		m := (*C.struct_sockaddr_in6)(unsafe.Pointer(mask))
		return &net.IPNet{IP: C.GoBytes(unsafe.Pointer(&ip.sin6_addr), 16), Mask: C.GoBytes(unsafe.Pointer(&m.sin6_addr), 16)}
	}
	return nil
}

func flags(raw uint) net.Flags {
	var f net.Flags
	for bit, flag := range map[uint]net.Flags{
		C.IFF_BROADCAST: net.FlagBroadcast, C.IFF_LOOPBACK: net.FlagLoopback, C.IFF_MULTICAST: net.FlagMulticast,
		C.IFF_POINTOPOINT: net.FlagPointToPoint, C.IFF_RUNNING: net.FlagRunning, C.IFF_UP: net.FlagUp,
	} {
		if raw&bit != 0 {
			f |= flag
		}
	}
	return f
}
