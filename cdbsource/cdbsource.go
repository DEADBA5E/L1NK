package cdbsource

import (
	"context"
	"database/sql"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/folder"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

const created = "2006-01-02 15:04:05.000 -07:00"

// ! A Source serves a .cdb library. Its tracks and playlists are read once, since players are told
// ! about them when they link; playlist order, cues, analysis and artwork are read as they are asked for.
type Source struct {
	Missing       int
	albums        []masterdb.Named
	artists       []masterdb.Named
	db            *sql.DB
	playlistUUIDs map[uint32]string
	playlists     []masterdb.Playlist
	trackIDs      map[string]uint32
	trackUUIDs    map[uint32]string
	tracks        []masterdb.Track
}

func Open(ctx context.Context, path string) (*Source, error) {
	db, err := cdb.OpenQuick(ctx, path)
	if err != nil {
		return nil, errors.Wrap(err, "cdbsource")
	}
	s := &Source{db: db}
	if err := s.load(ctx, filepath.Dir(path)); err != nil {
		return nil, errors.CombineErrors(errors.Wrapf(err, "cdbsource: %s", path), db.Close())
	}
	return s, nil
}

func (s *Source) Close() error { return s.db.Close() }

func (s *Source) load(ctx context.Context, dir string) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	q := cdb.New(tx)
	artists, err := q.ListArtists(ctx)
	if err != nil {
		return err
	}
	albums, err := q.ListAlbums(ctx)
	if err != nil {
		return err
	}
	analyses, err := q.ListAnalyses(ctx)
	if err != nil {
		return err
	}
	observed, err := q.ListCatalogTracks(ctx)
	if err != nil {
		return err
	}
	tracks, err := q.ListTracks(ctx)
	if err != nil {
		return err
	}
	playlists, err := q.ListCatalogPlaylists(ctx)
	if err != nil {
		return err
	}
	artistNames, albumNames := map[string]masterdb.Named{}, map[string]masterdb.Named{}
	for _, a := range artists {
		artistNames[a.Uuid] = named("artist", a.Uuid, value(a.Name))
	}
	for _, a := range albums {
		albumNames[a.Uuid] = named("album", a.Uuid, value(a.Name))
	}
	current := map[string]cdb.Analysis{}
	for _, a := range analyses {
		if a.Selected == 1 {
			current[a.TrackUuid] = a
		}
	}
	files := map[string]file{}
	s.trackIDs = map[string]uint32{}
	for _, o := range observed {
		if _, ok := files[o.TrackUuid]; ok {
			continue
		}
		if f, ok := locate(o, dir); ok {
			files[o.TrackUuid] = f
		}
	}
	s.trackUUIDs = map[uint32]string{}
	for _, t := range tracks {
		f, ok := files[t.Uuid]
		if !ok {
			s.Missing++
			continue
		}
		row := masterdb.Track{
			Album: albumNames[value(t.AlbumUuid)], Artist: artistNames[value(t.ArtistUuid)],
			BPM: int(value(t.Bpm100)), BitRate: int(value(t.Bitrate)), ColorID: colorID(value(t.Color)), Comment: value(t.Comment),
			FileSize: f.size, FileType: masterdb.FileType(f.path), FolderPath: f.path, Genre: masterdb.NameID("genre", value(t.Genre)),
			ID: assign(s.trackUUIDs, t.Uuid), Label: masterdb.NameID("label", value(t.RecordLabel)), Length: int(value(t.Duration)),
			OriginalArtist: artistNames[value(t.OriginalArtistUuid)], PlayCount: int(value(t.PlayCount)),
			Rating: int(value(t.Rating)), ReleaseYear: int(value(t.Year)), Remixer: artistNames[value(t.RemixerUuid)],
			SampleRate: int(value(t.SampleRate)), Title: value(t.Title), TrackNo: int(value(t.TrackNumber)),
		}
		key := value(t.Key)
		if a, ok := current[t.Uuid]; ok {
			if bpm := value(a.Bpm100); bpm > 0 {
				row.BPM = int(bpm)
			}
			if a.Key != nil {
				key = *a.Key
			}
		}
		row.Key = masterdb.NameID("key", library.CamelotName(key))
		if row.Title == "" {
			row.Title = strings.TrimSuffix(filepath.Base(f.path), filepath.Ext(f.path))
		}
		if t.AddedAt != nil {
			row.DateCreated, row.CreatedAt = t.AddedAt.Time, t.AddedAt.Local().Format(created)
		}
		s.tracks = append(s.tracks, row)
	}
	ids := map[string]uint32{}
	for id, uuid := range s.trackUUIDs {
		ids[uuid] = id
	}
	for _, o := range observed {
		if id, ok := ids[o.TrackUuid]; ok {
			s.trackIDs[o.Uuid] = id
		}
	}
	s.artists, s.albums = names(s.tracks, func(t masterdb.Track) masterdb.Named { return t.Artist }), names(s.tracks, func(t masterdb.Track) masterdb.Named { return t.Album })
	s.playlistUUIDs = map[uint32]string{}
	playlistIDs := map[string]uint32{}
	for _, p := range playlists {
		playlistIDs[p.Uuid] = assign(s.playlistUUIDs, p.Uuid)
	}
	for _, p := range playlists {
		row := masterdb.Playlist{ID: playlistIDs[p.Uuid], Name: p.Name, ParentID: masterdb.RootID, Seq: int(p.Position)}
		if p.Kind == "folder" {
			row.Attribute = masterdb.AttributeFolder
		}
		if p.ParentUuid != nil {
			row.ParentID = playlistIDs[*p.ParentUuid]
		}
		s.playlists = append(s.playlists, row)
	}
	return nil
}

