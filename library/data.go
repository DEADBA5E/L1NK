package library

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

const (
	replyAnlzTag     = 0x4f02
	replyBeatGrid    = 0x4602
	replyCues        = 0x4e02
	replySeekIndex   = 0x4502
	replyUserInfo    = 0x4d02
	replyWaveDetail  = 0x4a02
	replyWavePreview = 0x4402
)

const (
	artworkTables = "djmdContent,djmdAlbum"
	mediumArtwork = "_m"
	reqArtwork2   = 0x2103
	reqPlayState  = 0x2705
	reqSaveWave   = 0x2005
	reqSearch     = 0x1300
	reqSeekIndex  = 0x2504
	reqUserInfo   = 0x3006
	statusNone    = 0x32
	userInfoSize  = 0xa0
)

type dataFunc func(*Library, dbserver.Message) (dbserver.Reply, error)

var data = map[uint16]dataFunc{
	0x1300: (*Library).search,
	0x2002: (*Library).metadata,
	0x2003: (*Library).artwork,
	0x2004: (*Library).wavePreview,
	0x2005: ack(reqSaveWave),
	0x2102: (*Library).trackInfo,
	0x2103: (*Library).artwork,
	0x2204: convertedReply(replyBeatGrid, "DAT", "PQTZ", beatGrid, true),
	0x2301: (*Library).bankCues,
	0x2504: convertedReply(replySeekIndex, "DAT", "PVBR", seekIndex, false),
	0x2705: ack(reqPlayState),
	0x2904: convertedReply(replyWaveDetail, "EXT", "PWV3", waveDetail, false),
	0x2b04: (*Library).cues,
	0x2c04: (*Library).anlzTag,
	0x2d04: (*Library).anlzTag,
	0x3006: func(*Library, dbserver.Message) (dbserver.Reply, error) {
		return blobReply(reqUserInfo, replyUserInfo, 0, make([]byte, userInfoSize)), nil
	},
}

func available(typ uint16, value uint32) dbserver.Reply {
	return dbserver.Reply{Messages: []dbserver.Message{{
		Args: []dbserver.Field{dbserver.Number(uint32(typ)), dbserver.Number(value)}, Type: dbserver.TypeAvailable,
	}}}
}

func ack(typ uint16) dataFunc {
	return func(*Library, dbserver.Message) (dbserver.Reply, error) { return available(typ, 0), nil }
}

func blobReply(reqType, replyType uint16, status uint32, blob []byte, extra ...uint32) dbserver.Reply {
	args := []dbserver.Field{dbserver.Number(uint32(reqType)), dbserver.Number(status), dbserver.Number(uint32(len(blob))), dbserver.Blob(blob)}
	for _, e := range extra {
		args = append(args, dbserver.Number(e))
	}
	return dbserver.Reply{Messages: []dbserver.Message{{Args: args, Type: replyType}}}
}

