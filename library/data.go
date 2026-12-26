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
	0x2204: convertedReply(replyBeatGrid, "DAT", "PQTZ", beatGrid, statusNone, 0),
	0x2301: (*Library).bankCues,
	0x2504: convertedReply(replySeekIndex, "DAT", "PVBR", seekIndex, 0),
	0x2705: ack(reqPlayState),
	0x2904: convertedReply(replyWaveDetail, "EXT", "PWV3", waveDetail, statusNone),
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

func (l *Library) colorName(id uint32) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.colors {
		if c.ID == id {
			return c.Comment
		}
	}
	return ""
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
	row := func(category string, typ, id uint32, label string) dbserver.Item {
		it := dbserver.Item{ID: id, Label: label, Type: typ}
		if l.shows(category) {
			it.Number = 1
		}
		return it
	}
	return dbserver.Reply{Menu: []dbserver.Item{
		trackRow(t, 0, 0),
		row("ARTIST", itemArtist, t.Artist.ID, t.Artist.Name),
		row("ALBUM", itemAlbum, t.Album.ID, t.Album.Name),
		row("TIME", itemDuration, uint32(t.Length), ""),
		row("BPM", itemTempo, uint32(t.BPM), ""),
		row("KEY", itemKey, t.Key.ID, t.Key.Name),
		row("RATING", itemRating, uint32(t.Rating), ""),
		row("COLOR", itemColor+t.ColorID, t.ColorID, l.colorName(t.ColorID)),
		row("GENRE", itemGenre, t.Genre.ID, t.Genre.Name),
		row("DATE ADDED", itemDateAdded, t.ID, added),
		{ID: t.ID, Label: t.Comment, Type: itemComment},
		row("BITRATE", itemBitRate, uint32(t.BitRate), ""),
		row("YEAR", itemYear, uint32(t.ReleaseYear), ""),
		row("LABEL", itemLabel, t.Label.ID, t.Label.Name),
		row("ORIGINAL ARTIST", itemOrigArtist, t.OriginalArtist.ID, t.OriginalArtist.Name),
		row("REMIXER", itemRemixer, t.Remixer.ID, t.Remixer.Name),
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
		{ID: autoLoad(t), Type: itemAutoLoad},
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

// ! rekordbox searches every artist and album row, then titles and file names in the order the tracks were added, each
// ! only when its category is on. It keeps the first 1000 matching tracks, and lists each group by its ID read as a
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
	artists, albums := l.artistRows, l.albumRows
	l.mu.Unlock()
	items := []dbserver.Item{}
	if l.shows("ARTIST") {
		items = append(items, searchNames(artists, itemArtist, match)...)
	}
	if l.shows("ALBUM") {
		items = append(items, searchNames(albums, itemAlbum, match)...)
	}
	if l.shows("TRACK") {
		items = append(items, l.searchTracks(func(t masterdb.Track) bool { return match(t.Title) }, trackTitle)...)
	}
	if l.shows("FILE NAME") {
		items = append(items, l.searchTracks(func(t masterdb.Track) bool { return match(fileStem(t)) }, fileName)...)
	}
	return dbserver.Reply{Menu: items}, nil
}

func searchNames(names []masterdb.Named, typ uint32, match func(string) bool) []dbserver.Item {
	var items []dbserver.Item
	for _, n := range names {
		if match(n.Name) {
			items = append(items, namedRow(n, typ))
		}
	}
	slices.SortStableFunc(items, func(a, b dbserver.Item) int { return cmp.Compare(int32(a.ID), int32(b.ID)) })
	return items
}

func (l *Library) searchTracks(match func(masterdb.Track) bool, name func(masterdb.Track) string) []dbserver.Item {
	tracks := l.all(match)
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	tracks = tracks[:min(len(tracks), searchLimit)]
	slices.SortStableFunc(tracks, func(a, b masterdb.Track) int { return cmp.Compare(int32(a.ID), int32(b.ID)) })
	items := rows(tracks, 0, noPosition)
	for i, t := range tracks {
		items[i].Label = name(t)
	}
	return items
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

func convertedReply(replyType uint16, ext, tag string, convert func([]byte) ([]byte, error), missing uint32, extra ...uint32) dataFunc {
	return func(l *Library, req dbserver.Message) (dbserver.Reply, error) {
		tags, err := l.tags(req.Arg(1), ext, tag)
		if err != nil {
			return blobReply(req.Type, replyType, missing, nil, extra...), err
		}
		raw, ok := tags[tag]
		if !ok {
			return blobReply(req.Type, replyType, missing, nil, extra...), nil
		}
		blob, err := convert(raw)
		if err != nil {
			return blobReply(req.Type, replyType, missing, nil, extra...), err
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
		return blobReply(req.Type, replyCues, 1, nil, 0), nil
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
	bank = firstCues(bank, req.Arg(2))
	if len(bank) == 0 {
		return blobReply(req.Type, replyCues, 1, nil, 0), nil
	}
	return blobReply(req.Type, replyCues, 0, bankCueEntries(bank), uint32(len(bank))), nil
}
