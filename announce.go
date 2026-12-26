package l1nk

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
	"golang.org/x/net/ipv4"
)

const (
	ComputerType        = 4
	KeepAlive           = 1500 * time.Millisecond
	MediaPort           = 50002
	RekordboxSlot       = 4
	StatusInterval      = 100 * time.Millisecond
	deviceName          = "rekordbox"
	packetMagic         = "Qspt1WmJOL"
	typeHello           = 0x16
	typeLinkInfo        = 0x47
	typeLinkQuery       = 0x46
	typeLoadTrack       = 0x19
	typeMediaQuery      = 0x05
	typeMediaReply      = 0x06
	typeName            = 0x11
	typeNameQuery       = 0x10
	typeStatus          = 0x29
	typeStatusCDJ       = 0x0a
	waveformColorOffset = 50
)

type WaveformColor byte

const (
	Waveform3Band WaveformColor = 4
	WaveformBlue  WaveformColor = 1
	WaveformRGB   WaveformColor = 3
)

type Announcer struct {
	Addr      netip.Addr
	Announce  *net.UDPConn
	Broadcast netip.Addr
	Encrypted bool
	MAC       [6]byte
	Name      string
	Number    byte
	Observer  Observer
	Playlists int
	Rekordbox bool
	Trace     func(event string)
	Tracks    int
	Waveform  WaveformColor
	failing   bool
	link      *controlLink
	moves     bool
	mu        sync.Mutex
	players   map[netip.Addr]bool
	seen      Discovery
	statuses  map[byte]string
}

func (a *Announcer) device(packet []byte, from netip.Addr) {
	if a.Observer == nil {
		return
	}
	if d, ok := a.seen.Observe(packet, from); ok {
		a.Observer.Device(d)
	}
}

func (a *Announcer) observe(packet []byte) {
	st, ok := ParseStatus(packet)
	if !ok {
		return
	}
	if a.Observer != nil {
		a.Observer.Status(st)
	}
	if a.Trace == nil {
		return
	}
	event := st.String()
	a.mu.Lock()
	if a.statuses == nil {
		a.statuses = map[byte]string{}
	}
	changed := a.statuses[st.Player] != event
	a.statuses[st.Player] = event
	a.mu.Unlock()
	if changed {
		a.Trace("status " + event)
	}
}

func header(b []byte, typ byte, subtype bool) []byte {
	b = append(b, packetMagic...)
	b = append(b, typ)
	if subtype {
		b = append(b, 0)
	}
	name := make([]byte, 20)
	copy(name, deviceName)
	return append(b, name...)
}

func utf16be(s string, size int) []byte {
	b := make([]byte, size)
	for i, u := range utf16.Encode([]rune(s)) {
		if 2*i+1 >= size {
			break
		}
		binary.BigEndian.PutUint16(b[2*i:], u)
	}
	return b
}

func (a *Announcer) claimPacket(n byte) []byte {
	b := header(nil, 0x00, true)
	b = append(b, 1, 3, 0, 44, n, ComputerType)
	return append(b, a.MAC[:]...)
}

func (a *Announcer) numberPacket(n byte) []byte {
	b := header(nil, 0x02, true)
	b = append(b, 1, 3, 0, 50)
	b = append(b, a.Addr.AsSlice()...)
	b = append(b, a.MAC[:]...)
	return append(b, a.Number, n, ComputerType, 1)
}

func (a *Announcer) keepAlivePacket(peers byte) []byte {
	b := header(nil, 0x06, true)
	b = append(b, 1, 3, 0, 54, a.Number, 1)
	b = append(b, a.MAC[:]...)
	b = append(b, a.Addr.AsSlice()...)
	return append(b, peers, 1, 0, 0, ComputerType, 0x88)
}

func (a *Announcer) mediaPacket(typ byte, size int) []byte {
	b := header(nil, typ, false)
	b = append(b, 1, 1, a.Number)
	b = binary.BigEndian.AppendUint16(b, uint16(size-36))
	return append(b, make([]byte, size-len(b))...)
}

func (a *Announcer) mediaReply() []byte {
	b := a.mediaPacket(typeMediaReply, 192)
	binary.BigEndian.PutUint32(b[36:], uint32(a.Number))
	binary.BigEndian.PutUint32(b[40:], RekordboxSlot)
	copy(b[44:108], utf16be(deviceName, 64))
	binary.BigEndian.PutUint16(b[166:], uint16(min(a.Tracks, 0xffff)))
	b[170], b[171] = 1, 1
	binary.BigEndian.PutUint32(b[172:], uint32(a.Playlists))
	return b
}

