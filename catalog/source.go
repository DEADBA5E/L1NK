package catalog

import (
	"hash/fnv"
	"slices"
	"strings"

	"github.com/DEADBA5E/L1NK/masterdb"
)

var categories = []masterdb.Category{
	{Class: -0x80, Disable: 1, ID: 1, Name: "GENRE"},
	{Class: -0x7b, Disable: 1, ID: 6, Name: "BPM"},
	{Class: -0x7a, Disable: 1, ID: 7, Name: "RATING"},
	{Class: -0x79, Disable: 1, ID: 8, Name: "YEAR"},
	{Class: -0x78, Disable: 1, ID: 9, Name: "REMIXER"},
	{Class: -0x77, Disable: 1, ID: 10, Name: "LABEL"},
	{Class: -0x76, Disable: 1, ID: 11, Name: "ORIGINAL ARTIST"},
	{Class: -0x72, Disable: 1, ID: 15, Name: "COLOR"},
	{Class: -0x6e, Disable: 1, ID: 19, Name: "TIME"},
	{Class: -0x6d, Disable: 1, ID: 20, Name: "BITRATE"},
	{Class: -0x6c, Disable: 1, ID: 21, Name: "FILE NAME"},
	{Class: -0x68, Disable: 1, ID: 23, Name: "HOT CUE BANK"},
	{Class: -0x7f, ID: 2, Name: "ARTIST", Seq: 1},
	{Class: -0x7e, ID: 3, Name: "ALBUM", Seq: 2},
	{Class: -0x7d, ID: 4, Name: "TRACK", Seq: 3},
	{Class: -0x75, ID: 12, Name: "KEY", Seq: 4},
	{Class: -0x7c, ID: 5, Name: "PLAYLIST", Seq: 5},
	{Class: -0x6b, ID: 22, Name: "HISTORY", Seq: 6},
	{Class: -0x6f, ID: 18, Name: "SEARCH", Seq: 7},
	{Class: -0x56, Disable: 2, ID: 26, Name: "MATCHING", Seq: 8},
	{Class: -0x70, ID: 17, Name: "FOLDER", Seq: 9},
	{Class: -0x74, Disable: 5, ID: 27, Name: "DATE ADDED", Seq: 10},
}

var colors = []masterdb.Color{
	{Comment: "Pink", ID: 1, SortKey: 1}, {Comment: "Red", ID: 2, SortKey: 2}, {Comment: "Orange", ID: 3, SortKey: 3}, {Comment: "Yellow", ID: 4, SortKey: 4},
	{Comment: "Green", ID: 5, SortKey: 5}, {Comment: "Aqua", ID: 6, SortKey: 6}, {Comment: "Blue", ID: 7, SortKey: 7}, {Comment: "Purple", ID: 8, SortKey: 8},
}

func named(kind, name string) masterdb.Named {
	if name == "" {
		return masterdb.Named{}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(kind + "\x00" + strings.ToLower(name)))
	return masterdb.Named{ID: max(h.Sum32()&0x7fffffff, 1), Name: name}
}

func (c *Catalog) snapshot() index {
	c.mu.Lock()
	defer c.mu.Unlock()
	return index{Playlists: slices.Clone(c.index.Playlists), Tracks: slices.Clone(c.index.Tracks)}
}

func (c *Catalog) listed() []Track {
	ix := c.snapshot()
	in := map[uint32]bool{}
	for _, p := range ix.Playlists {
		for _, id := range p.Tracks {
			in[id] = true
		}
	}
	return slices.DeleteFunc(ix.Tracks, func(t Track) bool { return !in[t.ID] || t.Audio == "" })
}

func (c *Catalog) All(table string) ([]masterdb.Named, error) {
	kind := map[string]string{"djmdAlbum": "album", "djmdArtist": "artist"}[table]
	if kind == "" {
		return nil, nil
	}
	seen := map[uint32]bool{}
	var out []masterdb.Named
	for _, t := range c.listed() {
		n := named(kind, map[string]string{"album": t.Album, "artist": t.Artist}[kind])
		if n.ID != 0 && !seen[n.ID] {
			seen[n.ID] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func (c *Catalog) AllCues(trackID uint32) ([]masterdb.Cue, error) {
	for _, t := range c.listed() {
		if t.ID != trackID {
			continue
		}
		out := make([]masterdb.Cue, 0, len(t.Cues))
		for i, q := range t.Cues {
			out = append(out, masterdb.Cue{
				ContentID: t.ID, ID: t.ID*16 + uint32(i), InFrame: q.InFrame, InMpegAbs: q.InMpegAbs, InMpegFrame: q.InMpegFrame,
				InMsec: q.InMsec, Kind: q.Kind, OutFrame: -1, OutMpegAbs: -1, OutMpegFrame: -1, OutMsec: -1,
			})
		}
		return out, nil
	}
	return nil, nil
}

func (*Catalog) Categories() ([]masterdb.Category, error) { return slices.Clone(categories), nil }

func (*Catalog) Colors() ([]masterdb.Color, error) { return slices.Clone(colors), nil }

func (c *Catalog) Entries(playlistID uint32) ([]masterdb.Entry, error) {
	present := map[uint32]bool{}
	for _, t := range c.listed() {
		present[t.ID] = true
	}
	for _, p := range c.snapshot().Playlists {
		if p.ID != playlistID {
			continue
		}
		var out []masterdb.Entry
		for _, id := range p.Tracks {
			if present[id] {
				out = append(out, masterdb.Entry{ContentID: id, PlaylistID: p.ID, TrackNo: len(out) + 1})
			}
		}
		return out, nil
	}
	return nil, nil
}

func (*Catalog) Histories() ([]masterdb.History, error) { return nil, nil }

func (*Catalog) HistoryEntries(uint32) ([]masterdb.Entry, error) { return nil, nil }

func (c *Catalog) ImagePath(table string, id uint32) (string, error) {
	if table != "djmdContent" {
		return "", nil
	}
	for _, t := range c.listed() {
		if t.ID == id {
			return t.Artwork, nil
		}
	}
	return "", nil
}

func (c *Catalog) Playlists() ([]masterdb.Playlist, error) {
	var out []masterdb.Playlist
	for i, p := range c.snapshot().Playlists {
		out = append(out, masterdb.Playlist{ID: p.ID, Name: p.Name, ParentID: masterdb.RootID, Seq: i + 1})
	}
	return out, nil
}

func (c *Catalog) Tracks() ([]masterdb.Track, error) {
	var out []masterdb.Track
	for _, t := range c.listed() {
		out = append(out, masterdb.Track{
			Album: named("album", t.Album), AnalysisDataPath: t.Analysis, Artist: named("artist", t.Artist), BPM: t.BPM, BitRate: t.BitRate,
			CreatedAt: t.Added.Local().Format("2006-01-02 15:04:05.000 -07:00"), DateCreated: t.Added, FileSize: t.FileSize, FileType: t.FileType,
			FolderPath: c.abs(t.Audio), ID: t.ID, ImagePath: t.Artwork, Key: named("key", t.Key), Label: named("label", t.Label), Length: t.Length,
			ReleaseYear: t.Year, SampleRate: t.SampleRate, Title: t.Title, TrackNo: t.Number,
		})
	}
	return out, nil
}
