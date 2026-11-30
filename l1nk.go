package l1nk

import (
	"bytes"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
)

const DiscoveryPort = 50000

type Device struct {
	Address netip.Addr
	MAC     [6]byte
	Model   string
	Number  byte
}

type Discovery struct {
	devices map[[6]byte]Device
	mu      sync.RWMutex
}

func (d *Discovery) Devices() []Device {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return slices.Collect(maps.Values(d.devices))
}

func (d *Discovery) Read(conn *net.UDPConn) (Device, error) {
	var packet [2048]byte
	for {
		n, source, err := conn.ReadFromUDPAddrPort(packet[:])
		if err != nil {
			return Device{}, err
		}
		if n != 54 || string(packet[:10]) != "Qspt1WmJOL" || packet[10] != 6 {
			continue
		}
		device := Device{
			Address: source.Addr().Unmap(),
			MAC:     [6]byte(packet[38:44]),
			Model:   strings.TrimSpace(string(bytes.TrimRight(packet[12:32], "\x00"))),
			Number:  packet[36],
		}
		d.mu.Lock()
		if d.devices == nil {
			d.devices = make(map[[6]byte]Device)
		}
		d.devices[device.MAC] = device
		d.mu.Unlock()
		return device, nil
	}
}
