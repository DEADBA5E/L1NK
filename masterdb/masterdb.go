package masterdb

import (
	"cmp"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
	_ "modernc.org/sqlite"
)

const (
	DefaultPath  = "Library/Pioneer/rekordbox/master.db"
	DefaultShare = "Library/Pioneer/rekordbox/share"
	RootID       = 0
)

var ErrNotFound = errors.New("masterdb: not found")

type Attribute int

const (
	AttributeFolder   Attribute = 1
	AttributePlaylist Attribute = 0
	AttributeSmart    Attribute = 4
)

type Named struct {
	ID   uint32
	Name string
}

type Track struct {
	Album            Named
	AnalysisDataPath string
	Artist           Named
	BPM              int
	BitRate          int
	ColorID          uint32
	Comment          string
	DateCreated      time.Time
	FileSize         int64
	FolderPath       string
	Genre            Named
	ID               uint32
	ImagePath        string
	Key              Named
	Label            Named
	Length           int
	OriginalArtist   Named
	Rating           int
	ReleaseYear      int
	Remixer          Named
	SampleRate       int
	Title            string
}

type Playlist struct {
	Attribute Attribute
	ID        uint32
	Name      string
	ParentID  uint32
	Seq       int
}

type Entry struct {
	ContentID  uint32
	PlaylistID uint32
	TrackNo    int
}

type Cue struct {
	ActiveLoop      int
	Color           int
	ColorTableIndex int
	Comment         string
	ContentID       uint32
	ID              uint32
	InFrame         int
	InMpegAbs       int
	InMpegFrame     int
	InMsec          int
	Kind            int
	OutFrame        int
	OutMpegAbs      int
	OutMpegFrame    int
	OutMsec         int
}

type AnalysisFiles struct {
	DAT   string
	EXT   string
	TwoEX string
}

type Library struct {
	db  *sql.DB
	dir string
}

func Open(path string) (*Library, error) {
	return open(path, Key, iterations)
}

func open(path, passphrase string, rounds int) (*Library, error) {
	enc, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "masterdb")
	}
	wal, err := os.ReadFile(path + "-wal")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Wrap(err, "masterdb")
	}
	plain, err := decryptFile(enc, wal, passphrase, rounds)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "l1nk-masterdb-")
	if err != nil {
		return nil, errors.Wrap(err, "masterdb")
	}
	file := filepath.Join(dir, "master.db")
	if err := os.WriteFile(file, plain, 0o400); err != nil {
		return nil, errors.CombineErrors(errors.Wrap(err, "masterdb"), os.RemoveAll(dir))
	}
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err == nil {
		err = db.Ping()
	}
	if err != nil {
		return nil, errors.CombineErrors(errors.Wrap(err, "masterdb"), os.RemoveAll(dir))
	}
	return &Library{db: db, dir: dir}, nil
}

func (l *Library) Close() error {
	return errors.CombineErrors(l.db.Close(), os.RemoveAll(l.dir))
}

func (t Track) AnalysisFiles(share string) (AnalysisFiles, error) {
	if t.AnalysisDataPath == "" {
		return AnalysisFiles{}, errors.Wrapf(ErrNotFound, "analysis of track %d", t.ID)
	}
	dat := filepath.Join(share, filepath.FromSlash(t.AnalysisDataPath))
	base := strings.TrimSuffix(dat, filepath.Ext(dat))
	return AnalysisFiles{DAT: dat, EXT: base + ".EXT", TwoEX: base + ".2EX"}, nil
}

func parseID(s string) (uint32, error) {
	if s == "" || s == "root" {
		return RootID, nil
	}
	id, err := strconv.ParseUint(s, 10, 32)
	return uint32(id), errors.Wrapf(err, "masterdb: id %q", s)
}

func parseIDs(dst []*uint32, src []string) error {
	for i, s := range src {
		id, err := parseID(s)
		if err != nil {
			return err
		}
		*dst[i] = id
	}
	return nil
}

