package feed

import (
	"cmp"
	"context"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/DEADBA5E/L1NK/nfs"
	"github.com/cockroachdb/errors"
	"github.com/tommyo123/mtag"
)

const (
	cachedTracks   = 1024
	itemAlbum      = 0x02
	itemArtist     = 0x07
	itemDuration   = 0x0b
	itemGenre      = 0x06
	itemKey        = 0x0f
	itemPath       = 0x00
	itemTempo      = 0x0d
	itemTitle      = 0x04
	maxTagImage    = 8 << 20
	mediumArtwork  = "_m"
	menuArtwork    = 8
	menuData       = 2
	playerPortmap  = 111
	rekordboxPort  = nfs.PortmapPort
	trackTypeAudio = 1
)

type Media struct {
	Addr netip.Addr
	Slot byte
}

type Mounter func(ctx context.Context, m Media) (fs.FS, io.Closer, error)

type Resolver struct {
	Art       *Art
	Device    byte
	Mount     Mounter
	QueryPort int
	Timeout   time.Duration
	Trace     func(string)
	Waveforms *Art
	exports   map[Media]*loading
	mounts    map[Media]mount
	mu        sync.Mutex
	stamps    map[Media]stamp
	tracks    map[Key]Track
}

type mount struct {
	closer io.Closer
	fsys   fs.FS
}

func NFSMount(ctx context.Context, m Media) (fs.FS, io.Closer, error) {
	port, dir := uint16(playerPortmap), map[byte]string{SlotSD: "/B/", SlotUSB: "/C/"}[m.Slot]
	if m.Slot == SlotRekordbox {
		port, dir = rekordboxPort, "/"
	}
	if dir == "" {
		return nil, nil, errors.Newf("feed: slot %d has no NFS export", m.Slot)
	}
	server := netip.AddrPortFrom(m.Addr, port)
	local, err := localAddr(ctx, server)
	if err != nil {
		return nil, nil, err
	}
	c, err := nfs.Dial(local, server, dir)
	if err != nil {
		return nil, nil, err
	}
	return c, c, nil
}

func localAddr(ctx context.Context, to netip.AddrPort) (netip.Addr, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp4", to.String())
	if err != nil {
		return netip.Addr{}, errors.Wrap(err, "feed: route")
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap(), nil
}

func (r *Resolver) trace(event string) {
	if r.Trace != nil {
		r.Trace(event)
	}
}

func (r *Resolver) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var err error
	for m, mt := range r.mounts {
		if mt.closer != nil {
			err = errors.CombineErrors(err, mt.closer.Close())
		}
		delete(r.mounts, m)
	}
	clear(r.exports)
	return err
}

func (r *Resolver) Resolve(ctx context.Context, k Key, addr netip.Addr) (Track, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(r.Timeout, 10*time.Second))
	defer cancel()
	media := Media{Addr: addr, Slot: k.Slot}
	var fsys fs.FS
	exportErr := errors.Newf("feed: slot %d has no export", k.Slot)
	if k.Slot == SlotSD || k.Slot == SlotUSB {
		fsys, exportErr = r.media(ctx, media, k.Source)
	}
	r.mu.Lock()
	t, ok := r.tracks[k]
	r.mu.Unlock()
	if ok {
		return t, nil
	}
	exported := fsys != nil && exportErr == nil
	if exported {
		if src, ready := r.loaded(media).ready(); ready {
			t, _ = find(src, k.Track)
		}
	}
	var blob []byte
	if t.Via == "" {
		var err error
		if t, blob, err = r.fromDBServer(addr, k); err != nil && exported {
			t, exportErr = r.export(media).track(ctx, k.Track)
		}
		if t.Via == "" {
			return Track{}, errors.Wrapf(err, "export: %v; dbserver", exportErr)
		}
	}
	r.artwork(ctx, media, fsys, &t, k, blob)
	if t.analysis != "" {
		if a, err := exportAnalysis(fsys, t.analysis); err != nil {
			r.trace("analysis of " + k.String() + ": " + err.Error())
			t.partial = true
		} else {
			r.analyzed(&t, a)
		}
	}
	if !t.partial {
		r.keepTrack(k, t)
	}
	r.trace("resolved " + k.String() + " via " + t.Via + ": " + t.Artist + " - " + t.Title + " art " + cmp.Or(t.ArtFrom, "none") + ", " + strconv.Itoa(len(t.Cues)) + " cues")
	if exported {
		r.export(media)
	}
	return t, nil
}

func (r *Resolver) keepTrack(k Key, t Track) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tracks == nil || len(r.tracks) >= cachedTracks {
		r.tracks = map[Key]Track{}
	}
	r.tracks[k] = t
}

