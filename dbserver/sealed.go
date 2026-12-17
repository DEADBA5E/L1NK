package dbserver

import (
	"encoding/binary"
	"io"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

// ! Cipher seals dbserver fields on the OMNIS-DUO's encrypted link. After the
// ! plaintext greeting and setup message, every field travels as a blob whose
// ! content is the field's value sealed on its own: numbers little-endian,
// ! blobs as they are and strings as NUL-terminated UTF-16LE. The kind each
// ! field had is implied by its position and the message's argument tags.
type Cipher interface {
	Open(sealed []byte) ([]byte, bool)
	Seal(value []byte) ([]byte, error)
}

func (f Field) value() []byte {
	switch f.Kind {
	case KindNumber1:
		return []byte{byte(f.Number)}
	case KindNumber2:
		return binary.LittleEndian.AppendUint16(nil, uint16(f.Number))
	case KindBlob:
		return f.Blob
	case KindString:
		var b []byte
		for _, u := range append(utf16.Encode([]rune(f.String)), 0) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
		return b
	}
	return binary.LittleEndian.AppendUint32(nil, f.Number)
}

func (f Field) appendSealed(b []byte, c Cipher) ([]byte, error) {
	sealed, err := c.Seal(f.value())
	if err != nil {
		return b, errors.Wrap(err, "dbserver: seal field")
	}
	return Blob(sealed).Append(b), nil
}

func readSealed(r io.Reader, c Cipher, kind Kind) (Field, error) {
	raw, err := ReadField(r)
	if err != nil {
		return Field{}, err
	}
	if raw.Kind != KindBlob {
		return Field{}, errors.Newf("dbserver: sealed field of kind %#x", byte(raw.Kind))
	}
	v, ok := c.Open(raw.Blob)
	if !ok {
		return Field{}, errors.New("dbserver: sealed field does not open")
	}
	f := Field{Kind: kind}
	switch kind {
	case KindNumber1, KindNumber2, KindNumber4:
		var n [4]byte
		copy(n[:], v)
		f.Number = binary.LittleEndian.Uint32(n[:])
	case KindBlob:
		f.Blob = v
	case KindString:
		units := make([]uint16, 0, len(v)/2)
		for i := 0; i+1 < len(v); i += 2 {
			units = append(units, binary.LittleEndian.Uint16(v[i:]))
		}
		for len(units) > 0 && units[len(units)-1] == 0 {
			units = units[:len(units)-1]
		}
		f.String = string(utf16.Decode(units))
	}
	return f, nil
}

// ! AppendSealed appends m with every field sealed by c.
func (m Message) AppendSealed(b []byte, c Cipher) ([]byte, error) {
	tags := make([]byte, len(m.Args))
	for i, a := range m.Args {
		tags[i] = a.tag()
	}
	fields := []Field{
		Number(Magic), Number(m.TxID), {Kind: KindNumber2, Number: uint32(m.Type)},
		{Kind: KindNumber1, Number: uint32(len(m.Args))}, Blob(tags),
	}
	for _, a := range m.Args {
		if a.Kind == KindBlob && len(a.Blob) == 0 {
			continue
		}
		fields = append(fields, a)
	}
	var err error
	for _, f := range fields {
		if b, err = f.appendSealed(b, c); err != nil {
			return b, err
		}
	}
	return b, nil
}

// ! ReadSealedMessage reads a message whose fields c sealed.
func ReadSealedMessage(r io.Reader, c Cipher) (Message, error) {
	magic, err := readSealed(r, c, KindNumber4)
	if err != nil {
		return Message{}, err
	}
	if magic.Number != Magic {
		return Message{}, errors.Newf("dbserver: bad message magic %#x", magic.Number)
	}
	var head [4]Field
	for i, kind := range []Kind{KindNumber4, KindNumber2, KindNumber1, KindBlob} {
		if head[i], err = readSealed(r, c, kind); err != nil {
			return Message{}, errors.Wrap(err, "dbserver: message header")
		}
	}
	m := Message{TxID: head[0].Number, Type: uint16(head[1].Number)}
	argc, tags := int(head[2].Number), head[3].Blob
	if len(tags) < argc {
		return Message{}, errors.Newf("dbserver: %d argument tags for %d arguments", len(tags), argc)
	}
	for i := range argc {
		if tags[i] == 0x03 && i > 0 && m.Args[i-1].Kind == KindNumber4 && m.Args[i-1].Number == 0 {
			m.Args = append(m.Args, Blob(nil))
			continue
		}
		kind := KindNumber4
		switch tags[i] {
		case 0x02:
			kind = KindString
		case 0x03:
			kind = KindBlob
		}
		a, err := readSealed(r, c, kind)
		if err != nil {
			return Message{}, errors.Wrapf(err, "dbserver: argument %d", i)
		}
		m.Args = append(m.Args, a)
	}
	return m, nil
}
