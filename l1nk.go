package l1nk

import (
	"bytes"
	"cmp"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	DeviceTimeout = 10 * time.Second
	DiscoveryPort = 50000
)

type Kind byte

const (
	Unknown Kind = iota
	Player
	Mixer
	Computer
)

func (k Kind) String() string {
	switch k {
	case Player:
		return "player"
	case Mixer:
		return "mixer"
	case Computer:
		return "computer"
	}
	return "unknown"
}

func kindOf(deviceType, number byte) Kind {
	switch {
	case deviceType == 2 || deviceType == 3:
		return Mixer
	case deviceType == 4 || number >= 0x11 && number <= 0x1f:
		return Computer
	case deviceType == 1 && number >= 1 && number <= 6:
		return Player
	}
	return Unknown
}

type Device struct {
	Address  netip.Addr
	Kind     Kind
	LastSeen time.Time
	MAC      [6]byte
	Model    string
	Number   byte
}

type Discovery struct {
	Clock   func() time.Time
	devices map[[6]byte]Device
	mu      sync.Mutex
}

func (d *Discovery) now() time.Time {
	if d.Clock != nil {
		return d.Clock()
	}
	return time.Now()
}

func (d *Discovery) Devices() []Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.expire()
	devices := slices.Collect(maps.Values(d.devices))
	slices.SortFunc(devices, func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.Number, b.Number), bytes.Compare(a.MAC[:], b.MAC[:]))
	})
	return devices
}

func (d *Discovery) Players() []Device {
	return slices.DeleteFunc(d.Devices(), func(device Device) bool { return device.Kind != Player })
}

func (d *Discovery) expire() {
	now := d.now()
	maps.DeleteFunc(d.devices, func(_ [6]byte, device Device) bool {
		return now.Sub(device.LastSeen) >= DeviceTimeout
	})
}

func (d *Discovery) Read(conn *net.UDPConn) (Device, error) {
	var packet [2048]byte
	for {
		n, source, err := conn.ReadFromUDPAddrPort(packet[:])
		if err != nil {
			return Device{}, err
		}
		if device, ok := d.Observe(packet[:n], source.Addr()); ok {
			return device, nil
		}
	}
}

func (d *Discovery) Observe(packet []byte, from netip.Addr) (Device, bool) {
	if len(packet) != 54 || string(packet[:10]) != packetMagic || packet[10] != 6 {
		return Device{}, false
	}
	device := Device{
		Address:  from.Unmap(),
		Kind:     kindOf(packet[52], packet[36]),
		LastSeen: d.now(),
		MAC:      [6]byte(packet[38:44]),
		Model:    name(packet[12:32]),
		Number:   packet[36],
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.devices == nil {
		d.devices = make(map[[6]byte]Device)
	}
	if device.Kind == Player {
		maps.DeleteFunc(d.devices, func(mac [6]byte, other Device) bool {
			return other.Kind == Player && other.Number == device.Number && mac != device.MAC
		})
	}
	d.devices[device.MAC] = device
	return device, true
}
