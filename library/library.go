package library

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

type Source interface {
	All(table string) ([]masterdb.Named, error)
	AllCues(trackID uint32) ([]masterdb.Cue, error)
	Categories() ([]masterdb.Category, error)
	Colors() ([]masterdb.Color, error)
	Entries(playlistID uint32) ([]masterdb.Entry, error)
	Histories() ([]masterdb.History, error)
	HistoryEntries(historyID uint32) ([]masterdb.Entry, error)
	ImagePath(table string, id uint32) (string, error)
	Playlists() ([]masterdb.Playlist, error)
	Tracks() ([]masterdb.Track, error)
}

// ! A Stored source keeps its analysis files and artwork itself instead of under Share. Artwork takes a
// ! track or album ID and is empty when there is none.
type Stored interface {
	Analysis(trackID uint32, ext string) ([]byte, error)
	Artwork(id uint32) ([]byte, error)
}

// ! A Banker source has hot cue banks.
type Banker interface {
	BankCues(bankID uint32) ([]masterdb.BankCue, error)
	HotCueBanks() ([]masterdb.HotCueBank, error)
}

// ! A Matcher source knows which tracks were marked as mixing well with another.
type Matcher interface {
	Matches(trackID uint32) ([]uint32, error)
}

type Library struct {
	FS         fs.FS
	Generator  Generator
	Share      string
	Source     Source
	Trace      func(event string)
	Waveforms  Waveforms
	albumRows  []masterdb.Named
	artistRows []masterdb.Named
	cache      map[uint32]*generated
	categories []masterdb.Category
	colors     []masterdb.Color
	histories  []masterdb.History
	mu         sync.Mutex
	order      []masterdb.Track
	playlists  []masterdb.Playlist
	recent     []uint32
	tracks     map[uint32]masterdb.Track
}

func (l *Library) Load() error {
	tracks, err := l.Source.Tracks()
	if err != nil {
		return err
	}
	playlists, err := l.Source.Playlists()
	if err != nil {
		return err
	}
	categories, err := l.Source.Categories()
	if err != nil {
		return err
	}
	colors, err := l.Source.Colors()
	if err != nil {
		return err
	}
	histories, err := l.Source.Histories()
	if err != nil {
		return err
	}
	artists, err := l.Source.All("djmdArtist")
	if err != nil {
		return err
	}
	albums, err := l.Source.All("djmdAlbum")
	if err != nil {
		return err
	}
	byID := make(map[uint32]masterdb.Track, len(tracks))
	for _, t := range tracks {
		byID[t.ID] = t
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.albumRows, l.artistRows = albums, artists
	l.categories, l.colors, l.histories, l.order, l.playlists, l.tracks = categories, colors, histories, tracks, playlists, byID
	return nil
}

func (l *Library) Files() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	files := make([]string, 0, len(l.order))
	for _, t := range l.order {
		if filepath.IsAbs(t.FolderPath) {
			files = append(files, t.FolderPath)
		}
	}
	slices.Sort(files)
	return files
}

func (l *Library) readFile(name string) ([]byte, error) {
	if l.FS == nil {
		return os.ReadFile(name)
	}
	return fs.ReadFile(l.FS, strings.TrimPrefix(filepath.ToSlash(filepath.Clean(name)), "/"))
}

func (l *Library) Counts() (tracks, playlists int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.playlists {
		if p.Attribute != masterdb.AttributeFolder {
			playlists++
		}
	}
	return len(l.order), playlists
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

func (l *Library) all(keep func(masterdb.Track) bool) []masterdb.Track {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []masterdb.Track
	for _, t := range l.order {
		if keep == nil || keep(t) {
			out = append(out, t)
		}
	}
	return out
}

type rank struct {
	class int
	value rune
}

func collationKey(s string) []rank {
	out := make([]rank, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			out = append(out, rank{0, r - 'a' + 'A'})
		case r >= 'A' && r <= 'Z':
			out = append(out, rank{0, r})
		case r >= '0' && r <= '9':
			out = append(out, rank{1, r})
		case r < 0x80:
			out = append(out, rank{2, r})
		default:
			out = append(out, rank{3, r})
		}
	}
	return out
}

// ! rekordbox sorts names with ASCII letters first (ignoring case), then digits, then other
// ! ASCII such as spaces and punctuation, then everything else by code point; checked against
// ! its artist, album, title, file name and genre lists.
func compareNames(a, b string) int {
	return slices.CompareFunc(collationKey(a), collationKey(b), func(x, y rank) int {
		return cmp.Or(cmp.Compare(x.class, y.class), cmp.Compare(x.value, y.value))
	})
}

func searchKey(s string) string {
	return strings.ToUpper(s)
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func (l *Library) Handle(_ context.Context, req dbserver.Message) (dbserver.Reply, error) {
	if h, ok := menus[req.Type]; ok {
		return dbserver.Reply{Menu: h(l, req)}, nil
	}
	if h, ok := data[req.Type]; ok {
		return h(l, req)
	}
	return dbserver.Reply{}, nil
}
