package library

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

const (
	itemAlbum      = 0x02
	itemArtist     = 0x07
	itemBitRate    = 0x10
	itemColor      = 0x13
	itemComment    = 0x23
	itemDateAdded  = 0x2e
	itemDuration   = 0x0b
	itemFolder     = 0x01
	itemGenre      = 0x06
	itemKey        = 0x0f
	itemLabel      = 0x0e
	itemOrigArtist = 0x28
	itemPath       = 0x00
	itemPlaylist   = 0x08
	itemRating     = 0x0a
	itemRemixer    = 0x29
	itemTempo      = 0x0d
	itemTitle      = 0x04
	itemYear       = 0x11
)

const (
	reqAlbumTracks  = 0x1103
	reqAlbums       = 0x1003
	reqArtistAlbums = 0x1102
	reqArtists      = 0x1002
	reqPlaylist     = 0x1105
	reqRoot         = 0x1000
	reqSeekIndex    = 0x2504
	reqTracks       = 0x1004
)

const (
	replyAnlzTag     = 0x4f02
	replyBeatGrid    = 0x4602
	replyCues        = 0x4e02
	replySeekIndex   = 0x4502
	replyWaveDetail  = 0x4a02
	replyWavePreview = 0x4402
)

type Source interface {
	Cues(trackID uint32) ([]masterdb.Cue, error)
	Entries(playlistID uint32) ([]masterdb.Entry, error)
	Playlists() ([]masterdb.Playlist, error)
	Tracks() ([]masterdb.Track, error)
}

type Library struct {
	Share     string
	Source    Source
	mu        sync.Mutex
	playlists []masterdb.Playlist
	tracks    map[uint32]masterdb.Track
}

func (l *Library) Load() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	tracks, err := l.Source.Tracks()
	if err != nil {
		return err
	}
	playlists, err := l.Source.Playlists()
	if err != nil {
		return err
	}
	l.tracks = make(map[uint32]masterdb.Track, len(tracks))
	for _, t := range tracks {
		l.tracks[t.ID] = t
	}
	l.playlists = playlists
	return nil
}

func (l *Library) Files() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	files := make([]string, 0, len(l.tracks))
	for _, t := range l.tracks {
		if t.FolderPath != "" {
			files = append(files, t.FolderPath)
		}
	}
	slices.Sort(files)
	return files
}

func (l *Library) Counts() (tracks, playlists int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.playlists {
		if p.Attribute != masterdb.AttributeFolder {
			playlists++
		}
	}
	return len(l.tracks), playlists
}

func (l *Library) track(id uint32) (masterdb.Track, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.tracks[id]
	if !ok {
		return t, errors.Newf("library: no track %d", id)
	}
	return t, nil
}

func root(id uint32, label string, typ uint32) dbserver.Item {
	return dbserver.Item{ID: id, Label: "￺" + label + "￻", Type: typ}
}

