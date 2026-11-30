package catalog

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/DEADBA5E/L1NK/provider"
	"github.com/cockroachdb/errors"
	mflac "github.com/mewkiz/flac"
)

const artworkTimeout = 30 * time.Second

type Sync struct {
	Analyzer Analyzer
	Match    string
	Name     string
	Provider provider.Provider
	Trace    func(string)
	Workers  int
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func Choose(ps []provider.Playlist, match string) (provider.Playlist, error) {
	if i := slices.IndexFunc(ps, func(p provider.Playlist) bool { return p.ID == match }); i >= 0 {
		return ps[i], nil
	}
	want := words(match)
	var found []provider.Playlist
	for _, p := range ps {
		have := words(p.Name)
		if len(want) > 0 && !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(have, w) }) {
			found = append(found, p)
		}
	}
	if len(found) == 0 {
		return provider.Playlist{}, errors.Newf("catalog: no playlist matches %q", match)
	}
	slices.SortStableFunc(found, func(a, b provider.Playlist) int {
		return cmp.Or(b.Created.Compare(a.Created), b.Updated.Compare(a.Updated), cmp.Compare(a.Name, b.Name))
	})
	return found[0], nil
}

func fileType(path string) int {
	return map[string]int{".aif": 12, ".aiff": 12, ".flac": 5, ".m4a": 4, ".mp3": 1, ".wav": 11}[strings.ToLower(filepath.Ext(path))]
}