func (a *Announcer) linkInfo() []byte {
	b := a.mediaPacket(typeLinkInfo, 72)
	copy(b[36:], []byte{a.Number, RekordboxSlot, 0, 0, 0x12, 0x34, 0x56, 0x78, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1})
	if a.Waveform != 0 {
		b[waveformColorOffset] = byte(a.Waveform)
	}
	return b
}

func (a *Announcer) namePacket() []byte {
	b := a.mediaPacket(typeName, 296)
	copy(b[36:], []byte{a.Number, 1, 0, 0})
	copy(b[40:], utf16be(a.Name, len(b)-40))
	return b
}

func (a *Announcer) statusPacket() []byte {
	b := a.mediaPacket(typeStatus, 56)
	copy(b[36:], []byte{a.Number, 0, 0, 0xc0, 0, 0x10, 0, 0, 0, 0, 0, 0, 0, 0x10, 0, 0, 0, 9, 0xff, 0})
	return b
}

func (a *Announcer) helloPacket() []byte {
	b := a.mediaPacket(typeHello, 48)
	binary.BigEndian.PutUint16(b[34:], 0)
	return b
}

func (a *Announcer) Reply(packet []byte, from netip.Addr) (netip.Addr, []byte) {
	if len(packet) < 36 || string(packet[:10]) != packetMagic {
		return netip.Addr{}, nil
	}
	switch packet[10] {
	case typeMediaQuery:
		if len(packet) < 48 || packet[43] != a.Number {
			return netip.Addr{}, nil
		}
		return from, a.mediaReply()
	case typeLinkQuery:
		return from, a.linkInfo()
	case typeNameQuery:
		return from, a.namePacket()
	}
	return netip.Addr{}, nil
}

func (a *Announcer) send(conn *net.UDPConn, p []byte, to *net.UDPAddr) (bool, error) {
	_, err := ipv4.NewPacketConn(conn).WriteTo(p, &ipv4.ControlMessage{Src: a.Addr.AsSlice()}, to)
	if errors.Is(err, net.ErrClosed) {
		return false, err
	}
	a.mu.Lock()
	changed := (err != nil) != a.failing
	a.failing = err != nil
	a.mu.Unlock()
	if changed && a.Trace != nil {
		if err != nil {
			a.Trace("announce: sends failing: " + err.Error())
		} else {
			a.Trace("announce: sends working again")
		}
	}
	return err == nil, nil
}

func (a *Announcer) greet(conn *net.UDPConn, d Device) error {
	a.mu.Lock()
	seen := a.players[d.Address]
	a.mu.Unlock()
	if seen || d.Kind != Player {
		return nil
	}
	to := net.UDPAddrFromAddrPort(netip.AddrPortFrom(d.Address, MediaPort))
	for _, p := range [][]byte{a.namePacket(), a.helloPacket()} {
		ok, err := a.send(conn, p, to)
		if err != nil {
			return errors.Wrap(err, "announce: greet")
		}
		if !ok {
			return nil
		}
	}
	a.mu.Lock()
	if a.players == nil {
		a.players = map[netip.Addr]bool{}
	}
	a.players[d.Address] = true
	a.mu.Unlock()
	return nil
}

func (a *Announcer) pickNumber(ctx context.Context, discovery, media *net.UDPConn, pool []byte) (err error) {
	bcast := net.UDPAddrFromAddrPort(netip.AddrPortFrom(a.Broadcast, DiscoveryPort))
	picker := numberPicker{addr: a.Addr, conn: discovery, pool: pool, send: func(number, count byte) error {
		a.Number = number
		_, err := a.send(media, a.numberPacket(count), bcast)
		return errors.Wrap(err, "announce: number")
	}, trace: a.trace}
	a.Number, err = picker.pick(ctx)
	return err
}

func (a *Announcer) trace(event string) {
	if a.Trace != nil {
		a.Trace(event)
	}
}

func (a *Announcer) clash() *numberClash {
	return &numberClash{addr: a.Addr, fixed: !a.moves, number: a.Number, trace: a.trace}
}

// ! goodbye tells players to drop this source, which they otherwise keep for several seconds and confuse
// ! with the next one that uses its number.
func (a *Announcer) goodbye(conn *net.UDPConn) {
	bcast := net.UDPAddrFromAddrPort(netip.AddrPortFrom(a.Broadcast, DiscoveryPort))
	for range 3 {
		_, _ = a.send(conn, a.rbGoodbye(), bcast)
	}
}

