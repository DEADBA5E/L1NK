package l1nk

import (
	"cmp"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
)

const (
	rekordboxDevice     = 0x29
	rekordboxLastDevice = 0x2c
	typeSettingsQuery   = 0x30
)

var rekordboxClaimDevices = []byte{0x11, 0x12, 0x29, 0x2a, 0x2b, 0x2c}

func rbDiscovery(typ byte, rest ...byte) []byte {
	b := append([]byte(packetMagic), typ, 0x00)
	name := make([]byte, 20)
	copy(name, deviceName)
	b = append(b, name...)
	b = append(b, 0x01, 0x03, 0x00, byte(0x20+4+len(rest)))
	return append(b, rest...)
}

func rbHeader(typ byte, rest ...byte) []byte {
	b := append([]byte(packetMagic), typ)
	name := make([]byte, 20)
	copy(name, deviceName)
	b = append(b, name...)
	b = append(b, 0x01)
	return append(b, rest...)
}

func (a *Announcer) rbClaim1(counter byte) []byte {
	return rbDiscovery(0x00, append([]byte{counter, 0x04}, a.MAC[:]...)...)
}

func (a *Announcer) rbClaim2(device, counter byte) []byte {
	rest := append(append([]byte(nil), a.Addr.AsSlice()...), a.MAC[:]...)
	return rbDiscovery(0x02, append(rest, device, counter, 0x04, 0x01)...)
}

func (a *Announcer) rbGoodbye() []byte {
	return rbDiscovery(0x08, append([]byte{a.Number}, a.Addr.AsSlice()...)...)
}

func (a *Announcer) rbKeepAlive(peers byte) []byte {
	rest := append([]byte{a.Number, 0x01}, a.MAC[:]...)
	rest = append(rest, a.Addr.AsSlice()...)
	flags := byte(0x08)
	if a.Encrypted {
		flags |= 0x80
	}
	return rbDiscovery(0x06, append(rest, peers, 0x01, 0x00, 0x00, 0x04, flags)...)
}

func (a *Announcer) rbHostInfo() []byte {
	b := rbHeader(0x11, 0x01, a.Number, 0x01, 0x04, a.Number, 0x01, 0x00, 0x00)
	b = append(b, make([]byte, 296-len(b))...)
	copy(b[0x28:], utf16be(a.Name, len(b)-0x28))
	return b
}

func (a *Announcer) rbLinkState() []byte {
	b := rbHeader(0x16, 0x01, a.Number)
	return append(b, make([]byte, 48-len(b))...)
}

func (a *Announcer) rbMediaResponse(slot byte) []byte {
	b := rbHeader(0x06, 0x01, a.Number, 0x00, 0x9c)
	b = append(b, make([]byte, 192-len(b))...)
	b[0x27] = a.Number
	b[0x2b] = slot
	copy(b[0x2c:0x6c], utf16be(a.Name, 0x40))
	binary.BigEndian.PutUint16(b[0xa6:], uint16(min(a.Tracks, 0xffff)))
	b[0xaa], b[0xab] = 0x01, 0x01
	binary.BigEndian.PutUint16(b[0xae:], uint16(a.Playlists))
	return b
}

func (a *Announcer) rbSettings() []byte {
	b := rbHeader(0x31, 0x03, a.Number, 0x00, 0x08, 0x06)
	return append(b, make([]byte, 44-len(b))...)
}

func (a *Announcer) rbSyncInfo() []byte {
	b := rbHeader(0x47, 0x01, a.Number, 0x00, 0x24, a.Number, 0x04, 0x00, 0x00, 0x12, 0x34, 0x56, 0x78, 0x00, 0x00, 0x00, 0x01)
	b = append(b, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01)
	b = append(b, make([]byte, 72-len(b))...)
	if a.Waveform != 0 {
		b[waveformColorOffset] = byte(a.Waveform)
	}
	return b
}

type rbPeers struct {
	ip map[string]bool
	mu sync.Mutex
}

func (p *rbPeers) seen(ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ip == nil {
		p.ip = map[string]bool{}
	}
	p.ip[ip] = true
}

func (p *rbPeers) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ip)
}