type file struct {
	path string
	size int64
}

// ! locate finds a track's file where it was imported from, or next to the library when both were moved.
func locate(t cdb.CatalogTrack, dir string) (file, bool) {
	var paths []string
	if t.FileUri != nil {
		if p, err := folder.URIPath(*t.FileUri); err == nil && p != "" {
			paths = append(paths, p)
		}
	}
	if t.FilePath != nil {
		paths = append(paths, filepath.Join(dir, filepath.FromSlash(*t.FilePath)))
	}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err == nil && st.Mode().IsRegular() {
			return file{path: abs, size: st.Size()}, true
		}
	}
	return file{}, false
}

func value[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// ! assign gives a UUID the 32-bit ID players know it by, the same each time a library is served.
func assign(taken map[uint32]string, uuid string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(uuid))
	id := h.Sum32() & 0x7fffffff
	for {
		if _, ok := taken[id]; id != 0 && !ok {
			taken[id] = uuid
			return id
		}
		id = (id + 1) & 0x7fffffff
	}
}

// ! named keeps apart albums or artists that share a name.
func named(kind, uuid, name string) masterdb.Named {
	if name == "" {
		return masterdb.Named{}
	}
	return masterdb.Named{ID: masterdb.NameID(kind, uuid).ID, Name: name}
}

func colorID(name string) uint32 {
	for _, c := range masterdb.DefaultColors {
		if strings.EqualFold(c.Comment, name) {
			return c.ID
		}
	}
	return 0
}

func names(tracks []masterdb.Track, pick func(masterdb.Track) masterdb.Named) []masterdb.Named {
	seen := map[uint32]bool{}
	var out []masterdb.Named
	for _, t := range tracks {
		if n := pick(t); n.ID != 0 && !seen[n.ID] {
			seen[n.ID] = true
			out = append(out, n)
		}
	}
	return out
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
	var analysis string
	err := s.db.QueryRow(`SELECT uuid FROM analyses WHERE track_uuid = ? AND selected = 1`, s.trackUUIDs[trackID]).Scan(&analysis)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrapf(err, "cdbsource: cues of track %d", trackID)
	}
	rows, err := cdb.New(s.db).ListAnalysisCues(context.Background(), analysis)
	if err != nil {
		return nil, errors.Wrapf(err, "cdbsource: cues of track %d", trackID)
	}
	out := make([]masterdb.Cue, 0, len(rows))
	for _, c := range rows {
		cue := masterdb.Cue{
			ColorTableIndex: int(value(c.ColorID)), Comment: value(c.Comment), ContentID: trackID, ID: uint32(c.CueIndex + 1),
			InMsec: int(value(c.TimeMs)), Kind: int(value(c.HotCue)), OutMsec: -1,
		}
		if c.LoopTimeMs != nil {
			cue.OutMsec = int(*c.LoopTimeMs)
		}
		out = append(out, cue)
	}
	return out, nil
}

func (s *Source) blob(what string, id uint32, query string, args ...any) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(query, args...).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.Wrapf(masterdb.ErrNotFound, "%s of track %d", what, id)
	}
	return b, errors.Wrapf(err, "cdbsource: %s of track %d", what, id)
}

func (s *Source) Analysis(trackID uint32, ext string) ([]byte, error) {
	return s.blob(ext+" analysis", trackID, `SELECT f.data FROM analysis_files f JOIN analyses a ON a.uuid = f.analysis_uuid
		WHERE a.track_uuid = ? AND a.selected = 1 AND f.kind = ? AND f.data IS NOT NULL`, s.trackUUIDs[trackID], ext)
}

func (s *Source) Artwork(id uint32) ([]byte, error) {
	for _, t := range s.tracks {
		if t.ID != id && t.Album.ID != id {
			continue
		}
		b, err := s.blob("artwork", t.ID, `SELECT data FROM artwork_files WHERE track_uuid = ? AND data IS NOT NULL ORDER BY file_index LIMIT 1`, s.trackUUIDs[t.ID])
		if !errors.Is(err, masterdb.ErrNotFound) {
			return b, err
		}
	}
	return nil, nil
}

func (*Source) Categories() ([]masterdb.Category, error) {
	return slices.Clone(masterdb.DefaultCategories), nil
}

func (*Source) Colors() ([]masterdb.Color, error) { return slices.Clone(masterdb.DefaultColors), nil }

func (s *Source) Entries(playlistID uint32) ([]masterdb.Entry, error) {
	rows, err := cdb.New(s.db).ListPlaylistTracks(context.Background(), s.playlistUUIDs[playlistID])
	if err != nil {
		return nil, errors.Wrap(err, "cdbsource: playlist "+strconv.FormatUint(uint64(playlistID), 10))
	}
	var out []masterdb.Entry
	for _, r := range rows {
		if id, ok := s.trackIDs[r.CatalogTrackUuid]; ok {
			out = append(out, masterdb.Entry{ContentID: id, PlaylistID: playlistID, TrackNo: len(out) + 1})
		}
	}
	return out, nil
}

func (*Source) Histories() ([]masterdb.History, error) { return nil, nil }

func (*Source) HistoryEntries(uint32) ([]masterdb.Entry, error) { return nil, nil }

func (*Source) ImagePath(string, uint32) (string, error) { return "", nil }

func (s *Source) Playlists() ([]masterdb.Playlist, error) { return slices.Clone(s.playlists), nil }

func (s *Source) Tracks() ([]masterdb.Track, error) { return slices.Clone(s.tracks), nil }
