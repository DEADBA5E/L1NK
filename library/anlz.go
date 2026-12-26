package library

import (
	"encoding/binary"
	"unicode/utf16"

	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

var ErrNoTag = errors.New("library: analysis tag not found")

func (l *Library) readTags(path string) (map[string][]byte, error) {
	b, err := l.readFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "library: anlz")
	}
	return parseTags(path, b)
}

func parseTags(path string, b []byte) (map[string][]byte, error) {
	be := binary.BigEndian
	if len(b) < 12 || string(b[:4]) != "PMAI" {
		return nil, errors.Newf("library: %s is not an ANLZ file", path)
	}
	tags := map[string][]byte{}
	for off := int(be.Uint32(b[4:])); off+12 <= len(b); {
		n := int(be.Uint32(b[off+8:]))
		if n < 12 || off+n > len(b) {
			return nil, errors.Newf("library: tag at %d of %d bytes overruns %s", off, n, path)
		}
		name := string(b[off : off+4])
		if _, ok := tags[name]; !ok {
			tags[name] = b[off : off+n]
		}
		off += n
	}
	return tags, nil
}

func fourCC(n uint32) string {
	return string([]byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)})
}

func tagBlob(tag []byte) []byte {
	padded := (len(tag) + 3) &^ 3
	b := append(binary.LittleEndian.AppendUint32(nil, uint32(padded)), tag...)
	return append(b, make([]byte, padded-len(tag))...)
}

func beatGrid(pqtz []byte) ([]byte, error) {
	if len(pqtz) < 24 {
		return nil, errors.New("library: short PQTZ")
	}
	be, le := binary.BigEndian, binary.LittleEndian
	n := int(be.Uint32(pqtz[20:]))
	if 24+8*n > len(pqtz) {
		return nil, errors.New("library: PQTZ beats overrun the tag")
	}
	out := le.AppendUint32(nil, be.Uint32(pqtz[16:]))
	out = le.AppendUint32(out, uint32(n))
	out = le.AppendUint32(out, uint32(16*n))
	out = le.AppendUint32(out, 1)
	out = le.AppendUint32(out, 1)
	for i := range n {
		beat := pqtz[24+8*i:]
		out = le.AppendUint16(out, be.Uint16(beat))
		out = le.AppendUint16(out, be.Uint16(beat[2:]))
		out = le.AppendUint32(out, be.Uint32(beat[4:]))
		out = append(out, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	}
	return out, nil
}

func seekIndex(pvbr []byte) ([]byte, error) {
	if len(pvbr) < 16 || (len(pvbr)-16)%4 != 0 {
		return nil, errors.New("library: bad PVBR")
	}
	out := make([]byte, 0, len(pvbr)-16)
	for i := 16; i < len(pvbr); i += 4 {
		out = binary.LittleEndian.AppendUint32(out, binary.BigEndian.Uint32(pvbr[i:]))
	}
	return out, nil
}

func wavePreview(pwav, pwv2 []byte) ([]byte, error) {
	if len(pwav) < 20 || len(pwv2) < 20 {
		return nil, errors.New("library: short preview waveform")
	}
	out := make([]byte, 0, 2*(len(pwav)-20)+len(pwv2)-20+4)
	for _, v := range pwav[20:] {
		out = append(out, v&0x1f, v>>5)
	}
	out = append(out, pwv2[20:]...)
	return append(out, 0, 0, 0, 0), nil
}

func waveDetail(pwv3 []byte) ([]byte, error) {
	if len(pwv3) < 24 {
		return nil, errors.New("library: short PWV3")
	}
	be, le := binary.BigEndian, binary.LittleEndian
	n := be.Uint32(pwv3[16:])
	out := le.AppendUint32(nil, n)
	out = le.AppendUint32(out, be.Uint32(pwv3[12:]))
	out = le.AppendUint32(out, n)
	out = le.AppendUint32(out, uint32(be.Uint16(pwv3[20:])))
	out = le.AppendUint32(out, 1)
	return append(out, pwv3[24:]...), nil
}

var hotCueColors = [][3]byte{
	{0xff, 0x00, 0x17}, {0x00, 0xc4, 0xff}, {0x33, 0xff, 0x00}, {0x4d, 0x00, 0xff},
	{0x00, 0xff, 0x30}, {0xff, 0x5e, 0x00}, {0x00, 0x00, 0xff}, {0xff, 0xe8, 0x00},
}

func hotCueSlot(kind int) int {
	switch {
	case kind >= 1 && kind <= 3:
		return kind
	case kind >= 5 && kind <= 9:
		return kind - 1
	}
	return 0
}

func hotCueKind(slot int) int {
	if slot > 3 {
		return slot + 1
	}
	return slot
}

func cueEntries(cues []masterdb.Cue) ([]byte, int) {
	le := binary.LittleEndian
	var out []byte
	n := 0
	for _, c := range cues {
		slot := hotCueSlot(c.Kind)
		if slot == 0 && c.Kind != 0 {
			continue
		}
		comment := []byte{}
		if c.Comment != "" {
			for _, u := range append(utf16.Encode([]rune(c.Comment)), 0) {
				comment = le.AppendUint16(comment, u)
			}
		}
		e := make([]byte, 0x4a+len(comment)+0x32)
		le.PutUint32(e, uint32(len(e)))
		e[4] = byte(slot)
		e[6] = 1
		if c.OutMsec >= 0 {
			e[6] = 2
		}
		le.PutUint16(e[0x0a:], 1000)
		le.PutUint32(e[0x0c:], uint32(c.InMsec))
		le.PutUint32(e[0x10:], uint32(int32(c.OutMsec)))
		le.PutUint32(e[0x20:], 0xffffffff)
		if slot == 0 {
			e[0x22] = byte(c.ColorTableIndex)
		}
		le.PutUint32(e[0x24:], uint32(c.InMpegFrame))
		le.PutUint32(e[0x28:], uint32(c.OutMpegFrame))
		le.PutUint32(e[0x2c:], uint32(c.InMpegAbs))
		le.PutUint32(e[0x30:], uint32(c.OutMpegAbs))
		le.PutUint32(e[0x34:], 0x56)
		le.PutUint16(e[0x48:], uint16(len(comment)))
		copy(e[0x4a:], comment)
		tail := e[0x4a+len(comment):]
		le.PutUint16(tail, 0x2c)
		if slot > 0 {
			rgb := hotCueColors[(slot-1)%len(hotCueColors)]
			copy(tail[5:8], rgb[:])
		}
		out = append(out, e...)
		n++
	}
	return out, n
}
