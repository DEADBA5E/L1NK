package masterdb

import (
	"hash/fnv"
	"path/filepath"
	"strings"
)

// ! NameID identifies a name from a library that has no IDs of its own.
func NameID(kind, name string) Named {
	if name == "" {
		return Named{}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(kind + "\x00" + strings.ToLower(name)))
	return Named{ID: max(h.Sum32()&0x7fffffff, 1), Name: name}
}

// ! FileType is rekordbox's number for a file's audio format, or 0 when it has none.
func FileType(path string) int {
	return map[string]int{".aif": 12, ".aiff": 12, ".flac": 5, ".m4a": 4, ".mp3": 1, ".wav": 11}[strings.ToLower(filepath.Ext(path))]
}