const trackQuery = `SELECT c.ID, COALESCE(c.Title, ''),
	COALESCE(c.ArtistID, ''), COALESCE(ar.Name, ''), COALESCE(c.AlbumID, ''), COALESCE(al.Name, ''),
	COALESCE(c.GenreID, ''), COALESCE(g.Name, ''), COALESCE(c.KeyID, ''), COALESCE(k.ScaleName, ''),
	COALESCE(c.LabelID, ''), COALESCE(lb.Name, ''), COALESCE(c.RemixerID, ''), COALESCE(rm.Name, ''),
	COALESCE(c.OrgArtistID, ''), COALESCE(oa.Name, ''), COALESCE(c.Commnt, ''), COALESCE(c.BPM, 0),
	COALESCE(c.Length, 0), COALESCE(c.BitRate, 0), COALESCE(c.SampleRate, 0), COALESCE(c.FileSize, 0),
	COALESCE(c.Rating, 0), COALESCE(c.ColorID, ''), COALESCE(c.ReleaseYear, 0), COALESCE(c.DateCreated, ''),
	COALESCE(c.FolderPath, ''), COALESCE(c.AnalysisDataPath, ''), COALESCE(c.ImagePath, '')
	FROM djmdContent c
	LEFT JOIN djmdArtist ar ON ar.ID = c.ArtistID AND COALESCE(ar.rb_local_deleted, 0) = 0
	LEFT JOIN djmdAlbum al ON al.ID = c.AlbumID AND COALESCE(al.rb_local_deleted, 0) = 0
	LEFT JOIN djmdGenre g ON g.ID = c.GenreID AND COALESCE(g.rb_local_deleted, 0) = 0
	LEFT JOIN djmdKey k ON k.ID = c.KeyID AND COALESCE(k.rb_local_deleted, 0) = 0
	LEFT JOIN djmdLabel lb ON lb.ID = c.LabelID AND COALESCE(lb.rb_local_deleted, 0) = 0
	LEFT JOIN djmdArtist rm ON rm.ID = c.RemixerID AND COALESCE(rm.rb_local_deleted, 0) = 0
	LEFT JOIN djmdArtist oa ON oa.ID = c.OrgArtistID AND COALESCE(oa.rb_local_deleted, 0) = 0
	WHERE COALESCE(c.rb_local_deleted, 0) = 0`

func scanTrack(rows *sql.Rows) (Track, error) {
	var t Track
	var ids [9]string
	var date string
	if err := rows.Scan(&ids[0], &t.Title, &ids[1], &t.Artist.Name, &ids[2], &t.Album.Name, &ids[3], &t.Genre.Name,
		&ids[4], &t.Key.Name, &ids[5], &t.Label.Name, &ids[6], &t.Remixer.Name, &ids[7], &t.OriginalArtist.Name,
		&t.Comment, &t.BPM, &t.Length, &t.BitRate, &t.SampleRate, &t.FileSize, &t.Rating, &ids[8], &t.ReleaseYear,
		&date, &t.FolderPath, &t.AnalysisDataPath, &t.ImagePath); err != nil {
		return t, errors.Wrap(err, "masterdb: track")
	}
	err := parseIDs([]*uint32{&t.ID, &t.Artist.ID, &t.Album.ID, &t.Genre.ID, &t.Key.ID, &t.Label.ID, &t.Remixer.ID,
		&t.OriginalArtist.ID, &t.ColorID}, ids[:])
	if err != nil {
		return t, errors.Wrapf(err, "track %s", ids[0])
	}
	if date != "" {
		if t.DateCreated, err = time.Parse(time.DateOnly, date); err != nil {
			return t, errors.Wrapf(err, "masterdb: track %d", t.ID)
		}
	}
	return t, nil
}

func (l *Library) Tracks() ([]Track, error) {
	rows, err := l.db.Query(trackQuery + ` ORDER BY CAST(c.ID AS INTEGER)`)
	if err != nil {
		return nil, errors.Wrap(err, "masterdb: tracks")
	}
	defer func() { _ = rows.Close() }()
	var tracks []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, t)
	}
	return tracks, errors.Wrap(rows.Err(), "masterdb: tracks")
}

func (l *Library) Track(id uint32) (Track, error) {
	rows, err := l.db.Query(trackQuery+` AND c.ID = ?`, strconv.FormatUint(uint64(id), 10))
	if err != nil {
		return Track{}, errors.Wrap(err, "masterdb: track")
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Track{}, errors.Wrap(err, "masterdb: track")
		}
		return Track{}, errors.Wrapf(ErrNotFound, "track %d", id)
	}
	return scanTrack(rows)
}

func (l *Library) Playlists() ([]Playlist, error) {
	rows, err := l.db.Query(`SELECT ID, COALESCE(ParentID, ''), COALESCE(Name, ''), COALESCE(Seq, 0), COALESCE(Attribute, 0)
		FROM djmdPlaylist WHERE COALESCE(rb_local_deleted, 0) = 0 ORDER BY ParentID, Seq, CAST(ID AS INTEGER)`)
	if err != nil {
		return nil, errors.Wrap(err, "masterdb: playlists")
	}
	defer func() { _ = rows.Close() }()
	var playlists []Playlist
	for rows.Next() {
		var p Playlist
		var id, parent string
		if err := rows.Scan(&id, &parent, &p.Name, &p.Seq, &p.Attribute); err != nil {
			return nil, errors.Wrap(err, "masterdb: playlists")
		}
		if err := parseIDs([]*uint32{&p.ID, &p.ParentID}, []string{id, parent}); err != nil {
			return nil, errors.Wrap(err, "playlists")
		}
		playlists = append(playlists, p)
	}
	return playlists, errors.Wrap(rows.Err(), "masterdb: playlists")
}

