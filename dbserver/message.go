package dbserver

import (
	"io"

	"github.com/cockroachdb/errors"
)

const Magic = 0x872349ae

const (
	TypeAnlzTag      uint16 = 0x2c04
	TypeAnlzTag2EX   uint16 = 0x2d04
	TypeArtwork      uint16 = 0x2003
	TypeArtworkReply uint16 = 0x4002
	TypeAvailable    uint16 = 0x4000
	TypeBeatGrid     uint16 = 0x2204
	TypeCuesNXS2     uint16 = 0x2b04
	TypeFooter       uint16 = 0x4201
	TypeHeader       uint16 = 0x4001
	TypeItem         uint16 = 0x4101
	TypeMetadata     uint16 = 0x2002
	TypeOffset       uint16 = 0x3100
	TypeRender       uint16 = 0x3000
	TypeSetup        uint16 = 0x0000
	TypeTeardown     uint16 = 0x0100
	TypeTrackInfo    uint16 = 0x2102
	TypeWaveDetail   uint16 = 0x2904
	TypeWavePreview  uint16 = 0x2004
)

type Message struct {
	Args []Field
	TxID uint32
	Type uint16
}

func (m Message) Arg(i int) uint32 {
	if i < len(m.Args) {
		return m.Args[i].Number
	}
	return 0
}

func (m Message) Append(b []byte) []byte {
	b = Number(Magic).Append(b)
	b = Number(m.TxID).Append(b)
	b = Field{Kind: KindNumber2, Number: uint32(m.Type)}.Append(b)
	b = Field{Kind: KindNumber1, Number: uint32(len(m.Args))}.Append(b)
	tags := make([]byte, len(m.Args))
	for i, a := range m.Args {
		tags[i] = a.tag()
	}
	b = Blob(tags).Append(b)
	for _, a := range m.Args {
		if a.Kind == KindBlob && len(a.Blob) == 0 {
			continue
		}
		b = a.Append(b)
	}
	return b
}

func ReadMessage(r io.Reader) (Message, error) {
	magic, err := ReadField(r)
	if err != nil {
		return Message{}, err
	}
	if magic.Kind != KindNumber4 || magic.Number != Magic {
		return Message{}, errors.Newf("dbserver: bad message magic %#x", magic.Number)
	}
	var head [4]Field
	for i := range head {
		if head[i], err = ReadField(r); err != nil {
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
		a, err := ReadField(r)
		if err != nil {
			return Message{}, errors.Wrapf(err, "dbserver: argument %d", i)
		}
		m.Args = append(m.Args, a)
	}
	return m, nil
}
