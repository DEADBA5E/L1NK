package catalog

import (
	"encoding/binary"
	"os"
	"path/filepath"

	"github.com/cockroachdb/errors"
)

const anlzHeader = 28

var anlzLayout = []struct {
	ext  string
	tags []string
}{
	{ext: "DAT", tags: []string{"PQTZ", "PWAV", "PWV2"}},
	{ext: "EXT", tags: []string{"PQTZ", "PWV3", "PWV4", "PWV5", "PSSI", "PQT2"}},
	{ext: "2EX", tags: []string{"PWV6", "PWV7", "PWVC"}},
}

func anlzFile(tags map[string][]byte, names []string) []byte {
	be := binary.BigEndian
	out := make([]byte, anlzHeader)
	copy(out, "PMAI")
	be.PutUint32(out[4:], anlzHeader)
	be.PutUint32(out[12:], 1)
	be.PutUint32(out[16:], 0x10000)
	be.PutUint32(out[20:], 0x10000)
	for _, n := range names {
		if t := tags[n]; len(t) >= 12 && string(t[:4]) == n {
			out = append(out, t...)
		}
	}
	be.PutUint32(out[8:], uint32(len(out)))
	return out
}

func writeANLZ(dat string, tags map[string][]byte) error {
	if err := os.MkdirAll(filepath.Dir(dat), 0o755); err != nil {
		return errors.Wrap(err, "catalog: anlz")
	}
	base := dat[:len(dat)-len(filepath.Ext(dat))]
	for _, f := range anlzLayout {
		path := base + "." + f.ext
		if err := os.WriteFile(path+".tmp", anlzFile(tags, f.tags), 0o644); err != nil {
			return errors.Wrap(err, "catalog: anlz")
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			return errors.Wrap(err, "catalog: anlz")
		}
	}
	return nil
}