func (l *Library) metadata(req dbserver.Message) (dbserver.Reply, error) {
	t, err := l.track(req.Arg(1))
	if err != nil {
		return dbserver.Reply{Menu: []dbserver.Item{}}, err
	}
	added := ""
	if at, ok := addedDate(t); ok {
		added = at.Format(time.DateOnly)
	}
	named := func(n masterdb.Named, typ uint32) dbserver.Item {
		it := dbserver.Item{ID: n.ID, Label: n.Name, Type: typ}
		if n.Name != "" {
			it.Number = 1
		}
		return it
	}
	return dbserver.Reply{Menu: []dbserver.Item{
		trackRow(t, 0, 0),
		named(t.Artist, itemArtist),
		named(t.Album, itemAlbum),
		{ID: uint32(t.Length), Type: itemDuration},
		{ID: uint32(t.BPM), Type: itemTempo},
		named(t.Key, itemKey),
		{ID: uint32(t.Rating), Type: itemRating},
		{ID: 0, Type: itemColor + t.ColorID},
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

// ! rekordbox shows a track's date added as the local date of its created_at timestamp.
func addedDate(t masterdb.Track) (time.Time, bool) {
	if at, err := time.Parse("2006-01-02 15:04:05.000 -07:00", t.CreatedAt); err == nil {
		return at.Local(), true
	}
	return t.DateCreated, !t.DateCreated.IsZero()
}

func (l *Library) trackInfo(req dbserver.Message) (dbserver.Reply, error) {
	t, err := l.track(req.Arg(1))
	if err != nil {
		return dbserver.Reply{Menu: []dbserver.Item{}}, err
	}
	return dbserver.Reply{Menu: []dbserver.Item{
		{ID: uint32(max(t.FileType, 1)), Type: itemTitle},
		{ID: uint32(t.Length), Type: itemDuration},
		{ID: uint32(t.BPM), Type: itemTempo},
		{ID: t.ID, Label: t.Comment, Type: itemComment},
		{ID: t.ID, Label: t.FolderPath, Number: uint32(t.FileSize), Type: itemPath},
		{ID: 1, Type: 0x2f},
		{ID: t.Key.ID, Label: t.Key.Name, Type: itemKey},
	}}, nil
}

func mediumPath(share, image string) string {
	ext := filepath.Ext(image)
	return filepath.Join(share, strings.TrimSuffix(image, ext)+mediumArtwork+ext)
}

func (l *Library) artwork(req dbserver.Message) (dbserver.Reply, error) {
	id := req.Arg(1)
	if s, ok := l.Source.(Stored); ok {
		b, err := s.Artwork(id)
		if err != nil || len(b) == 0 {
			return blobReply(req.Type, dbserver.TypeArtworkReply, statusNone, nil), err
		}
		return blobReply(req.Type, dbserver.TypeArtworkReply, 0, b), nil
	}
	for _, table := range strings.Split(artworkTables, ",") {
		image, err := l.Source.ImagePath(table, id)
		if err != nil || image == "" {
			continue
		}
		b, err := l.readFile(mediumPath(l.Share, image))
		if err != nil {
			b, err = l.readFile(filepath.Join(l.Share, image))
		}
		if err != nil {
			return blobReply(req.Type, dbserver.TypeArtworkReply, statusNone, nil), errors.Wrap(err, "library: artwork")
		}
		return blobReply(req.Type, dbserver.TypeArtworkReply, 0, b), nil
	}
	return blobReply(req.Type, dbserver.TypeArtworkReply, statusNone, nil), nil
}

// ! rekordbox searches every artist and album row and the tracks in the order they were
// ! added, keeps the first 1000 matching tracks, and lists each group by its ID read as a
// ! signed 32-bit number.
func (l *Library) search(req dbserver.Message) (dbserver.Reply, error) {
	if len(req.Args) < 4 || req.Args[3].Kind != dbserver.KindString {
		return dbserver.Reply{Menu: []dbserver.Item{}}, errors.New("library: search without text")
	}
	text := searchKey(req.Args[3].String)
	if text == "" {
		return dbserver.Reply{Menu: []dbserver.Item{}}, nil
	}
	match := func(s string) bool { return strings.Contains(searchKey(s), text) }
	l.mu.Lock()
	var artists, albums []dbserver.Item
	for _, a := range l.artistRows {
		if match(a.Name) {
			artists = append(artists, dbserver.Item{ID: a.ID, Label: a.Name, Type: itemArtist})
		}
	}
	for _, a := range l.albumRows {
		if match(a.Name) {
			albums = append(albums, dbserver.Item{Artwork: a.ID, ID: a.ID, Label: a.Name, Type: itemAlbum})
		}
	}
	l.mu.Unlock()
	bySigned := func(n []dbserver.Item) {
		slices.SortStableFunc(n, func(a, b dbserver.Item) int { return cmp.Compare(int32(a.ID), int32(b.ID)) })
	}
	bySigned(artists)
	bySigned(albums)
	tracks := l.all(func(t masterdb.Track) bool { return match(t.Title) })
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	if len(tracks) > searchLimit {
		tracks = tracks[:searchLimit]
	}
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int { return cmp.Compare(int32(a.ID), int32(b.ID)) })
	items := append(artists, albums...)
	items = append(items, rows(tracks, 0, noPosition)...)
	return dbserver.Reply{Menu: items}, nil
}

func (l *Library) tags(id uint32, ext string, wanted ...string) (map[string][]byte, error) {
	t, err := l.track(id)
	if err != nil {
		return nil, err
	}
	tags, fileErr := l.fileTags(t, ext)
	return l.overlay(id, t.FolderPath, ext, wanted, tags, fileErr)
}

func (l *Library) fileTags(t masterdb.Track, ext string) (map[string][]byte, error) {
	if s, ok := l.Source.(Stored); ok {
		b, err := s.Analysis(t.ID, ext)
		if err != nil {
			return nil, err
		}
		return parseTags(t.Title+" "+ext, b)
	}
	files, err := t.AnalysisFiles(l.Share)
	if err != nil {
		return nil, err
	}
	path := map[string]string{"2EX": files.TwoEX, "DAT": files.DAT, "EXT": files.EXT}[ext]
	if path == "" {
		return nil, errors.Wrapf(ErrNoTag, "no %s file", ext)
	}
	return l.readTags(path)
}

func (l *Library) anlzTag(req dbserver.Message) (dbserver.Reply, error) {
	tag, ext := fourCC(req.Arg(2)), strings.TrimRight(strings.ToUpper(fourCC(req.Arg(3))), "\x00")
	if ext == "XE2" {
		ext = "2EX"
	}
	tags, err := l.tags(req.Arg(1), ext, tag)
	if err != nil {
		return blobReply(req.Type, replyAnlzTag, statusNone, nil, 0), err
	}
	t, ok := tags[tag]
	if !ok {
		return blobReply(req.Type, replyAnlzTag, statusNone, nil, 0), nil
	}
	return blobReply(req.Type, replyAnlzTag, 0, tagBlob(t), 1), nil
}

func convertedReply(replyType uint16, ext, tag string, convert func([]byte) ([]byte, error), trailing bool) dataFunc {
	return func(l *Library, req dbserver.Message) (dbserver.Reply, error) {
		var extra []uint32
		if trailing {
			extra = []uint32{0}
		}
		tags, err := l.tags(req.Arg(1), ext, tag)
		if err != nil {
			return blobReply(req.Type, replyType, statusNone, nil, extra...), err
		}
		raw, ok := tags[tag]
		if !ok {
			return blobReply(req.Type, replyType, statusNone, nil, extra...), nil
		}
		blob, err := convert(raw)
		if err != nil {
			return blobReply(req.Type, replyType, statusNone, nil, extra...), err
		}
		return blobReply(req.Type, replyType, 0, blob, extra...), nil
	}
}

func (l *Library) wavePreview(req dbserver.Message) (dbserver.Reply, error) {
	tags, err := l.tags(req.Arg(2), "DAT", "PWAV", "PWV2")
	if err != nil {
		return blobReply(req.Type, replyWavePreview, statusNone, nil), err
	}
	blob, err := wavePreview(tags["PWAV"], tags["PWV2"])
	if err != nil {
		return blobReply(req.Type, replyWavePreview, statusNone, nil), err
	}
	return blobReply(req.Type, replyWavePreview, 0, blob), nil
}

func (l *Library) cues(req dbserver.Message) (dbserver.Reply, error) {
	cues, err := l.Source.AllCues(req.Arg(1))
	if err != nil {
		return blobReply(req.Type, replyCues, statusNone, nil, 0), err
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
	if n == 0 {
		return blobReply(req.Type, replyCues, statusNone, nil, 0), nil
	}
	return blobReply(req.Type, replyCues, 0, blob, uint32(n)), nil
}

func (l *Library) bankCues(req dbserver.Message) (dbserver.Reply, error) {
	source, ok := l.Source.(Banker)
	if !ok {
		return blobReply(req.Type, replyCues, 1, nil, 0), nil
	}
	bank, err := source.BankCues(req.Arg(1))
	if err != nil {
		return blobReply(req.Type, replyCues, 1, nil, 0), err
	}
	cues := make([]masterdb.Cue, len(bank))
	for i, c := range bank {
		cues[i] = c.Cue
		cues[i].Kind = hotCueKind(c.TrackNo)
	}
	blob, n := cueEntries(cues)
	if n == 0 {
		return blobReply(req.Type, replyCues, 1, nil, 0), nil
	}
	return blobReply(req.Type, replyCues, 0, blob, uint32(n)), nil
}