func (r *Resolver) media(ctx context.Context, m Media, source byte) (fs.FS, error) {
	fsys, err := r.mounted(ctx, m)
	if err != nil {
		return nil, err
	}
	st, err := exportStamp(fsys)
	if err != nil {
		r.unmount(m)
		if fsys, err = r.mounted(ctx, m); err != nil {
			return nil, err
		}
		st, err = exportStamp(fsys)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, seen := r.stamps[m]; err != nil || seen && old != st {
		maps.DeleteFunc(r.tracks, func(k Key, _ Track) bool { return k.Source == source && k.Slot == m.Slot })
	}
	if l := r.exports[m]; l != nil {
		if _, ready := l.ready(); err != nil || ready && l.stamp != st {
			delete(r.exports, m)
		}
	}
	if r.stamps == nil {
		r.stamps = map[Media]stamp{}
	}
	r.stamps[m] = st
	return fsys, err
}

type stamp struct {
	mod  time.Time
	size int64
}

func exportStamp(fsys fs.FS) (stamp, error) {
	info, err := export.Stat(fsys)
	if err != nil {
		return stamp{}, err
	}
	return stamp{mod: info.ModTime(), size: info.Size()}, nil
}

func (r *Resolver) unmount(m Media) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if mt, ok := r.mounts[m]; ok {
		if mt.closer != nil {
			_ = mt.closer.Close()
		}
		delete(r.mounts, m)
	}
}

func (r *Resolver) loaded(m Media) *loading {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exports[m]
}

func (r *Resolver) Warm(ctx context.Context, m Media) error {
	l := r.export(m)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.done:
		return l.err
	}
}

type loading struct {
	at    time.Time
	done  chan struct{}
	err   error
	src   *export.Source
	stamp stamp
}

func (l *loading) ready() (*export.Source, bool) {
	if l == nil {
		return nil, false
	}
	select {
	case <-l.done:
		return l.src, l.err == nil
	default:
		return nil, false
	}
}

func (l *loading) current() bool {
	select {
	case <-l.done:
		return l.err == nil || time.Since(l.at) < RetryAfter
	default:
		return true
	}
}

func (l *loading) track(ctx context.Context, id uint32) (Track, error) {
	select {
	case <-ctx.Done():
		return Track{}, errors.Wrap(ctx.Err(), "feed: export still loading")
	case <-l.done:
	}
	if l.err != nil {
		return Track{}, l.err
	}
	t, ok := find(l.src, id)
	if !ok {
		return Track{}, errors.Newf("feed: track %d is not in the export", id)
	}
	return t, nil
}

func (r *Resolver) export(m Media) *loading {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := r.exports[m]; l != nil && l.current() {
		return l
	}
	if r.exports == nil {
		r.exports = map[Media]*loading{}
	}
	l := &loading{done: make(chan struct{})}
	r.exports[m] = l
	go func() {
		start := time.Now()
		src, st, err := r.load(m)
		l.at, l.src, l.stamp, l.err = time.Now(), src, st, err
		close(l.done)
		if err != nil {
			r.trace("export from " + m.Addr.String() + " slot " + strconv.Itoa(int(m.Slot)) + ": " + err.Error())
			return
		}
		tracks, _ := src.Tracks()
		r.trace("read export of " + strconv.Itoa(len(tracks)) + " tracks from " + m.Addr.String() + " slot " + strconv.Itoa(int(m.Slot)) + " in " + time.Since(start).Round(time.Millisecond).String())
	}()
	return l
}

func (r *Resolver) load(m Media) (*export.Source, stamp, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fsys, closer, err := r.mounter()(ctx, m)
	if err != nil {
		return nil, stamp{}, err
	}
	if closer != nil {
		defer closer.Close()
	}
	st, err := exportStamp(fsys)
	if err != nil {
		return nil, stamp{}, err
	}
	src, err := export.OpenFS(fsys, "/")
	return src, st, err
}

func (r *Resolver) mounter() Mounter {
	if r.Mount == nil {
		return NFSMount
	}
	return r.Mount
}

func find(src *export.Source, id uint32) (Track, bool) {
	tracks, _ := src.Tracks()
	i, ok := slices.BinarySearchFunc(tracks, id, func(t masterdb.Track, id uint32) int { return cmp.Compare(t.ID, id) })
	if !ok {
		return Track{}, false
	}
	t := tracks[i]
	return Track{
		Album: t.Album.Name, Artist: t.Artist.Name, BPM: float64(t.BPM) / 100, Duration: t.Length, File: t.FolderPath,
		Genre: t.Genre.Name, Key: t.Key.Name, Title: t.Title, Via: "export", analysis: t.AnalysisDataPath, image: t.ImagePath,
	}, true
}

func (r *Resolver) mounted(ctx context.Context, m Media) (fs.FS, error) {
	r.mu.Lock()
	mt, ok := r.mounts[m]
	r.mu.Unlock()
	if ok {
		return mt.fsys, nil
	}
	fsys, closer, err := r.mounter()(ctx, m)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mounts == nil {
		r.mounts = map[Media]mount{}
	}
	if old, ok := r.mounts[m]; ok {
		if closer != nil {
			_ = closer.Close()
		}
		return old.fsys, nil
	}
	r.mounts[m] = mount{closer: closer, fsys: fsys}
	return fsys, nil
}

