package feed

import (
	"encoding/binary"
	"slices"
)

const (
	bluePreview  = "PWAV"
	colorPreview = "PWV4"
	loudest      = 127
	waveformType = "application/octet-stream"
)

// ! waveform turns an analysis overview into its columns' red, green and blue, each up to 127. The largest is the height.
func waveform(tag []byte) []byte {
	be := binary.BigEndian
	if len(tag) < sectionHeader {
		return nil
	}
	header, size := uint64(be.Uint32(tag[4:])), uint64(be.Uint32(tag[8:]))
	if header < sectionHeader || size < header || size > uint64(len(tag)) {
		return nil
	}
	columns := tag[header:size]
	var out []byte
	switch string(tag[:4]) {
	case colorPreview:
		for c := range slices.Chunk(columns, 6) {
			if len(c) == 6 {
				out = append(out, min(c[3], loudest), min(c[4], loudest), min(c[5], loudest))
			}
		}
	case bluePreview:
		for _, c := range columns {
			height, white := int(c&0x1f)*loudest/0x1f, int(c>>5)
			out = append(out, byte(height*white/7), byte(height*white/7), byte(height))
		}
	}
	return out
}