func (a *Announcer) Serve(ctx context.Context, discovery *net.UDPConn, media *net.UDPConn) error {
	if a.Rekordbox {
		return a.serveRekordbox(ctx, discovery, media)
	}
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		if parent.Err() != nil {
			a.goodbye(media)
		}
		_ = discovery.Close()
		_ = media.Close()
	})
	defer stop()
	bcast := net.UDPAddrFromAddrPort(netip.AddrPortFrom(a.Broadcast, DiscoveryPort))
	var d Discovery
	claimed, met := make(chan struct{}), newMeetings(a.Number)
	errs := make(chan error, 4)
	go func() {
		to := net.UDPAddrFromAddrPort(netip.AddrPortFrom(a.Broadcast, MediaPort))
		tick := time.NewTicker(StatusInterval)
		defer tick.Stop()
		for {
			pkt := a.statusPacket()
			if _, err := a.send(media, pkt, to); err != nil {
				errs <- errors.Wrap(err, "announce: status")
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	go func() {
		for n := byte(1); n <= 3; n++ {
			if _, err := a.send(media, a.claimPacket(n), bcast); err != nil {
				errs <- errors.Wrap(err, "announce: claim")
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
		for n := byte(1); n <= 3; n++ {
			if _, err := a.send(media, a.numberPacket(n), bcast); err != nil {
				errs <- errors.Wrap(err, "announce: claim")
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		for first := true; ; first = false {
			peers := byte(min(len(d.Devices())+1, 255))
			err := a.keepAlive(met, a.keepAlivePacket(peers), func(b []byte, to netip.Addr) error {
				_, err := a.send(media, b, net.UDPAddrFromAddrPort(netip.AddrPortFrom(to, DiscoveryPort)))
				return err
			})
			if err != nil {
				errs <- errors.Wrap(err, "announce: keepalive")
				return
			}
			if first {
				close(claimed)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(untilTurn(time.Now(), a.Number)):
			}
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-claimed:
		}
		time.Sleep(KeepAlive)
		clash := a.clash()
		for {
			dev, err := d.Read(discovery)
			if errors.Is(err, net.ErrClosed) {
				errs <- errors.Wrap(err, "announce: discovery")
				return
			}
			if err != nil {
				continue
			}
			if clash.move(dev.Number, dev.Address) {
				errs <- errNumberTaken
				return
			}
			if dev.Address != a.Addr {
				if a.Observer != nil {
					a.Observer.Device(dev)
				}
				if err := a.greet(media, dev); err != nil {
					errs <- err
					return
				}
			}
		}
	}()
	go func() {
		var buf [2048]byte
		for {
			n, from, err := media.ReadFromUDPAddrPort(buf[:])
			if errors.Is(err, net.ErrClosed) {
				errs <- errors.Wrap(err, "announce: media")
				return
			}
			if err != nil {
				continue
			}
			pkt := buf[:n]
			src := from.Addr().Unmap()
			host := src.String()
			if n < 10 || string(buf[:10]) == packetMagic {
				a.observe(pkt)
				if len(pkt) > 10 {
					met.heard(time.Now(), pkt[10], src)
				}
				to, reply := a.Reply(pkt, src)
				if reply == nil {
					continue
				}
				replies := [][]byte{reply}
				if pkt[10] == typeNameQuery {
					replies = append(replies, a.helloPacket())
				}
				for _, r := range replies {
					if _, err := a.send(media, r, net.UDPAddrFromAddrPort(netip.AddrPortFrom(to, MediaPort))); err != nil {
						errs <- errors.Wrap(err, "announce: media reply")
						return
					}
				}
				continue
			}
			dec, seal, ok := a.openMedia(host, pkt)
			if !ok {
				continue
			}
			a.observe(dec)
			if seal == nil {
				continue
			}
			reply, label := a.rbReply(dec)
			if reply == nil {
				continue
			}
			if _, err := a.send(media, seal(reply), net.UDPAddrFromAddrPort(netip.AddrPortFrom(src, MediaPort))); err != nil {
				errs <- errors.Wrap(err, "announce: media reply")
				return
			}
			if a.Trace != nil {
				a.Trace("media tx sealed " + label + " to " + host)
			}
			if dec[10] == typeNameQuery {
				go a.rbLinkPulse(ctx, media, src, seal)
			}
		}
	}()
	err := <-errs
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func LoadTrackPacket(from, player byte, track uint32) []byte {
	b := header(nil, typeLoadTrack, false)
	b = append(b, 1, 1, from, 0, 0x34, from, 0, 0, 0, from, RekordboxSlot, 1, 0)
	b = binary.BigEndian.AppendUint32(b, track)
	b = append(b, 0, 0, 0, 0x32)
	b = append(b, make([]byte, 0x0c)...)
	b = append(b, player-1)
	return append(b, make([]byte, 0x17)...)
}
