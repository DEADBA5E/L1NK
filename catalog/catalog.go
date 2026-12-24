package catalog

import (
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
)

const indexFile = "index.json"

type Cue struct {
	InFrame     int `json:"in_frame"`
	InMpegAbs   int `json:"in_mpeg_abs"`
	InMpegFrame int `json:"in_mpeg_frame"`
	InMsec      int `json:"in_msec"`
	Kind        int `json:"kind"`
}

type Track struct {
	Added      time.Time `json:"added"`
	Album      string    `json:"album"`
	Analysis   string    `json:"analysis"`
	Artist     string    `json:"artist"`
	Artwork    string    `json:"artwork,omitempty"`
	Audio      string    `json:"audio"`
	BPM        int       `json:"bpm"`
	BitRate    int       `json:"bit_rate"`
	Cues       []Cue     `json:"cues,omitempty"`
	FileSize   int64     `json:"file_size"`
	FileType   int       `json:"file_type"`
	ID         uint32    `json:"id"`
	ISRC       string    `json:"isrc,omitempty"`
	Key        string    `json:"key,omitempty"`
	Label      string    `json:"label,omitempty"`
	Length     int       `json:"length"`
	Number     int       `json:"number,omitempty"`
	Provider   string    `json:"provider"`
	Remote     string    `json:"remote"`
	SampleRate int       `json:"sample_rate"`
	Title      string    `json:"title"`
	Year       int       `json:"year,omitempty"`
}

type Playlist struct {
	ID       uint32    `json:"id"`
	Name     string    `json:"name"`
	Provider string    `json:"provider"`
	Remote   string    `json:"remote"`
	Synced   time.Time `json:"synced"`
	Tracks   []uint32  `json:"tracks"`
}

type index struct {
	Playlists []Playlist `json:"playlists"`
	Tracks    []Track    `json:"tracks"`
}

type Catalog struct {
	Dir   string
	index index
	mu    sync.Mutex
}

// ! Is reports whether Sync has made a catalog in a folder, unlike any other index.json.
func Is(dir string) bool {
	file, err := os.Stat(filepath.Join(dir, indexFile))
	if err != nil || !file.Mode().IsRegular() {
		return false
	}
	sub, err := os.Stat(filepath.Join(dir, "anlz"))
	return err == nil && sub.IsDir()
}

func Open(dir string) (*Catalog, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, errors.Wrap(err, "catalog")
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, errors.Wrap(err, "catalog")
	}
	c := &Catalog{Dir: abs}
	b, err := os.ReadFile(filepath.Join(abs, indexFile))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "catalog")
	}
	if err := json.Unmarshal(b, &c.index); err != nil {
		return nil, errors.Wrapf(err, "catalog: %s", indexFile)
	}
	return c, nil
}

func (c *Catalog) save() error {
	b, err := json.MarshalIndent(c.index, "", "  ")
	if err != nil {
		return errors.Wrap(err, "catalog")
	}
	tmp := filepath.Join(c.Dir, indexFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return errors.Wrap(err, "catalog")
	}
	return errors.Wrap(os.Rename(tmp, filepath.Join(c.Dir, indexFile)), "catalog")
}

func (c *Catalog) Playlist(name string) (Playlist, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.index.Playlists {
		if p.Name == name {
			return p, true
		}
	}
	return Playlist{}, false
}

func hashID(kind, provider, remote string, taken func(uint32) bool) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(kind + "\x00" + provider + "\x00" + remote))
	id := h.Sum32() & 0x7fffffff
	for id == 0 || taken(id) {
		id = (id + 1) & 0x7fffffff
	}
	return id
}

func (c *Catalog) track(provider, remote string) (int, bool) {
	for i, t := range c.index.Tracks {
		if t.Provider == provider && t.Remote == remote {
			return i, true
		}
	}
	return 0, false
}

func (c *Catalog) trackTaken(id uint32) bool {
	for _, t := range c.index.Tracks {
		if t.ID == id {
			return true
		}
	}
	return false
}

func (c *Catalog) playlistTaken(id uint32) bool {
	for _, p := range c.index.Playlists {
		if p.ID == id {
			return true
		}
	}
	return false
}
