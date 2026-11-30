package nfs

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

var errShort = errors.New("nfs: short message")

func pad(n int) int {
	return (4 - n%4) % 4
}

type decoder struct {
	b   []byte
	err error
}

func (d *decoder) next(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n < 0 || n > len(d.b) {
		d.err = errShort
		return nil
	}
	p := d.b[:n]
	d.b = d.b[n:]
	return p
}

func (d *decoder) uint32() uint32 {
	p := d.next(4)
	if p == nil {
		return 0
	}
	return binary.BigEndian.Uint32(p)
}

func (d *decoder) opaque() []byte {
	n := int(d.uint32())
	p := d.next(n)
	d.next(pad(n))
	return p
}

func (d *decoder) handle() handle {
	var h handle
	copy(h[:], d.next(len(h)))
	return h
}

func (d *decoder) auth() {
	d.uint32()
	d.opaque()
}

func (d *decoder) name() string {
	b := d.opaque()
	if len(b)%2 != 0 || !bytes.Contains(b, []byte{0}) {
		return strings.TrimRight(string(b), "\x00")
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(units)), "\x00")
}

type encoder struct {
	b []byte
}

func (e *encoder) uint32(values ...uint32) {
	for _, v := range values {
		e.b = binary.BigEndian.AppendUint32(e.b, v)
	}
}

func (e *encoder) opaque(p []byte) {
	e.uint32(uint32(len(p)))
	e.b = append(e.b, p...)
	e.b = append(e.b, make([]byte, pad(len(p)))...)
}
