package l1nk

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
)

const (
	claimInterval = 300 * time.Millisecond
	claims        = 4
	clashWait     = 3 * KeepAlive
	typeGoodbye   = 0x08
	typeKeepAlive = 0x06
	typeNumber    = 0x02
)

var errNumberTaken = errors.New("l1nk: device number taken")

type packetReader interface {
	ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error)
	SetReadDeadline(t time.Time) error
}

// ! automaticNumbers are the device numbers to pick from, or nil when the number is chosen by hand.
// ! A CDJ-3000 lists 17 and 18 as LINK and 41 to 44 as WLAN, and never shows a source on 19 or 20.
func automaticNumbers(mode Mode, number byte) []byte {
	if mode.rekordbox() && (number < FirstRekordbox || number > LastRekordbox) {
		number = 0
	}
	if number != 0 {
		return nil
	}
	var pool []byte
	if !mode.rekordbox() {
		for n := byte(FirstCDJ); n <= LastCDJ; n++ {
			pool = append(pool, n)
		}
	}
	for n := byte(FirstRekordbox); n <= LastRekordbox; n++ {
		pool = append(pool, n)
	}
	return pool
}

func numberIn(packet []byte) (typ, number byte, ok bool) {
	if len(packet) < 37 || string(packet[:10]) != packetMagic {
		return 0, 0, false
	}
	switch typ = packet[10]; typ {
	case typeGoodbye, typeKeepAlive:
		return typ, packet[36], true
	case typeNumber:
		if len(packet) >= 47 {
			return typ, packet[46], true
		}
	}
	return 0, 0, false
}

type numberPicker struct {
	addr  netip.Addr
	conn  packetReader
	pool  []byte
	send  func(number, count byte) error
	trace func(event string)
}

func (p *numberPicker) pick(ctx context.Context) (byte, error) {
	stop := context.AfterFunc(ctx, func() { _ = p.conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	for {
		held, err := p.listen(ctx)
		if err != nil {
			return 0, err
		}
		i := slices.IndexFunc(p.pool, func(n byte) bool { return !held[n].IsValid() })
		if i < 0 {
			return 0, errors.Newf("l1nk: device numbers %s are all in use on this network", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(p.pool)), ", "), "[]"))
		}
		kept, err := p.claim(ctx, p.pool[i])
		if err != nil {
			return 0, err
		}
		if kept {
			return p.pool[i], p.conn.SetReadDeadline(time.Time{})
		}
		p.trace("device number " + strconv.Itoa(int(p.pool[i])) + " was claimed by another device, picking again")
	}
}

// ! listen finds the numbers in use. A device that is still claiming may claim several numbers, as
// ! rekordbox does, so listen waits until it keeps one alive or goes quiet.
func (p *numberPicker) listen(ctx context.Context) (map[byte]netip.Addr, error) {
	const settle = 2*KeepAlive + claimInterval
	held, until := map[byte]netip.Addr{}, time.Now().Add(settle)
	claiming := map[netip.Addr]time.Time{}
	for {
		deadline := until
		for _, quiet := range claiming {
			if quiet.After(deadline) {
				deadline = quiet
			}
		}
		typ, number, from, err := p.read(ctx, deadline)
		if errors.Is(err, errQuiet) {
			return held, nil
		}
		if err != nil {
			return nil, err
		}
		switch typ {
		case typeGoodbye:
			if held[number] == from {
				delete(held, number)
			}
		case typeKeepAlive:
			held[number] = from
			delete(claiming, from)
		case typeNumber:
			if slices.Contains(p.pool, number) {
				claiming[from] = time.Now().Add(settle)
			}
		}
	}
}

// ! claim reports whether the number is kept. Of devices claiming it at once, the one with the lowest address keeps it.
func (p *numberPicker) claim(ctx context.Context, n byte) (bool, error) {
	for c := byte(1); c <= claims; c++ {
		if err := p.send(n, c); err != nil {
			return false, err
		}
		deadline := time.Now().Add(claimInterval)
		for {
			typ, number, from, err := p.read(ctx, deadline)
			if errors.Is(err, errQuiet) {
				break
			}
			if err != nil {
				return false, err
			}
			if number == n && (typ == typeKeepAlive || typ == typeNumber && from.Less(p.addr)) {
				return false, nil
			}
		}
	}
	return true, nil
}

var errQuiet = errors.New("l1nk: nothing heard")

func (p *numberPicker) read(ctx context.Context, deadline time.Time) (typ, number byte, from netip.Addr, err error) {
	if err := p.conn.SetReadDeadline(deadline); err != nil {
		return 0, 0, from, errors.Wrap(err, "l1nk: device number")
	}
	var buf [2048]byte
	for {
		if err := ctx.Err(); err != nil {
			return 0, 0, from, err
		}
		n, src, err := p.conn.ReadFromUDPAddrPort(buf[:])
		var timeout net.Error
		switch {
		case ctx.Err() != nil:
			return 0, 0, from, ctx.Err()
		case errors.As(err, &timeout) && timeout.Timeout():
			return 0, 0, from, errQuiet
		case errors.Is(err, net.ErrClosed):
			return 0, 0, from, errors.Wrap(err, "l1nk: device number")
		case err != nil:
			continue
		}
		from = src.Addr().Unmap()
		typ, number, ok := numberIn(buf[:n])
		if ok && from != p.addr {
			return typ, number, from, nil
		}
	}
}

// ! numberClash watches for another device on this number, as when two networks are joined. The higher
// ! address moves at once, and the lower one only if the other stays, since it may be fixed by hand.
type numberClash struct {
	addr   netip.Addr
	fixed  bool
	last   time.Time
	number byte
	since  time.Time
	trace  func(event string)
}

func (c *numberClash) move(number byte, from netip.Addr) bool {
	if number != c.number || from == c.addr {
		return false
	}
	now := time.Now()
	if c.last.IsZero() || now.Sub(c.last) > DeviceTimeout {
		c.since = now
		c.trace("device number " + strconv.Itoa(int(number)) + " is also used by " + from.String() + ", so players may show neither")
	}
	c.last = now
	return !c.fixed && (from.Less(c.addr) || now.Sub(c.since) >= clashWait)
}