func (l *Library) Handle(_ context.Context, req dbserver.Message) (dbserver.Reply, error) {
	switch req.Type {
	case reqRoot:
		return dbserver.Reply{Menu: []dbserver.Item{
			root(0x02, "ARTIST", 0x81), root(0x03, "ALBUM", 0x82), root(0x04, "TRACK", 0x83),
			root(0x0c, "KEY", 0x8b), root(0x05, "PLAYLIST", 0x84), root(0x16, "HISTORY", 0x95),
			root(0x12, "SEARCH", 0x91), root(0x1a, "MATCHING", 0xaa),
		}}, nil
	case reqPlaylist:
		return l.playlist(req.Arg(2), req.Arg(3) != 0)
	case reqTracks:
		return dbserver.Reply{Menu: l.rows(l.sortedTracks(func(masterdb.Track) bool { return true }))}, nil
	case reqArtists:
		return dbserver.Reply{Menu: l.names(func(t masterdb.Track) masterdb.Named { return t.Artist }, itemArtist, nil)}, nil
	case reqArtistAlbums:
		artist := req.Arg(2)
		return dbserver.Reply{Menu: l.names(func(t masterdb.Track) masterdb.Named { return t.Album }, itemAlbum, func(t masterdb.Track) bool { return t.Artist.ID == artist })}, nil
	case reqAlbums:
		return dbserver.Reply{Menu: l.names(func(t masterdb.Track) masterdb.Named { return t.Album }, itemAlbum, nil)}, nil
	case reqAlbumTracks:
		artist, album := req.Arg(2), req.Arg(3)
		return dbserver.Reply{Menu: l.rows(l.sortedTracks(func(t masterdb.Track) bool {
			return t.Album.ID == album && (artist == 0 || t.Artist.ID == artist)
		}))}, nil
	case dbserver.TypeMetadata:
		return l.metadata(req.Arg(1))
	case dbserver.TypeTrackInfo:
		return l.trackInfo(req.Arg(1))
	case dbserver.TypeArtwork:
		return dbserver.Reply{Messages: []dbserver.Message{{Args: []dbserver.Field{
			dbserver.Number(uint32(dbserver.TypeArtwork)), dbserver.Number(0x32), dbserver.Number(0), dbserver.Blob(nil),
		}, Type: dbserver.TypeArtworkReply}}}, nil
	case dbserver.TypeAnlzTag, dbserver.TypeAnlzTag2EX:
		return l.anlzTag(req.Type, req.Arg(1), fourCC(req.Arg(2)), fourCC(req.Arg(3)))
	case dbserver.TypeBeatGrid:
		return l.converted(req.Type, replyBeatGrid, req.Arg(1), "DAT", "PQTZ", beatGrid, true)
	case reqSeekIndex:
		return l.converted(req.Type, replySeekIndex, req.Arg(1), "DAT", "PVBR", seekIndex, false)
	case dbserver.TypeWaveDetail:
		return l.converted(req.Type, replyWaveDetail, req.Arg(1), "EXT", "PWV3", waveDetail, false)
	case dbserver.TypeWavePreview:
		return l.wavePreview(req.Arg(2))
	case dbserver.TypeCuesNXS2:
		return l.cues(req.Arg(1))
	}
	return dbserver.Reply{}, nil
}

func (l *Library) playlist(id uint32, folder bool) (dbserver.Reply, error) {
	if !folder {
		entries, err := l.Source.Entries(id)
		if err != nil {
			return dbserver.Reply{}, err
		}
		slices.SortFunc(entries, func(a, b masterdb.Entry) int { return cmp.Compare(a.TrackNo, b.TrackNo) })
		var tracks []masterdb.Track
		for _, e := range entries {
			if t, err := l.track(e.ContentID); err == nil {
				tracks = append(tracks, t)
			}
		}
		return dbserver.Reply{Menu: l.rows(tracks)}, nil
	}
	l.mu.Lock()
	var children []masterdb.Playlist
	for _, p := range l.playlists {
		if p.ParentID == id {
			children = append(children, p)
		}
	}
	l.mu.Unlock()
	slices.SortFunc(children, func(a, b masterdb.Playlist) int { return cmp.Compare(a.Seq, b.Seq) })
	items := make([]dbserver.Item, 0, len(children))
	for i, p := range children {
		typ := uint32(itemPlaylist)
		if p.Attribute == masterdb.AttributeFolder {
			typ = itemFolder
		}
		items = append(items, dbserver.Item{ID: p.ID, Label: p.Name, Position: uint32(i + 1), Type: typ})
	}
	return dbserver.Reply{Menu: items}, nil
}

