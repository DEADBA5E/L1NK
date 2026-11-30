package dbserver

import (
	"encoding/binary"
	"io"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

type Kind byte

const (
	KindBlob    Kind = 0x14
	KindNumber1 Kind = 0x0f
	KindNumber2 Kind = 0x10
	KindNumber4 Kind = 0x11
	KindString  Kind = 0x26
)

const maxField = 16 << 20

type Field struct {
	Blob   []byte
	Kind   Kind
	Number uint32
	String string
}

func Number(n uint32) Field { return Field{Kind: KindNumber4, Number: n} }

func Blob(b []byte) Field { return Field{Blob: b, Kind: KindBlob} }

func String(s string) Field { return Field{Kind: KindString, String: s} }

func (f Field) tag() byte {
	switch f.Kind {
	case KindString:
		return 0x02
	case KindBlob:
		return 0x03
	}
	return 0x06
}

func (f Field) Append(b []byte) []byte {
	b = append(b, byte(f.Kind))
	switch f.Kind {
	case KindNumber1:
		return append(b, byte(f.Number))
	case KindNumber2:
		return binary.BigEndian.AppendUint16(b, uint16(f.Number))
	case KindBlob:
		b = binary.BigEndian.AppendUint32(b, uint32(len(f.Blob)))
		return append(b, f.Blob...)
	case KindString:
		units := append(utf16.Encode([]rune(f.String)), 0)
		b = binary.BigEndian.AppendUint32(b, uint32(len(units)))
		for _, u := range units {
			b = binary.BigEndian.AppendUint16(b, u)
		}
		return b
	}
	return binary.BigEndian.AppendUint32(b, f.Number)
}

func ReadField(r io.Reader) (Field, error) {
	var kind [1]byte
	if _, err := io.ReadFull(r, kind[:]); err != nil {
		return Field{}, err
	}
	f := Field{Kind: Kind(kind[0])}
	switch f.Kind {
	case KindNumber1:
		var v [1]byte
		_, err := io.ReadFull(r, v[:])
		f.Number = uint32(v[0])
		return f, err
	case KindNumber2:
		var v [2]byte
		_, err := io.ReadFull(r, v[:])
		f.Number = uint32(binary.BigEndian.Uint16(v[:]))
		return f, err
	case KindNumber4:
		var v [4]byte
		_, err := io.ReadFull(r, v[:])
		f.Number = binary.BigEndian.Uint32(v[:])
		return f, err
	case KindBlob, KindString:
		var v [4]byte
		if _, err := io.ReadFull(r, v[:]); err != nil {
			return f, err
		}
		n := binary.BigEndian.Uint32(v[:])
		if f.Kind == KindString {
			if n > maxField/2 {
				return f, errors.Newf("dbserver: string of %d characters", n)
			}
			n *= 2
		}
		if n > maxField {
			return f, errors.Newf("dbserver: field of %d bytes", n)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return f, err
		}
		if f.Kind == KindBlob {
			f.Blob = buf
			return f, nil
		}
		units := make([]uint16, 0, n/2)
		for i := 0; i+1 < len(buf); i += 2 {
			units = append(units, binary.BigEndian.Uint16(buf[i:]))
		}
		for len(units) > 0 && units[len(units)-1] == 0 {
			units = units[:len(units)-1]
		}
		f.String = string(utf16.Decode(units))
		return f, nil
	}
	return f, errors.Newf("dbserver: unknown field kind %#x", kind[0])
}
