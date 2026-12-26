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

// ! cuePalette has the colors of rekordbox's color table, whose first index is 1.
var cuePalette = [64][3]byte{
	{0x00, 0x00, 0xff}, {0x00, 0x1c, 0xff}, {0x00, 0x38, 0xff}, {0x00, 0x54, 0xff}, {0x00, 0x70, 0xff}, {0x00, 0x8c, 0xff},
	{0x00, 0xa8, 0xff}, {0x00, 0xc4, 0xff}, {0x00, 0xe0, 0xff}, {0x00, 0xff, 0xff}, {0x00, 0xff, 0xe8}, {0x00, 0xff, 0xd1},
	{0x00, 0xff, 0xba}, {0x00, 0xff, 0xa3}, {0x00, 0xff, 0x8c}, {0x00, 0xff, 0x75}, {0x00, 0xff, 0x5e}, {0x00, 0xff, 0x47},
	{0x00, 0xff, 0x30}, {0x00, 0xff, 0x1a}, {0x00, 0xff, 0x00}, {0x1a, 0xff, 0x00}, {0x33, 0xff, 0x00}, {0x4d, 0xff, 0x00},
	{0x66, 0xff, 0x00}, {0x80, 0xff, 0x00}, {0x99, 0xff, 0x00}, {0xb3, 0xff, 0x00}, {0xcc, 0xff, 0x00}, {0xe6, 0xff, 0x00},
	{0xff, 0xff, 0x00}, {0xff, 0xe8, 0x00}, {0xff, 0xd1, 0x00}, {0xff, 0xba, 0x00}, {0xff, 0xa3, 0x00}, {0xff, 0x8c, 0x00},
	{0xff, 0x75, 0x00}, {0xff, 0x5e, 0x00}, {0xff, 0x47, 0x00}, {0xff, 0x30, 0x00}, {0xff, 0x1a, 0x00}, {0xff, 0x00, 0x00},
	{0xff, 0x00, 0x17}, {0xff, 0x00, 0x2e}, {0xff, 0x00, 0x45}, {0xff, 0x00, 0x5c}, {0xff, 0x00, 0x73}, {0xff, 0x00, 0x8a},
	{0xff, 0x00, 0xa1}, {0xff, 0x00, 0xb8}, {0xff, 0x00, 0xcf}, {0xff, 0x00, 0xe6}, {0xff, 0x00, 0xff}, {0xe6, 0x00, 0xff},
	{0xcc, 0x00, 0xff}, {0xb3, 0x00, 0xff}, {0x99, 0x00, 0xff}, {0x80, 0x00, 0xff}, {0x66, 0x00, 0xff}, {0x4d, 0x00, 0xff},
	{0x33, 0x00, 0xff}, {0x1a, 0x00, 0xff}, {0x00, 0x00, 0x00}, {0xff, 0xff, 0xff},
}

func hotCueColor(slot, index int) [3]byte {
	if index > 0 && index <= len(cuePalette) {
		return cuePalette[index-1]
	}
	return hotCueColors[(slot-1)%len(hotCueColors)]
}

func utf16Text(s string) []byte {
	if s == "" {
		return nil
	}
	var out []byte
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func cueHeader(c masterdb.Cue, slot int) []byte {
	le := binary.LittleEndian
	e := make([]byte, 0x38)
	e[4], e[6] = byte(slot), 1
	if c.OutMsec >= 0 {
		e[6] = 2
	}
	le.PutUint16(e[0x0a:], 1000)
	le.PutUint32(e[0x0c:], uint32(c.InMsec))
	le.PutUint32(e[0x10:], uint32(int32(c.OutMsec)))
	le.PutUint32(e[0x20:], 0xffffffff)
	le.PutUint32(e[0x24:], uint32(c.InMpegFrame))
	le.PutUint32(e[0x28:], uint32(c.OutMpegFrame))
	le.PutUint32(e[0x2c:], uint32(c.InMpegAbs))
	le.PutUint32(e[0x30:], uint32(c.OutMpegAbs))
	return e
}

// ! cueEntry joins the parts of a cue and pads them to a multiple of 4 bytes, which the size of its details leaves out.
func cueEntry(header, details []byte) []byte {
	binary.LittleEndian.PutUint32(header[0x34:], uint32(len(details)))
	e := append(header, details...)
	e = append(e, make([]byte, -len(e)&3)...)
	binary.LittleEndian.PutUint32(e, uint32(len(e)))
	return e
}

func cueDetails(comment []byte, color, index byte, rgb [3]byte) []byte {
	d := make([]byte, 0x42+len(comment))
	d[0x02] = color
	binary.LittleEndian.PutUint16(d[0x10:], uint16(len(comment)))
	copy(d[0x12:], comment)
	tail := d[0x12+len(comment):]
	tail[0], tail[4] = 0x2c, index
	copy(tail[5:], rgb[:])
	return d
}

// ! A color of 255 or -1 is none.
func cueColor(color int) byte { return byte(color + 1) }

func hotCueSlot(kind int) int {
	switch {
	case kind >= 1 && kind <= 3:
		return kind
	case kind >= 5 && kind <= 9:
		return kind - 1
	}
	return 0
}

// ! linkMemoryCue points a memory cue to the ones before and after it, so a player can step through them.
func linkMemoryCue(header []byte, i, total int) {
	binary.LittleEndian.PutUint16(header[0x20:], uint16(i-1))
	if i+1 < total {
		binary.LittleEndian.PutUint16(header[0x22:], uint16(i+1))
	}
}

func cueEntries(cues []masterdb.Cue) ([]byte, int) {
	var out []byte
	memory := 0
	for _, c := range cues {
		if c.Kind == 0 {
			memory++
		}
	}
	n, m := 0, 0
	for _, c := range cues {
		slot := hotCueSlot(c.Kind)
		if slot == 0 && c.Kind != 0 {
			continue
		}
		var index byte
		var rgb [3]byte
		if slot > 0 {
			index, rgb = byte(c.ColorTableIndex), hotCueColor(slot, c.ColorTableIndex)
		}
		header := cueHeader(c, slot)
		if slot == 0 {
			linkMemoryCue(header, m, memory)
			m++
		}
		comment, color := utf16Text(c.Comment), cueColor(c.Color)
		var details []byte
		if slot > 0 || comment != nil || color != 0 {
			details = cueDetails(comment, color, index, rgb)
		}
		out = append(out, cueEntry(header, details)...)
		n++
	}
	return out, n
}

// ! A hot cue bank has no colors, and leaves out the details of a cue without a comment.
func bankCueEntries(cues []masterdb.BankCue) []byte {
	var out []byte
	for _, c := range cues {
		header := cueHeader(c.Cue, c.TrackNo)
		header[0x18] = bankSlots
		var details []byte
		if comment := utf16Text(c.Comment); comment != nil {
			details = cueDetails(comment, 0, 0, [3]byte{})
		}
		out = append(out, cueEntry(header, details)...)
	}
	return out
}