func (l *Library) sortedTracks(keep func(masterdb.Track) bool) []masterdb.Track {
	l.mu.Lock()
	var tracks []masterdb.Track
	for _, t := range l.tracks {
		if keep(t) {
			tracks = append(tracks, t)
		}
	}
	l.mu.Unlock()
	slices.SortFunc(tracks, func(a, b masterdb.Track) int {
		return cmp.Or(compareNames(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return tracks
}

func (l *Library) names(name func(masterdb.Track) masterdb.Named, typ uint32, keep func(masterdb.Track) bool) []dbserver.Item {
	seen := map[uint32]string{}
	l.mu.Lock()
	for _, t := range l.tracks {
		if n := name(t); n.ID != 0 && (keep == nil || keep(t)) {
			seen[n.ID] = n.Name
		}
	}
	l.mu.Unlock()
	items := make([]dbserver.Item, 0, len(seen))
	for id, label := range seen {
		items = append(items, dbserver.Item{ID: id, Label: label, Type: typ})
	}
	slices.SortFunc(items, func(a, b dbserver.Item) int {
		return cmp.Or(compareNames(a.Label, b.Label), cmp.Compare(a.ID, b.ID))
	})
	return items
}

func compareNames(a, b string) int {
	letter := func(s string) bool {
		for _, r := range s {
			return unicode.IsLetter(r)
		}
		return false
	}
	if la, lb := letter(a), letter(b); la != lb {
		if la {
			return -1
		}
		return 1
	}
	return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
}

func titleItem(t masterdb.Track) dbserver.Item {
	return dbserver.Item{
		Artwork: t.ID, ID: t.ID, Label: t.Title, Label3: t.Key.Name, Number2: KeyCode(t.Key.Name), Number3: t.Key.ID,
		Number4: uint32(t.BPM), Type: itemTitle, Unknown: 0x100,
	}
}

func (l *Library) rows(tracks []masterdb.Track) []dbserver.Item {
	items := make([]dbserver.Item, 0, len(tracks))
	for i, t := range tracks {
		it := titleItem(t)
		it.Flags = 0x1000000
		it.Position = uint32(i + 1)
		items = append(items, it)
	}
	return items
}

func (l *Library) metadata(id uint32) (dbserver.Reply, error) {
	t, err := l.track(id)
	if err != nil {
		return dbserver.Reply{}, err
	}
	added := ""
	if !t.DateCreated.IsZero() {
		added = t.DateCreated.Format("2006-01-02")
	}
	named := func(n masterdb.Named, typ uint32) dbserver.Item {
		it := dbserver.Item{ID: n.ID, Label: n.Name, Type: typ}
		if n.Name != "" {
			it.Number = 1
		}
		return it
	}
	return dbserver.Reply{Menu: []dbserver.Item{
		titleItem(t),
		named(t.Artist, itemArtist),
		named(t.Album, itemAlbum),
		{ID: uint32(t.Length), Type: itemDuration},
		{ID: uint32(t.BPM), Type: itemTempo},
		named(t.Key, itemKey),
		{ID: uint32(t.Rating), Type: itemRating},
		{ID: t.ColorID, Type: itemColor},
		{ID: t.Genre.ID, Label: t.Genre.Name, Type: itemGenre},
		{ID: t.ID, Label: added, Number: 1, Type: itemDateAdded},
		{ID: t.ID, Label: t.Comment, Type: itemComment},
		{ID: uint32(t.BitRate), Type: itemBitRate},
		{ID: uint32(t.ReleaseYear), Type: itemYear},
		{ID: t.Label.ID, Label: t.Label.Name, Type: itemLabel},
		{ID: t.OriginalArtist.ID, Label: t.OriginalArtist.Name, Type: itemOrigArtist},
		{ID: t.Remixer.ID, Label: t.Remixer.Name, Type: itemRemixer},
	}}, nil
}

func (l *Library) trackInfo(id uint32) (dbserver.Reply, error) {
	t, err := l.track(id)
	if err != nil {
		return dbserver.Reply{}, err
	}
	return dbserver.Reply{Menu: []dbserver.Item{
		{ID: 1, Type: itemTitle},
		{ID: uint32(t.Length), Type: itemDuration},
		{ID: uint32(t.BPM), Type: itemTempo},
		{ID: t.ID, Label: t.Comment, Type: itemComment},
		{ID: t.ID, Label: t.FolderPath, Number: uint32(t.FileSize), Type: itemPath},
		{ID: 1, Type: 0x2f},
		{ID: t.Key.ID, Label: t.Key.Name, Type: itemKey},
	}}, nil
}

func (l *Library) tags(id uint32, ext string) (map[string][]byte, error) {
	t, err := l.track(id)
	if err != nil {
		return nil, err
	}
	files, err := t.AnalysisFiles(l.Share)
	if err != nil {
		return nil, err
	}
	path := map[string]string{"2EX": files.TwoEX, "DAT": files.DAT, "EXT": files.EXT}[ext]
	if path == "" {
		return nil, errors.Wrapf(ErrNoTag, "no %s file", ext)
	}
	return readTags(path)
}

func blobReply(reqType, replyType uint16, blob []byte, extra ...uint32) dbserver.Reply {
	args := []dbserver.Field{dbserver.Number(uint32(reqType)), dbserver.Number(0), dbserver.Number(uint32(len(blob))), dbserver.Blob(blob)}
	for _, e := range extra {
		args = append(args, dbserver.Number(e))
	}
	return dbserver.Reply{Messages: []dbserver.Message{{Args: args, Type: replyType}}}
}

func (l *Library) anlzTag(reqType uint16, id uint32, tag, ext string) (dbserver.Reply, error) {
	ext = strings.TrimRight(strings.ToUpper(ext), "\x00")
	if len(ext) == 3 && ext == "XE2" {
		ext = "2EX"
	}
	tags, err := l.tags(id, ext)
	if err != nil {
		return blobReply(reqType, replyAnlzTag, nil, 0), err
	}
	t, ok := tags[tag]
	if !ok {
		return blobReply(reqType, replyAnlzTag, nil, 0), errors.Wrap(ErrNoTag, tag)
	}
	return blobReply(reqType, replyAnlzTag, tagBlob(t), 1), nil
}

func (l *Library) converted(reqType, replyType uint16, id uint32, ext, tag string, convert func([]byte) ([]byte, error), trailing bool) (dbserver.Reply, error) {
	var extra []uint32
	if trailing {
		extra = []uint32{0}
	}
	tags, err := l.tags(id, ext)
	if err != nil {
		return blobReply(reqType, replyType, nil, extra...), err
	}
	raw, ok := tags[tag]
	if !ok {
		return blobReply(reqType, replyType, nil, extra...), errors.Wrap(ErrNoTag, tag)
	}
	blob, err := convert(raw)
	if err != nil {
		return blobReply(reqType, replyType, nil, extra...), err
	}
	return blobReply(reqType, replyType, blob, extra...), nil
}

func (l *Library) wavePreview(id uint32) (dbserver.Reply, error) {
	tags, err := l.tags(id, "DAT")
	if err != nil {
		return blobReply(dbserver.TypeWavePreview, replyWavePreview, nil), err
	}
	blob, err := wavePreview(tags["PWAV"], tags["PWV2"])
	if err != nil {
		return blobReply(dbserver.TypeWavePreview, replyWavePreview, nil), err
	}
	return blobReply(dbserver.TypeWavePreview, replyWavePreview, blob), nil
}

func (l *Library) cues(id uint32) (dbserver.Reply, error) {
	cues, err := l.Source.Cues(id)
	if err != nil {
		return blobReply(dbserver.TypeCuesNXS2, replyCues, nil, 0), err
	}
	order := func(c masterdb.Cue) int {
		if slot := hotCueSlot(c.Kind); slot > 0 {
			return slot
		}
		return 99
	}
	slices.SortFunc(cues, func(a, b masterdb.Cue) int {
		return cmp.Or(cmp.Compare(order(a), order(b)), cmp.Compare(a.InMsec, b.InMsec))
	})
	blob, n := cueEntries(cues)
	return blobReply(dbserver.TypeCuesNXS2, replyCues, blob, uint32(n)), nil
}
