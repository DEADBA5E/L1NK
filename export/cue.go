package export

import (
	"encoding/binary"
	"io/fs"
	"strings"
	"unicode/utf16"

	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

const noLoop = 0xffffffff

func cues(fsys fs.FS, trackID uint32, dat string) ([]masterdb.Cue, error) {
	base := strings.TrimSuffix(dat, ".DAT")
	for _, src := range []struct {
		entry, file, tag string
		parse            func(trackID uint32, e []byte) (masterdb.Cue, bool)
	}{
		{entry: "PCP2", file: base + ".EXT", parse: extendedCue, tag: "PCO2"},
		{entry: "PCPT", file: dat, parse: cue, tag: "PCOB"},
	} {
		b, err := fs.ReadFile(fsys, name(src.file))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errors.Wrap(err, "export: cues")
		}
		var out []masterdb.Cue
		for _, body := range anlzTags(b, src.tag) {
			for _, e := range anlzTags(body, src.entry) {
				if c, ok := src.parse(trackID, e); ok {
					c.ID = trackID<<8 | uint32(len(out))
					out = append(out, c)
				}
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, nil
}

func anlzTags(b []byte, name string) [][]byte {
	be := binary.BigEndian
	var out [][]byte
	if len(b) < 12 {
		return nil
	}
	off := int(be.Uint32(b[4:]))
	b = b[:min(len(b), int(be.Uint32(b[8:])))]
	for off+12 <= len(b) {
		header, n := int(be.Uint32(b[off+4:])), int(be.Uint32(b[off+8:]))
		if n < 12 || header > n || off+n > len(b) {
			break
		}
		if string(b[off:off+4]) == name {
			out = append(out, b[off:off+n])
		}
		off += n
	}
	return out
}

func kind(hotCue uint32) int {
	if hotCue > 3 {
		return int(hotCue) + 1
	}
	return int(hotCue)
}

func point(trackID, hotCue uint32, loop byte, in, out uint32) masterdb.Cue {
	c := masterdb.Cue{Color: -1, ContentID: trackID, InMsec: int(in), Kind: kind(hotCue), OutFrame: -1, OutMpegAbs: -1, OutMpegFrame: -1, OutMsec: -1}
	if loop == 2 && out != noLoop {
		c.OutMsec = int(out)
	}
	return c
}

func cue(trackID uint32, e []byte) (masterdb.Cue, bool) {
	if len(e) < 0x28 {
		return masterdb.Cue{}, false
	}
	be := binary.BigEndian
	return point(trackID, be.Uint32(e[0x0c:]), e[0x1c], be.Uint32(e[0x20:]), be.Uint32(e[0x24:])), true
}

func extendedCue(trackID uint32, e []byte) (masterdb.Cue, bool) {
	if len(e) < 0x2c {
		return masterdb.Cue{}, false
	}
	be := binary.BigEndian
	c := point(trackID, be.Uint32(e[0x0c:]), e[0x10], be.Uint32(e[0x14:]), be.Uint32(e[0x18:]))
	if c.Kind == 0 {
		c.Color = int(e[0x1c]) - 1
	}
	n := int(be.Uint32(e[0x28:]))
	if c.Kind > 0 && 0x2c+n < len(e) {
		c.ColorTableIndex = int(e[0x2c+n])
	}
	if n >= 2 && 0x2c+n <= len(e) {
		u := make([]uint16, n/2)
		for i := range u {
			u[i] = be.Uint16(e[0x2c+2*i:])
		}
		c.Comment = strings.TrimRight(string(utf16.Decode(u)), "\x00")
	}
	return c, true
}