func (l *Library) Entries(playlistID uint32) ([]Entry, error) {
	rows, err := l.db.Query(`SELECT s.ContentID, COALESCE(s.TrackNo, 0) FROM djmdSongPlaylist s
		JOIN djmdContent c ON c.ID = s.ContentID AND COALESCE(c.rb_local_deleted, 0) = 0
		WHERE s.PlaylistID = ? AND COALESCE(s.rb_local_deleted, 0) = 0 ORDER BY s.TrackNo, CAST(s.ID AS INTEGER)`,
		strconv.FormatUint(uint64(playlistID), 10))
	if err != nil {
		return nil, errors.Wrap(err, "masterdb: entries")
	}
	defer func() { _ = rows.Close() }()
	var entries []Entry
	for rows.Next() {
		e := Entry{PlaylistID: playlistID}
		var id string
		if err := rows.Scan(&id, &e.TrackNo); err != nil {
			return nil, errors.Wrap(err, "masterdb: entries")
		}
		if e.ContentID, err = parseID(id); err != nil {
			return nil, errors.Wrapf(err, "entries of playlist %d", playlistID)
		}
		entries = append(entries, e)
	}
	return entries, errors.Wrap(rows.Err(), "masterdb: entries")
}

func (l *Library) Artists() ([]Named, error) {
	return l.names("djmdArtist", "Name", "ArtistID")
}

func (l *Library) Albums() ([]Named, error) {
	return l.names("djmdAlbum", "Name", "AlbumID")
}

func (l *Library) Genres() ([]Named, error) {
	return l.names("djmdGenre", "Name", "GenreID")
}

func (l *Library) Keys() ([]Named, error) {
	return l.names("djmdKey", "ScaleName", "KeyID")
}

func (l *Library) names(table, name, ref string) ([]Named, error) {
	rows, err := l.db.Query(`SELECT t.ID, COALESCE(t.` + name + `, '') FROM ` + table + ` t
		WHERE COALESCE(t.rb_local_deleted, 0) = 0 AND EXISTS (SELECT 1 FROM djmdContent c
		WHERE c.` + ref + ` = t.ID AND COALESCE(c.rb_local_deleted, 0) = 0) ORDER BY t.` + name + `, CAST(t.ID AS INTEGER)`)
	if err != nil {
		return nil, errors.Wrapf(err, "masterdb: %s", table)
	}
	defer func() { _ = rows.Close() }()
	var names []Named
	for rows.Next() {
		var n Named
		var id string
		if err := rows.Scan(&id, &n.Name); err != nil {
			return nil, errors.Wrapf(err, "masterdb: %s", table)
		}
		if n.ID, err = parseID(id); err != nil {
			return nil, errors.Wrap(err, table)
		}
		names = append(names, n)
	}
	return names, errors.Wrapf(rows.Err(), "masterdb: %s", table)
}

const autoCue = "CUE(Auto)"

// ! Every analysis appends one generation of auto cues with fresh Kinds (1, 2, 3, 5, then 6..9, ...),
// ! written within a second of each other; only a track's newest generation is current.
func (l *Library) Cues(trackID uint32) ([]Cue, error) {
	rows, err := l.db.Query(`SELECT ID, COALESCE(Kind, 0), COALESCE(InMsec, 0), COALESCE(OutMsec, -1),
		COALESCE(InFrame, 0), COALESCE(InMpegFrame, 0), COALESCE(InMpegAbs, 0), COALESCE(OutFrame, 0),
		COALESCE(OutMpegFrame, 0), COALESCE(OutMpegAbs, 0), COALESCE(Color, 0), COALESCE(ColorTableIndex, 0),
		COALESCE(ActiveLoop, 0), COALESCE(Comment, ''), created_at
		FROM djmdCue WHERE ContentID = ? AND COALESCE(rb_local_deleted, 0) = 0 ORDER BY created_at, Kind, InMsec`,
		strconv.FormatUint(uint64(trackID), 10))
	if err != nil {
		return nil, errors.Wrap(err, "masterdb: cues")
	}
	defer func() { _ = rows.Close() }()
	var cues, auto []Cue
	var last time.Time
	for rows.Next() {
		c := Cue{ContentID: trackID}
		var id, created string
		if err := rows.Scan(&id, &c.Kind, &c.InMsec, &c.OutMsec, &c.InFrame, &c.InMpegFrame, &c.InMpegAbs, &c.OutFrame,
			&c.OutMpegFrame, &c.OutMpegAbs, &c.Color, &c.ColorTableIndex, &c.ActiveLoop, &c.Comment, &created); err != nil {
			return nil, errors.Wrap(err, "masterdb: cues")
		}
		if c.ID, err = parseID(id); err != nil {
			return nil, errors.Wrapf(err, "cues of track %d", trackID)
		}
		if c.Comment != autoCue {
			cues = append(cues, c)
			continue
		}
		at, err := time.Parse("2006-01-02 15:04:05.000 -07:00", created)
		if err != nil {
			return nil, errors.Wrapf(err, "masterdb: cue %d", c.ID)
		}
		if at.Sub(last) > time.Second {
			auto = auto[:0]
		}
		last = at
		auto = append(auto, c)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, "masterdb: cues")
	}
	cues = append(cues, auto...)
	slices.SortFunc(cues, func(a, b Cue) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.InMsec, b.InMsec), cmp.Compare(a.ID, b.ID))
	})
	return cues, nil
}
