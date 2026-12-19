package export

import (
	"encoding/binary"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

const (
	pageHeader   = 0x28
	rowGroup     = 0x24
	rowsPerGroup = 16
)

const (
	tableAlbums          = 3
	tableArtists         = 2
	tableArtwork         = 13
	tableColors          = 6
	tableGenres          = 1
	tableHistoryEntries  = 12
	tableHistoryLists    = 11
	tableKeys            = 5
	tableLabels          = 4
	tablePlaylistEntries = 8
	tablePlaylistTree    = 7
	tableTracks          = 0
)

var rowSizes = map[uint32]int{
	tableTracks: 0x88, tableGenres: 0x05, tableArtists: 0x0c, tableAlbums: 0x18, tableLabels: 0x05,
	tableKeys: 0x09, tableColors: 0x09, tablePlaylistTree: 0x15, tablePlaylistEntries: 0x0c,
	tableHistoryLists: 0x05, tableHistoryEntries: 0x0c, tableArtwork: 0x05,
}

type row struct {
	base int
	page []byte
}

func (r row) u8(at int) uint8   { return r.page[r.base+at] }
func (r row) u16(at int) uint16 { return binary.LittleEndian.Uint16(r.page[r.base+at:]) }
func (r row) u32(at int) uint32 { return binary.LittleEndian.Uint32(r.page[r.base+at:]) }

func (r row) str(at int) string { return text(r.page, r.base+at) }

func (r row) strAt(ofs uint16) string {
	if ofs == 0 {
		return ""
	}
	return r.str(int(ofs))
}

func text(b []byte, pos int) string {
	if pos < 0 || pos >= len(b) {
		return ""
	}
	switch b[pos] {
	case 0x40, 0x90:
		if pos+4 > len(b) {
			return ""
		}
		n := int(binary.LittleEndian.Uint16(b[pos+1:]))
		if n < 4 || pos+n > len(b) {
			return ""
		}
		body := b[pos+4 : pos+n]
		if b[pos] == 0x40 {
			return string(body)
		}
		u := make([]uint16, len(body)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(body[2*i:])
		}
		return string(utf16.Decode(u))
	}
	n := int(b[pos] >> 1)
	if n < 1 || pos+n > len(b) {
		return ""
	}
	return string(b[pos+1 : pos+n])
}

func tables(b []byte) (map[uint32][]row, error) {
	if len(b) < pageHeader {
		return nil, errors.New("export: pdb shorter than its header")
	}
	le := binary.LittleEndian
	size := int(le.Uint32(b[4:]))
	if size < pageHeader || len(b)%size != 0 {
		return nil, errors.Newf("export: page size %d does not fit a %d byte pdb", size, len(b))
	}
	count, pages := int(le.Uint32(b[8:])), len(b)/size
	if 28+16*count > size {
		return nil, errors.Newf("export: %d tables overrun the header page", count)
	}
	out := map[uint32][]row{}
	for i := range count {
		entry := b[28+16*i:]
		kind, page, last := le.Uint32(entry), le.Uint32(entry[8:]), le.Uint32(entry[12:])
		for range pages {
			if page == 0 || int(page) >= pages {
				break
			}
			p := b[int(page)*size : int(page+1)*size]
			if le.Uint32(p[8:]) != kind {
				break
			}
			rows, err := pageRows(p, kind)
			if err != nil {
				return nil, errors.Wrapf(err, "export: page %d", page)
			}
			out[kind] = append(out[kind], rows...)
			if page == last {
				break
			}
			page = le.Uint32(p[12:])
		}
	}
	return out, nil
}

func pageRows(p []byte, kind uint32) ([]row, error) {
	le := binary.LittleEndian
	if p[0x1b]&0x40 != 0 {
		return nil, nil
	}
	slots := int(uint32(p[0x18])|uint32(p[0x19])<<8) & 0x1fff
	groups := (slots + rowsPerGroup - 1) / rowsPerGroup
	if pageHeader+groups*rowGroup > len(p) {
		return nil, errors.Newf("%d row slots overrun the page", slots)
	}
	var rows []row
	for g := range groups {
		end := len(p) - g*rowGroup
		present := le.Uint16(p[end-4:])
		for i := range min(rowsPerGroup, slots-g*rowsPerGroup) {
			if present&(1<<i) == 0 {
				continue
			}
			base := pageHeader + int(le.Uint16(p[end-6-2*i:]))
			if base+rowSizes[kind] > len(p) {
				return nil, errors.Newf("row at 0x%x overruns the page", base)
			}
			rows = append(rows, row{base: base, page: p})
		}
	}
	return rows, nil
}