func (r *Resolver) fromDBServer(addr netip.Addr, k Key) (Track, []byte, error) {
	device := cmp.Or(r.Device, k.Source)
	c, err := dbserver.DialQuery(addr.String(), cmp.Or(r.QueryPort, dbserver.PortQueryPort), device, cmp.Or(r.Timeout, 5*time.Second))
	if err != nil {
		return Track{}, nil, err
	}
	defer c.Close()
	rmst := dbserver.Rmst(device, menuData, k.Slot, trackTypeAudio)
	items, err := c.Menu(dbserver.TypeMetadata, rmst, k.Track)
	if err != nil {
		return Track{}, nil, errors.Wrap(err, "feed: metadata")
	}
	t := Track{Via: "dbserver"}
	for _, it := range items {
		if len(it.Args) < 9 {
			continue
		}
		label := it.Args[3].String
		switch it.Arg(6) {
		case itemTitle:
			t.Title, t.artwork = label, it.Arg(8)
		case itemArtist:
			t.Artist = label
		case itemAlbum:
			t.Album = label
		case itemGenre:
			t.Genre = label
		case itemKey:
			t.Key = label
		case itemDuration:
			t.Duration = int(it.Arg(1))
		case itemTempo:
			t.BPM = float64(it.Arg(1)) / 100
		}
	}
	if t.Title == "" {
		return Track{}, nil, errors.Newf("feed: no metadata for %s", k)
	}
	if info, err := c.Menu(dbserver.TypeTrackInfo, rmst, k.Track); err == nil {
		for _, it := range info {
			if len(it.Args) > 6 && it.Arg(6) == itemPath && strings.HasPrefix(it.Args[3].String, "/") {
				t.File = it.Args[3].String
			}
		}
	}
	var blob []byte
	if t.artwork != 0 {
		if msgs, err := c.Request(dbserver.TypeArtwork, dbserver.Number(dbserver.Rmst(device, menuArtwork, k.Slot, trackTypeAudio)), dbserver.Number(t.artwork)); err == nil {
			for _, m := range msgs {
				if m.Type == dbserver.TypeArtworkReply && len(m.Args) > 3 && len(m.Args[3].Blob) > 0 {
					blob = m.Args[3].Blob
				}
			}
		}
	}
	a, err := dbAnalysis(c, device, k)
	if err != nil {
		r.trace("analysis of " + k.String() + ": " + err.Error())
		t.partial = true
	}
	r.analyzed(&t, a)
	return t, blob, nil
}

func (r *Resolver) analyzed(t *Track, a analysis) {
	t.Cues, t.grid = a.cues, a.grid
	if len(a.waveform) > 0 && r.Waveforms != nil {
		t.Waveform = r.Waveforms.Put(Image{Data: a.waveform, Type: waveformType})
	}
}

func (r *Resolver) keep(t *Track, b []byte, from string) bool {
	img, ok := Decode(b)
	if !ok || r.Art == nil {
		return false
	}
	t.Art, t.ArtFrom = r.Art.Put(img), from
	return true
}

func (r *Resolver) artwork(ctx context.Context, m Media, fsys fs.FS, t *Track, k Key, blob []byte) {
	if t.File != "" {
		files := fsys
		if files == nil {
			var err error
			if files, err = r.mounted(ctx, m); err != nil {
				r.trace("tag artwork for " + k.String() + ": " + err.Error())
			}
		}
		if files != nil {
			b, err := TagArtwork(files, t.File)
			if err == nil && r.keep(t, b, "tag") {
				return
			}
			if err != nil {
				r.trace("tag artwork for " + k.String() + ": " + err.Error())
			}
		}
	}
	if fsys != nil && t.image != "" {
		ext := path.Ext(t.image)
		for _, name := range []string{strings.TrimSuffix(t.image, ext) + mediumArtwork + ext, t.image} {
			if b, err := fs.ReadFile(fsys, strings.TrimPrefix(path.Clean(name), "/")); err == nil && r.keep(t, b, path.Base(name)) {
				return
			}
		}
	}
	if blob != nil {
		r.keep(t, blob, "dbserver")
	}
}

func TagArtwork(fsys fs.FS, name string) (art []byte, err error) {
	f, err := fsys.Open(strings.TrimPrefix(path.Clean(name), "/"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ra, ok := f.(io.ReaderAt)
	if !ok {
		return nil, errors.Newf("feed: %s cannot be read at an offset", name)
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return tagArtwork(ra, info.Size())
}

func tagArtwork(src io.ReaderAt, size int64) (art []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			art, err = nil, errors.Newf("feed: tag parser panic: %v", p)
		}
	}()
	m, err := mtag.OpenSource(src, size, mtag.WithReadOnly(), mtag.WithSkipAttachments())
	if err != nil {
		return nil, errors.Wrap(err, "feed: read tags")
	}
	defer m.Close()
	var best Image
	var front bool
	for _, p := range m.Images() {
		if len(p.Data) == 0 || len(p.Data) > maxTagImage {
			continue
		}
		img, ok := Decode(p.Data)
		if !ok {
			continue
		}
		isFront := p.Type == mtag.PictureCoverFront
		if best.Data == nil || isFront && !front || isFront == front && img.Width*img.Height > best.Width*best.Height {
			best, front = img, isFront
		}
	}
	if best.Data == nil {
		return nil, errors.New("feed: no embedded jpeg or png")
	}
	return best.Data, nil
}
