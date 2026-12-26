package cdbsource

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/folder"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/DEADBEA7/beat/grid"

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
	cache         map[string][]byte
	cacheMu       sync.Mutex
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
			Color: -1, Comment: value(c.Comment), ContentID: trackID, ID: uint32(c.CueIndex + 1),
			InMsec: int(value(c.TimeMs)), Kind: int(value(c.HotCue)), OutMsec: -1,
		}
		if cue.Kind == 0 {
			cue.Color = int(value(c.ColorID)) - 1
		} else {
			cue.ColorTableIndex = int(value(c.ColorID))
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
	b, err := s.blob(ext+" analysis", trackID, `SELECT f.data FROM analysis_files f JOIN analyses a ON a.uuid = f.analysis_uuid
		WHERE a.track_uuid = ? AND a.selected = 1 AND f.kind = ? AND f.data IS NOT NULL`, s.trackUUIDs[trackID], ext)
	if err == nil {
		return b, nil
	}
	if !errors.Is(err, masterdb.ErrNotFound) {
		return nil, err
	}
	return s.synthesize(trackID, ext)
}

// ! synthesize builds an ANLZ file from the parsed analysis tables when the library is a v1 file,
// ! which stores no original analysis_files.data for DAT, EXT and 2EX.
func (s *Source) synthesize(trackID uint32, ext string) ([]byte, error) {
	uuid, err := s.analysisUUID(trackID)
	if err != nil {
		return nil, err
	}
	key := uuid + "/" + ext
	s.cacheMu.Lock()
	b, ok := s.cache[key]
	s.cacheMu.Unlock()
	if ok {
		return b, nil
	}
	tags, err := s.analysisTags(uuid)
	if err != nil {
		return nil, err
	}
	var names []string
	switch ext {
	case "DAT":
		names = []string{"PQTZ", "PWAV", "PWV2", "PVBR"}
	case "EXT":
		names = []string{"PQTZ", "PWV3", "PWV4", "PWV5", "PSSI", "PQT2"}
	case "2EX":
		names = []string{"PWV6", "PWV7", "PWVC"}
	default:
		return nil, errors.Wrapf(masterdb.ErrNotFound, "%s analysis of track %d", ext, trackID)
	}
	found := false
	for _, n := range names {
		if _, ok := tags[n]; ok {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.Wrapf(masterdb.ErrNotFound, "%s analysis of track %d", ext, trackID)
	}
	out := anlzFile(tags, names)
	s.cacheMu.Lock()
	if s.cache == nil {
		s.cache = map[string][]byte{}
	}
	s.cache[key] = out
	s.cacheMu.Unlock()
	return out, nil
}

func (s *Source) analysisUUID(trackID uint32) (string, error) {
	var uuid string
	err := s.db.QueryRow(`SELECT uuid FROM analyses WHERE track_uuid = ? AND selected = 1`, s.trackUUIDs[trackID]).Scan(&uuid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.Wrapf(masterdb.ErrNotFound, "analysis of track %d", trackID)
	}
	if err != nil {
		return "", errors.Wrapf(err, "cdbsource: analysis of track %d", trackID)
	}
	return uuid, nil
}

func (s *Source) analysisTags(uuid string) (map[string][]byte, error) {
	tags := map[string][]byte{}
	rows, err := s.db.Query(`SELECT kind, data, entry_bytes, entry_count FROM waveforms WHERE analysis_uuid = ?`, uuid)
	if err != nil {
		return nil, errors.Wrapf(err, "cdbsource: waveforms of analysis %s", uuid)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var data []byte
		var entryBytes, entryCount int
		if err := rows.Scan(&kind, &data, &entryBytes, &entryCount); err != nil {
			return nil, errors.Wrapf(err, "cdbsource: waveforms of analysis %s", uuid)
		}
		if len(data) == 0 {
			continue
		}
		n := uint32(entryCount)
		var tag []byte
		switch kind {
		case "PWAV":
			tag = anlzTag("PWAV", 0x14, data, n, 0x10000)
		case "PWV2":
			tag = anlzTag("PWV2", 0x14, data, n, 0x10000)
		case "PWV3":
			tag = anlzTag("PWV3", 0x18, data, uint32(max(entryBytes, 1)), n, 0x960000)
		case "PWV4":
			tag = anlzTag("PWV4", 0x18, data, uint32(max(entryBytes, 6)), n, 0)
		case "PWV5":
			tag = anlzTag("PWV5", 0x18, data, uint32(max(entryBytes, 2)), n, 0x960305)
		case "PWV6":
			tag = anlzTag("PWV6", 0x14, data, uint32(max(entryBytes, 3)), n)
		case "PWV7":
			tag = anlzTag("PWV7", 0x18, data, uint32(max(entryBytes, 3)), n, 0x960000)
		}
		if tag != nil {
			tags[kind] = tag
		}
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrapf(err, "cdbsource: waveforms of analysis %s", uuid)
	}
	var beatsJSON sql.NullString
	if err := s.db.QueryRow(`SELECT beats_json FROM beats WHERE analysis_uuid = ?`, uuid).Scan(&beatsJSON); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, errors.Wrapf(err, "cdbsource: beats of analysis %s", uuid)
	}
	if beatsJSON.Valid && beatsJSON.String != "" {
		var rows [][]int64
		if err := json.Unmarshal([]byte(beatsJSON.String), &rows); err == nil && len(rows) > 0 {
			beats := make([]grid.DetailedBeatInfo, 0, len(rows))
			for _, r := range rows {
				if len(r) < 3 {
					continue
				}
				us := r[2] * 1000
				if len(r) > 3 {
					us = r[3]
				}
				beats = append(beats, grid.DetailedBeatInfo{BPM: uint16(r[1]), Frac: uint16(us % 1000), Ms: uint32(us / 1000), Num: uint16(r[0])})
			}
			if len(beats) > 0 {
				tags["PQTZ"] = grid.PQTZTag(beats)
			}
		}
	}
	var entries []byte
	var entryCount sql.NullInt64
	if err := s.db.QueryRow(`SELECT entries, entry_count FROM vbr_info WHERE analysis_uuid = ?`, uuid).Scan(&entries, &entryCount); err == nil && len(entries) > 0 {
		tags["PVBR"] = anlzTag("PVBR", 0x10, entries, 0)
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, errors.Wrapf(err, "cdbsource: vbr_info of analysis %s", uuid)
	}
	return tags, nil
}

func anlzTag(name string, header int, body []byte, fields ...uint32) []byte {
	be := binary.BigEndian
	b := make([]byte, header, header+len(body))
	copy(b, name)
	be.PutUint32(b[4:], uint32(header))
	be.PutUint32(b[8:], uint32(header+len(body)))
	for i, f := range fields {
		if 12+4*i+4 <= len(b) {
			be.PutUint32(b[12+4*i:], f)
		}
	}
	return append(b, body...)
}

func anlzFile(tags map[string][]byte, names []string) []byte {
	be := binary.BigEndian
	out := make([]byte, 28)
	copy(out, "PMAI")
	be.PutUint32(out[4:], 28)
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