func (c *Catalog) Sync(ctx context.Context, s Sync) (Playlist, error) {
	trace := s.Trace
	if trace == nil {
		trace = func(string) {}
	}
	ps, err := s.Provider.Playlists(ctx)
	if err != nil {
		return Playlist{}, err
	}
	remote, err := Choose(ps, s.Match)
	if err != nil {
		return Playlist{}, err
	}
	tracks, err := s.Provider.Tracks(ctx, remote.ID)
	if err != nil {
		return Playlist{}, err
	}
	trace(fmt.Sprintf("sync %s playlist %q: %d tracks", s.Name, remote.Name, len(tracks)))
	if _, err := provider.Within(c.Dir, s.Name); err != nil {
		return Playlist{}, errors.Wrap(err, "catalog: provider name")
	}
	for _, d := range []string{"audio", "anlz", "artwork"} {
		if err := os.MkdirAll(filepath.Join(c.Dir, d, s.Name), 0o755); err != nil {
			return Playlist{}, errors.Wrap(err, "catalog")
		}
	}
	seen := map[string]bool{}
	var unique []provider.Track
	for _, t := range tracks {
		if !seen[t.ID] {
			seen[t.ID] = true
			unique = append(unique, t)
		}
	}
	synced := map[string]uint32{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(s.Workers, 1))
	var failed int
	var failMu sync.Mutex
	for _, t := range unique {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			id, err := c.syncTrack(ctx, s, t)
			if err != nil {
				failMu.Lock()
				failed++
				failMu.Unlock()
				trace(fmt.Sprintf("sync %s track %s %q error %v", s.Name, t.ID, t.Title, err))
				return
			}
			failMu.Lock()
			synced[t.ID] = id
			failMu.Unlock()
			trace(fmt.Sprintf("sync %s track %s %q ok", s.Name, t.ID, t.Title))
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Playlist{}, err
	}
	var ids []uint32
	for _, t := range tracks {
		if id := synced[t.ID]; id != 0 {
			ids = append(ids, id)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.index.Playlists, func(p Playlist) bool { return p.Provider == s.Name && p.Remote == remote.ID })
	if i < 0 {
		c.index.Playlists = append(c.index.Playlists, Playlist{ID: hashID("playlist", s.Name, remote.ID, c.playlistTaken), Provider: s.Name, Remote: remote.ID})
		i = len(c.index.Playlists) - 1
	}
	p := &c.index.Playlists[i]
	p.Name, p.Synced, p.Tracks = remote.Name, time.Now().UTC(), ids
	if err := c.save(); err != nil {
		return Playlist{}, err
	}
	if failed > 0 {
		return *p, errors.Newf("catalog: %d of %d tracks of %q failed to sync", failed, len(unique), remote.Name)
	}
	return *p, nil
}

func (c *Catalog) syncTrack(ctx context.Context, s Sync, t provider.Track) (uint32, error) {
	if _, err := provider.Within(c.Dir, t.ID); err != nil {
		return 0, errors.Wrap(err, "catalog: track id")
	}
	c.mu.Lock()
	i, ok := c.track(s.Name, t.ID)
	var have Track
	if ok {
		have = c.index.Tracks[i]
	} else {
		have = Track{Added: time.Now().UTC(), ID: hashID("track", s.Name, t.ID, c.trackTaken), Provider: s.Name, Remote: t.ID}
		c.index.Tracks = append(c.index.Tracks, have)
	}
	c.mu.Unlock()
	next := have
	next.Album, next.Artist, next.ISRC, next.Label, next.Number, next.Title, next.Year = t.Album, t.Artist, t.ISRC, t.Label, t.Number, t.Title, t.Year
	if next.Length == 0 || !c.present(have) {
		next.Length = int(t.Duration / time.Second)
	}
	if !c.present(have) {
		if err := c.fetch(ctx, s, t, &next); err != nil {
			c.forget(have)
			return 0, err
		}
	}
	if next.Artwork == "" && t.Artwork != "" {
		if err := c.artwork(ctx, s.Name, t, &next); err != nil {
			s.traceOr(fmt.Sprintf("sync %s track %s artwork error %v", s.Name, t.ID, err))
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if i, ok := c.track(s.Name, t.ID); ok {
		c.index.Tracks[i] = next
	}
	return next.ID, c.save()
}

func (s Sync) traceOr(e string) {
	if s.Trace != nil {
		s.Trace(e)
	}
}

func (c *Catalog) forget(t Track) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.Audio != "" {
		return
	}
	c.index.Tracks = slices.DeleteFunc(c.index.Tracks, func(x Track) bool { return x.ID == t.ID })
}

func (c *Catalog) abs(rel string) string {
	return filepath.Join(c.Dir, filepath.FromSlash(rel))
}

func (c *Catalog) present(t Track) bool {
	if t.Audio == "" || t.Analysis == "" {
		return false
	}
	for _, p := range []string{c.abs(t.Audio), c.abs(t.Analysis)} {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return true
}

func (c *Catalog) fetch(ctx context.Context, s Sync, t provider.Track, out *Track) error {
	folder := strconv.FormatUint(uint64(out.ID), 10)
	dir := filepath.Join(c.Dir, "audio", s.Name, folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return errors.Wrap(err, "catalog")
	}
	file, err := s.Provider.Fetch(ctx, t.ID, dir)
	if err != nil {
		return err
	}
	path, err := provider.Within(dir, file)
	if err != nil {
		return err
	}
	a, err := s.Analyzer.Analyze(ctx, path)
	if err != nil {
		return err
	}
	rel := "/anlz/" + s.Name + "/" + folder + "/ANLZ0000.DAT"
	if err := writeANLZ(c.abs(rel), a.Tags); err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil {
		return errors.Wrap(err, "catalog")
	}
	out.Analysis, out.Audio, out.BPM, out.Cues, out.FileSize, out.FileType, out.Key = rel, "/audio/"+s.Name+"/"+folder+"/"+filepath.Base(path), a.BPM, a.Cues, st.Size(), fileType(path), a.Key
	if out.FileType == 5 {
		if f, err := mflac.ParseFile(path); err == nil {
			info := f.Info
			out.SampleRate = int(info.SampleRate)
			out.BitRate = int(info.SampleRate) * int(info.BitsPerSample) * int(info.NChannels) / 1000
			if info.SampleRate > 0 {
				out.Length = int(info.NSamples / uint64(info.SampleRate))
			}
			_ = f.Close()
		}
	}
	return nil
}

func (c *Catalog) artwork(ctx context.Context, provider string, t provider.Track, out *Track) error {
	ctx, cancel := context.WithTimeout(ctx, artworkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.Artwork, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.Newf("artwork: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	rel := "/artwork/" + provider + "/" + strconv.FormatUint(uint64(out.ID), 10) + ".jpg"
	for _, p := range []string{c.abs(rel), strings.TrimSuffix(c.abs(rel), ".jpg") + "_m.jpg"} {
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	out.Artwork = rel
	return nil
}
