package export

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/pdb"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/L1NK/masterdb"
)

const Database = pdb.Path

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

// ! Is reports whether a folder is the root of an exported drive.
func Is(root string) bool {
	_, err := Stat(os.DirFS(root))
	return err == nil
}

// ! Stat describes the database that OpenFS reads from a drive.
func Stat(fsys fs.FS) (fs.FileInfo, error) {
	info, err := fs.Stat(fsys, Database)
	if errors.Is(err, fs.ErrNotExist) {
		return fs.Stat(fsys, onelib.LibraryPath)
	}
	return info, err
}

// ! tables reads the database that every player has understood, or else the OneLibrary one, which is all that some
// ! drives have.
func tables(fsys fs.FS, dir string) (onelib.Tables, error) {
	b, err := fs.ReadFile(fsys, name(path.Join(dir, Database)))
	if err == nil {
		return pdb.ReadAll(b)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return onelib.Tables{}, err
	}
	if b, err = fs.ReadFile(fsys, name(path.Join(dir, onelib.LibraryPath))); err != nil {
		return onelib.Tables{}, err
	}
	return onelib.Read(context.Background(), b)
}

func OpenFS(fsys fs.FS, dir string) (*Source, error) {
	t, err := tables(fsys, dir)
	if err != nil {
		return nil, errors.Wrap(err, "export")
	}
	rows := func(table string) []onelib.Row {
		if t.Tables[table] == nil {
			return nil
		}
		return t.Tables[table].Rows
	}
	names := func(table, id, column string) map[uint32]string {
		out := map[uint32]string{}
		for _, r := range rows(table) {
			out[uint32(number(r, id))] = text(r, column)
		}
		return out
	}
	s := &Source{Dir: dir, FS: fsys, entries: entries(rows("playlist_content"), "playlist_id"), history: entries(rows("history_content"), "history_id")}
	albums, artists, artwork := names("album", "album_id", "name"), names("artist", "artist_id", "name"), names("image", "image_id", "path")
	genres, keys, labels := names("genre", "genre_id", "name"), names("key", "key_id", "name"), names("label", "label_id", "name")
	s.artists, s.albums = sorted(artists), sorted(albums)
	for _, c := range sorted(names("color", "color_id", "name")) {
		s.colors = append(s.colors, masterdb.Color{Comment: c.Name, ID: c.ID, SortKey: int(c.ID)})
	}
	for _, r := range rows("playlist") {
		p := masterdb.Playlist{ID: uint32(number(r, "playlist_id")), Name: text(r, "name"), ParentID: uint32(number(r, "playlist_id_parent")), Seq: int(number(r, "sequenceNo"))}
		if number(r, "attribute") != 0 {
			p.Attribute = masterdb.AttributeFolder
		}
		s.playlists = append(s.playlists, p)
	}
	slices.SortFunc(s.playlists, func(a, b masterdb.Playlist) int {
		return cmp.Or(cmp.Compare(a.ParentID, b.ParentID), cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range rows("history") {
		s.histories = append(s.histories, masterdb.History{ID: uint32(number(r, "history_id")), Name: text(r, "name")})
	}
	numberHistories(s.histories)
	for _, r := range rows("content") {
		named := func(m map[uint32]string, column string) masterdb.Named {
			id := uint32(number(r, column))
			if id == 0 {
				return masterdb.Named{}
			}
			return masterdb.Named{ID: id, Name: m[id]}
		}
		file := text(r, "path")
		tr := masterdb.Track{
			Album: named(albums, "album_id"), AnalysisDataPath: text(r, "analysisDataFilePath"), Artist: named(artists, "artist_id_artist"),
			BPM: int(number(r, "bpmx100")), BitRate: int(number(r, "bitrate")), ColorID: uint32(number(r, "color_id")), Comment: text(r, "djComment"),
			FileSize: number(r, "fileSize"), FileType: masterdb.FileType(file), FolderPath: s.abs(file), Genre: named(genres, "genre_id"),
			ID: uint32(number(r, "content_id")), ImagePath: artwork[uint32(number(r, "image_id"))], Key: named(keys, "key_id"), Label: named(labels, "label_id"),
			Length: int(number(r, "length")), OriginalArtist: named(artists, "artist_id_originalArtist"), PlayCount: int(number(r, "djPlayCount")),
			Rating: int(number(r, "rating")), ReleaseYear: int(number(r, "releaseYear")), Remixer: named(artists, "artist_id_remixer"),
			SampleRate: int(number(r, "samplingRate")), Title: text(r, "title"), TrackNo: int(number(r, "trackNo")),
		}
		if added, err := time.Parse(time.DateOnly, text(r, "dateAdded")); err == nil {
			tr.DateCreated = added
		}
		s.tracks = append(s.tracks, tr)
	}
	slices.SortFunc(s.tracks, func(a, b masterdb.Track) int { return cmp.Compare(a.ID, b.ID) })
	return s, nil
}

func number(r onelib.Row, column string) int64 {
	n, _ := r[column].(int64)
	return n
}

func text(r onelib.Row, column string) string {
	s, _ := r[column].(string)
	return s
}

func sorted(m map[uint32]string) []masterdb.Named {
	out := make([]masterdb.Named, 0, len(m))
	for id, name := range m {
		out = append(out, masterdb.Named{ID: id, Name: name})
	}
	slices.SortFunc(out, func(a, b masterdb.Named) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func entries(rows []onelib.Row, list string) map[uint32][]masterdb.Entry {
	out := map[uint32][]masterdb.Entry{}
	for _, r := range rows {
		e := masterdb.Entry{ContentID: uint32(number(r, "content_id")), PlaylistID: uint32(number(r, list)), TrackNo: int(number(r, "sequenceNo"))}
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
	base := strings.TrimSuffix(s.abs(s.tracks[i].AnalysisDataPath), ".DAT")
	var files []cdb.AnalysisFile
	for _, ext := range []string{"DAT", "EXT"} {
		b, err := fs.ReadFile(s.FS, name(base+"."+ext))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errors.Wrap(err, "export: cues")
		}
		files = append(files, cdb.AnalysisFile{Data: b, Kind: ext})
	}
	var out []masterdb.Cue
	for _, c := range anlz.Cues(files) {
		out = append(out, masterdb.CueOf(trackID, trackID<<8|uint32(c.CueIndex), c))
	}
	return out, nil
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
