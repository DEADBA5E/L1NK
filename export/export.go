package export

import (
	"cmp"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

const Database = "PIONEER/rekordbox/export.pdb"

type Source struct {
	Dir       string
	FS        fs.FS
	albums    []masterdb.Named
	artists   []masterdb.Named
	colors    []masterdb.Color
	entries   map[uint32][]masterdb.Entry
	histories []masterdb.History
	history   map[uint32][]masterdb.Entry
	playlists []masterdb.Playlist
	tracks    []masterdb.Track
}

func Open(root string) (*Source, error) {
	dir, err := filepath.Abs(root)
	if err != nil {
		return nil, errors.Wrap(err, "export")
	}
	return OpenFS(os.DirFS("/"), filepath.ToSlash(dir))
}

func OpenFS(fsys fs.FS, dir string) (*Source, error) {
	b, err := fs.ReadFile(fsys, name(path.Join(dir, Database)))
	if err != nil {
		return nil, errors.Wrap(err, "export")
	}
	t, err := tables(b)
	if err != nil {
		return nil, err
	}
	s := &Source{Dir: dir, FS: fsys, entries: entries(t[tablePlaylistEntries], 8, 4, 0), history: entries(t[tableHistoryEntries], 4, 0, 8)}
	names := func(kind uint32, id int, name func(row) int) map[uint32]string {
		out := map[uint32]string{}
		for _, r := range t[kind] {
			out[r.u32(id)] = r.str(name(r))
		}
		return out
	}
	at := func(ofs int) func(row) int { return func(row) int { return ofs } }
	artists := names(tableArtists, 0x04, func(r row) int { return nameOffset(r, 0x09, 0x0a) })
	albums := names(tableAlbums, 0x0c, func(r row) int { return nameOffset(r, 0x15, 0x16) })
	genres, keys, labels := names(tableGenres, 0, at(0x04)), names(tableKeys, 0, at(0x08)), names(tableLabels, 0, at(0x04))
	artwork := names(tableArtwork, 0, at(0x04))
	s.artists, s.albums = sorted(artists), sorted(albums)
	for _, r := range t[tableColors] {
		id := uint32(r.u16(0x05))
		s.colors = append(s.colors, masterdb.Color{Comment: r.str(0x08), ID: id, SortKey: int(id)})
	}
	slices.SortFunc(s.colors, func(a, b masterdb.Color) int { return cmp.Compare(a.ID, b.ID) })
	for _, r := range t[tablePlaylistTree] {
		p := masterdb.Playlist{ID: r.u32(0x0c), Name: r.str(0x14), ParentID: r.u32(0), Seq: int(r.u32(0x08))}
		if r.u32(0x10) != 0 {
			p.Attribute = masterdb.AttributeFolder
		}
		s.playlists = append(s.playlists, p)
	}
	slices.SortFunc(s.playlists, func(a, b masterdb.Playlist) int {
		return cmp.Or(cmp.Compare(a.ParentID, b.ParentID), cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range t[tableHistoryLists] {
		s.histories = append(s.histories, masterdb.History{ID: r.u32(0), Name: r.str(0x04)})
	}
	numberHistories(s.histories)
	named := func(m map[uint32]string, id uint32) masterdb.Named {
		if id == 0 {
			return masterdb.Named{}
		}
		return masterdb.Named{ID: id, Name: m[id]}
	}
	for _, r := range t[tableTracks] {
		str := func(i int) string { return r.strAt(r.u16(0x5e + 2*i)) }
		file := str(20)
		tr := masterdb.Track{
			Album: named(albums, r.u32(0x40)), AnalysisDataPath: str(14), Artist: named(artists, r.u32(0x44)),
			BPM: int(r.u32(0x38)), BitRate: int(r.u32(0x30)), ColorID: uint32(r.u8(0x58)), Comment: str(16),
			FileSize: int64(r.u32(0x10)), FileType: masterdb.FileType(file), FolderPath: s.abs(file), Genre: named(genres, r.u32(0x3c)),
			ID: r.u32(0x48), ImagePath: artwork[r.u32(0x1c)], Key: named(keys, r.u32(0x20)), Label: named(labels, r.u32(0x28)),
			Length: int(r.u16(0x54)), OriginalArtist: named(artists, r.u32(0x24)), PlayCount: int(r.u16(0x4e)),
			Rating: int(r.u8(0x59)), ReleaseYear: int(r.u16(0x50)), Remixer: named(artists, r.u32(0x2c)),
			SampleRate: int(r.u32(0x08)), Title: str(17), TrackNo: int(r.u32(0x34)),
		}
		if added, err := time.Parse(time.DateOnly, str(10)); err == nil {
			tr.DateCreated = added
		}
		s.tracks = append(s.tracks, tr)
	}
	slices.SortFunc(s.tracks, func(a, b masterdb.Track) int { return cmp.Compare(a.ID, b.ID) })
	return s, nil
}

func nameOffset(r row, near, far int) int {
	if r.u16(0)&0x04 != 0 {
		return int(r.u16(far))
	}
	return int(r.u8(near))
}

func sorted(m map[uint32]string) []masterdb.Named {
	out := make([]masterdb.Named, 0, len(m))
	for id, name := range m {
		out = append(out, masterdb.Named{ID: id, Name: name})
	}
	slices.SortFunc(out, func(a, b masterdb.Named) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func entries(rows []row, list, track, index int) map[uint32][]masterdb.Entry {
	out := map[uint32][]masterdb.Entry{}
	for _, r := range rows {
		e := masterdb.Entry{ContentID: r.u32(track), PlaylistID: r.u32(list), TrackNo: int(r.u32(index))}
		out[e.PlaylistID] = append(out[e.PlaylistID], e)
	}
	for _, es := range out {
		slices.SortStableFunc(es, func(a, b masterdb.Entry) int { return cmp.Compare(a.TrackNo, b.TrackNo) })
	}
	return out
}

func (s *Source) abs(rel string) string {
	if rel == "" {
		return ""
	}
	return path.Join(s.Dir, rel)
}

func name(p string) string {
	return strings.TrimPrefix(path.Clean(p), "/")
}

func (s *Source) All(table string) ([]masterdb.Named, error) {
	switch table {
	case "djmdAlbum":
		return slices.Clone(s.albums), nil
	case "djmdArtist":
		return slices.Clone(s.artists), nil
	}
	return nil, nil
}

func (s *Source) AllCues(trackID uint32) ([]masterdb.Cue, error) {
	i, ok := slices.BinarySearchFunc(s.tracks, trackID, func(t masterdb.Track, id uint32) int { return cmp.Compare(t.ID, id) })
	if !ok || s.tracks[i].AnalysisDataPath == "" {
		return nil, nil
	}
	return cues(s.FS, trackID, s.abs(s.tracks[i].AnalysisDataPath))
}

func (*Source) Categories() ([]masterdb.Category, error) {
	return slices.Clone(masterdb.DefaultCategories), nil
}

func (s *Source) Colors() ([]masterdb.Color, error) { return slices.Clone(s.colors), nil }

func (s *Source) Entries(playlistID uint32) ([]masterdb.Entry, error) {
	return slices.Clone(s.entries[playlistID]), nil
}

// ! numberHistories puts the newest first, as an export numbers its histories in the order they were played.
func numberHistories(histories []masterdb.History) {
	slices.SortFunc(histories, func(a, b masterdb.History) int { return cmp.Compare(b.ID, a.ID) })
	for i := range histories {
		histories[i].Seq = len(histories) - i
	}
}

func (s *Source) Histories() ([]masterdb.History, error) { return slices.Clone(s.histories), nil }

func (s *Source) HistoryEntries(historyID uint32) ([]masterdb.Entry, error) {
	return slices.Clone(s.history[historyID]), nil
}

func (s *Source) ImagePath(table string, id uint32) (string, error) {
	for _, t := range s.tracks {
		switch {
		case table == "djmdContent" && t.ID == id, table == "djmdAlbum" && t.Album.ID == id && t.ImagePath != "":
			return t.ImagePath, nil
		}
	}
	return "", nil
}

func (s *Source) Playlists() ([]masterdb.Playlist, error) { return slices.Clone(s.playlists), nil }

func (s *Source) Tracks() ([]masterdb.Track, error) { return slices.Clone(s.tracks), nil }