func (a *Announcer) serveRekordbox(ctx context.Context, discovery, media *net.UDPConn) error {
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := cmp.Or(a.Announce, discovery)
	stop := context.AfterFunc(ctx, func() {
		if parent.Err() != nil {
			a.goodbye(out)
		}
		_ = discovery.Close()
		_ = media.Close()
		_ = out.Close()
	})
	defer stop()
	met, peers := newMeetings(a.Number), &rbPeers{}
	errs := make(chan error, 2)
	go func() { errs <- a.rbDiscover(ctx, discovery, peers) }()
	go func() { errs <- a.rbRespond(ctx, media, met) }()
	bcast := net.UDPAddrFromAddrPort(netip.AddrPortFrom(a.Broadcast, DiscoveryPort))
	go func() {
		err := a.rbAnnounce(ctx, peers, met, func(b []byte, to *net.UDPAddr) error {
			_, err := a.send(out, b, cmp.Or(to, bcast))
			return err
		})
		if err != nil {
			errs <- errors.Wrap(err, "rekordbox: announce")
		}
	}()
	err := <-errs
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// ! rbAnnounce stops only when send fails, which is when the socket is closed. A packet that can't leave,
// ! as when the network drops, is skipped, so players find this source again once the network is back.
func (a *Announcer) rbAnnounce(ctx context.Context, peers *rbPeers, met *meetings, send func(b []byte, to *net.UDPAddr) error) error {
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	for c := byte(1); c <= 3; c++ {
		if err := send(a.rbClaim1(c), nil); err != nil || !wait(300*time.Millisecond) {
			return err
		}
	}
	for c := byte(1); c <= 6; c++ {
		for _, d := range rekordboxClaimDevices {
			if err := send(a.rbClaim2(d, c), nil); err != nil || !wait(200*time.Millisecond) {
				return err
			}
		}
	}
	a.trace("rekordbox: online as device " + a.Name)
	for {
		forgotten := met.forgotten(time.Now())
		for _, player := range forgotten {
			a.trace("rekordbox: rejoining " + player.String() + ", which forgot this source")
			if err := send(a.rbGoodbye(), net.UDPAddrFromAddrPort(netip.AddrPortFrom(player, DiscoveryPort))); err != nil {
				return err
			}
		}
		if len(forgotten) == 0 {
			if err := send(a.rbKeepAlive(byte(peers.count()+1)), nil); err != nil {
				return err
			}
		}
		if !wait(untilTurn(time.Now(), a.Number)) {
			return nil
		}
	}
}

func (a *Announcer) rbDiscover(ctx context.Context, discovery *net.UDPConn, peers *rbPeers) error {
	clash := a.clash()
	var buf [2048]byte
	for {
		n, from, err := discovery.ReadFromUDPAddrPort(buf[:])
		if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
			return nil
		}
		if err != nil {
			continue
		}
		if n < 0x24 || string(buf[:10]) != packetMagic || buf[0x0a] != typeKeepAlive {
			continue
		}
		host := from.Addr().Unmap()
		if n > 36 && clash.move(buf[36], host) {
			return errNumberTaken
		}
		if host != a.Addr {
			peers.seen(host.String())
			a.device(buf[:n], host)
		}
	}
}

func (a *Announcer) rbRespond(ctx context.Context, media *net.UDPConn, met *meetings) error {
	reply := func(b []byte, to netip.Addr, label string) {
		_, _ = a.send(media, b, net.UDPAddrFromAddrPort(netip.AddrPortFrom(to, MediaPort)))
		if a.Trace != nil {
			a.Trace("rekordbox: -> " + label + " to " + to.String())
		}
	}
	var buf [2048]byte
	for {
		n, from, err := media.ReadFromUDPAddrPort(buf[:])
		if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
			return nil
		}
		if err != nil {
			continue
		}
		src := from.Addr().Unmap()
		pkt := buf[:n]
		var seal func([]byte) []byte
		if n >= 10 && string(pkt[:10]) != packetMagic {
			dec, s, ok := a.openMedia(src.String(), pkt)
			if !ok || s == nil {
				continue
			}
			pkt, seal = dec, s
		}
		if len(pkt) < 0x24 {
			continue
		}
		a.observe(pkt)
		met.heard(time.Now(), pkt[0x0a], src)
		b, label := a.rbReply(pkt)
		if b == nil {
			continue
		}
		if seal != nil {
			b, label = seal(b), "sealed "+label
		}
		reply(b, src, label)
		if pkt[0x0a] == typeNameQuery || pkt[0x0a] == typeSettingsQuery {
			go a.rbLinkPulse(ctx, media, src, seal)
		}
	}
}

func (a *Announcer) rbReply(pkt []byte) ([]byte, string) {
	if len(pkt) < 0x24 {
		return nil, ""
	}
	switch pkt[0x0a] {
	case typeMediaQuery:
		if len(pkt) < 0x30 {
			return nil, ""
		}
		return a.rbMediaResponse(pkt[0x2f]), "0x06 media response"
	case typeNameQuery:
		return a.rbHostInfo(), "0x11 host info"
	case typeSettingsQuery:
		return a.rbSettings(), "0x31 settings"
	case typeLinkQuery:
		return a.rbSyncInfo(), "0x47 sync info"
	}
	return nil, ""
}

func (a *Announcer) rbLinkPulse(ctx context.Context, media *net.UDPConn, to netip.Addr, seal func([]byte) []byte) {
	for _, d := range []time.Duration{1200 * time.Millisecond, 2300 * time.Millisecond} {
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
		b := a.rbLinkState()
		if seal != nil {
			b = seal(b)
		}
		for range 2 {
			_, _ = a.send(media, b, net.UDPAddrFromAddrPort(netip.AddrPortFrom(to, MediaPort)))
		}
	}
}
