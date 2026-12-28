package feed_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DEADBA5E/CDB/cdbtest"
	"github.com/DEADBA5E/CDB/onelib"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/feed"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/nfs"
)

const getIt = "Contents/mobygratis/catalog/get-it.mp3"

var loopback = netip.MustParseAddr("127.0.0.1")

func pngImage(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func apic(kind byte, img []byte) []byte {
	body := append([]byte{0}, "image/png\x00"...)
	body = append(body, kind, 0)
	body = append(body, img...)
	frame := append([]byte("APIC"), binary.BigEndian.AppendUint32(nil, uint32(len(body)))...)
	return append(append(frame, 0, 0), body...)
}

func tagged(frames ...[]byte) []byte {
	body := bytes.Join(frames, nil)
	b := append([]byte("ID3\x03\x00\x00"), syncsafe(len(body))...)
	b = append(b, body...)
	frame := []byte{0xff, 0xfb, 0x90, 0x64}
	for range 8 {
		b = append(b, frame...)
		b = append(b, make([]byte, 413)...)
	}
	return b
}

func exportFS(t *testing.T) fstest.MapFS {
	t.Helper()
	f, err := os.Open("../export/testdata/export.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	m := fstest.MapFS{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return m
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		m[strings.TrimSuffix(h.Name, "/")] = &fstest.MapFile{Data: b}
	}
}

func mountFS(fsys fs.FS, mounts *int) feed.Mounter {
	return func(context.Context, feed.Media) (fs.FS, io.Closer, error) {
		*mounts++
		return fsys, nil, nil
	}
}

func TestResolver(t *testing.T) {
	cover := pngImage(t, 1000, 1000)
	back := pngImage(t, 1400, 1400)
	medium := exportFS(t)["PIONEER/Artwork/00001/a1_m.jpg"].Data
	base := exportFS(t)["PIONEER/Artwork/00001/a1.jpg"].Data
	port := serveLibrary(t)
	t.Run("Export", func(t *testing.T) {
		for _, tc := range []struct {
			change   func(fstest.MapFS)
			from     string
			name     string
			track    uint32
			want     []byte
			wantErr  bool
			wantName string
		}{
			{change: func(m fstest.MapFS) { m[getIt] = &fstest.MapFile{Data: tagged(apic(4, back), apic(3, cover))} }, from: "tag",
				name: "tag", track: 1, want: cover, wantName: "get it"},
			{from: "a1_m.jpg", name: "medium", track: 1, want: medium, wantName: "get it"},
			{change: func(m fstest.MapFS) { m[getIt] = &fstest.MapFile{Data: tagged()} }, from: "a1_m.jpg",
				name: "untagged", track: 1, want: medium, wantName: "get it"},
			{change: func(m fstest.MapFS) { delete(m, "PIONEER/Artwork/00001/a1_m.jpg") }, from: "a1.jpg",
				name: "base", track: 1, want: base, wantName: "get it"},
			{name: "no-art", track: 2, wantName: "new key"},
			{name: "missing", track: 99, wantErr: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fsys := exportFS(t)
				if tc.change != nil {
					tc.change(fsys)
				}
				var mounts int
				art := &feed.Art{}
				r := &feed.Resolver{Art: art, Mount: mountFS(fsys, &mounts), QueryPort: port}
				if err := r.Warm(context.Background(), feed.Media{Addr: loopback, Slot: feed.SlotSD}); err != nil {
					t.Fatal(err)
				}
				got, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotSD, Source: 2, Track: tc.track}, loopback)
				if (err != nil) != tc.wantErr {
					t.Fatalf("resolve: %v", err)
				}
				if tc.wantErr {
					if _, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotSD, Source: 2, Track: tc.track}, loopback); err == nil || mounts != 2 {
						t.Fatalf("missing track again: %v after %d mounts", err, mounts)
					}
					return
				}
				if got.Title != tc.wantName || got.Artist != "mobygratis" || got.Via != "export" || got.File != "/"+strings.ReplaceAll(getIt, "get-it", strings.ReplaceAll(tc.wantName, " ", "-")) {
					t.Fatalf("track %+v", got)
				}
				if got.ArtFrom != tc.from {
					t.Fatalf("art from %q, want %q", got.ArtFrom, tc.from)
				}
				if tc.want != nil {
					img, ok := art.Get(got.Art)
					if !ok || !bytes.Equal(img.Data, tc.want) || got.Art != feed.Hash(tc.want) {
						t.Fatalf("art %q %v", got.Art, ok)
					}
				}
				again, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotSD, Source: 2, Track: tc.track}, loopback)
				if err != nil || !reflect.DeepEqual(again, got) || mounts != 2 {
					t.Fatalf("cached %+v %v after %d mounts", again, err, mounts)
				}
			})
		}
	})
	t.Run("DBServer", func(t *testing.T) {
		for _, tc := range []struct {
			change func(fstest.MapFS)
			from   string
			mount  bool
			name   string
			want   []byte
		}{
			{from: "dbserver", name: "blob", want: medium},
			{change: func(m fstest.MapFS) { m[getIt] = &fstest.MapFile{Data: tagged(apic(3, cover))} }, from: "tag", mount: true, name: "tag", want: cover},
		} {
			t.Run(tc.name, func(t *testing.T) {
				files := exportFS(t)
				if tc.change != nil {
					tc.change(files)
				}
				var mounts int
				mount := mountFS(files, &mounts)
				if !tc.mount {
					mount = func(context.Context, feed.Media) (fs.FS, io.Closer, error) { return nil, nil, fs.ErrNotExist }
				}
				art := &feed.Art{}
				r := &feed.Resolver{Art: art, Mount: mount, QueryPort: port}
				got, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotRekordbox, Source: 0x11, Track: 1}, loopback)
				if err != nil {
					t.Fatal(err)
				}
				if got.Title != "get it" || got.Artist != "mobygratis" || got.Album != "catalog" || got.Via != "dbserver" || got.BPM != 100 || got.Duration != 286 || got.File != "/"+getIt {
					t.Fatalf("track %+v", got)
				}
				if got.ArtFrom != tc.from {
					t.Fatalf("art from %q, want %q", got.ArtFrom, tc.from)
				}
				if img, ok := art.Get(got.Art); tc.from == "tag" && (!ok || !bytes.Equal(img.Data, tc.want)) {
					t.Fatalf("art %q", got.Art)
				}
			})
		}
	})
	t.Run("Media", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			test func(t *testing.T)
		}{
			{name: "dbserver-until-export-loads", test: func(t *testing.T) {
				files := exportFS(t)
				files[getIt] = &fstest.MapFile{Data: tagged(apic(3, cover))}
				fsys := &slowFS{FS: files, release: make(chan struct{})}
				var mounts int
				r := &feed.Resolver{Art: &feed.Art{}, Mount: mountFS(fsys, &mounts), QueryPort: port}
				got, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotSD, Source: 2, Track: 1}, loopback)
				if err != nil || got.Via != "dbserver" || got.Title != "get it" || got.ArtFrom != "tag" {
					t.Fatalf("track %+v %v", got, err)
				}
				close(fsys.release)
				if err := r.Warm(context.Background(), feed.Media{Addr: loopback, Slot: feed.SlotSD}); err != nil {
					t.Fatal(err)
				}
				got, err = r.Resolve(context.Background(), feed.Key{Slot: feed.SlotSD, Source: 2, Track: 2}, loopback)
				if err != nil || got.Via != "export" || got.Title != "new key" || mounts != 2 {
					t.Fatalf("track %+v after %d mounts", got, mounts)
				}
			}},
			{name: "OneLibrary-only", test: func(t *testing.T) {
				music, drive := t.TempDir(), t.TempDir()
				db, err := cdbtest.Shared(t.Context(), music)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if err := cdbtest.Drive(t.Context(), db, music, drive, onelib.LibraryPath); err != nil {
					t.Fatal(err)
				}
				src, err := export.Open(drive)
				if err != nil {
					t.Fatal(err)
				}
				tracks, _ := src.Tracks()
				var mounts int
				r := &feed.Resolver{Mount: mountFS(os.DirFS(drive), &mounts), QueryPort: port}
				if err := r.Warm(t.Context(), feed.Media{Addr: loopback, Slot: feed.SlotUSB}); err != nil {
					t.Fatal(err)
				}
				got, err := r.Resolve(t.Context(), feed.Key{Slot: feed.SlotUSB, Source: 2, Track: tracks[0].ID}, loopback)
				if err != nil || got.Via != "export" || got.Title != tracks[0].Title {
					t.Fatalf("track %+v %v", got, err)
				}
			}},
			{name: "swapped-media", test: func(t *testing.T) {
				fsys := exportFS(t)
				fsys[getIt] = &fstest.MapFile{Data: tagged(apic(3, cover))}
				var mounts int
				r := &feed.Resolver{Art: &feed.Art{}, Mount: mountFS(fsys, &mounts), QueryPort: port}
				media := feed.Media{Addr: loopback, Slot: feed.SlotSD}
				key := feed.Key{Slot: feed.SlotSD, Source: 2, Track: 1}
				if err := r.Warm(context.Background(), media); err != nil {
					t.Fatal(err)
				}
				if got, err := r.Resolve(context.Background(), key, loopback); err != nil || got.Via != "export" || got.Art != feed.Hash(cover) {
					t.Fatalf("track %+v %v", got, err)
				}
				fsys[export.Database].ModTime = time.Unix(1, 0)
				fsys[getIt] = &fstest.MapFile{Data: tagged(apic(3, back))}
				got, err := r.Resolve(context.Background(), key, loopback)
				if err != nil || got.Via != "dbserver" || got.Art != feed.Hash(back) {
					t.Fatalf("track %+v %v after the media changed", got, err)
				}
				if err := r.Warm(context.Background(), media); err != nil {
					t.Fatal(err)
				}
				if got, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotSD, Source: 2, Track: 2}, loopback); err != nil || got.Via != "export" {
					t.Fatalf("track %+v %v from the reloaded export", got, err)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
	t.Run("Cues", func(t *testing.T) {
		want := []feed.Cue{
			{Beat: 1, Name: "Intro", Time: 60},
			{Beat: 2, Color: "#ff0000", Hot: "A", Name: "Drop", Time: 500},
			{Beat: 3, Color: "#ff0000", End: 1500, Hot: "E", Time: 1000},
		}
		files := exportFS(t)
		analyzed(t, files, 1, []uint32{50, 550, 1050, 1550}, want)
		var mounts int
		mount := mountFS(files, &mounts)
		none := func(context.Context, feed.Media) (fs.FS, io.Closer, error) { return nil, nil, fs.ErrNotExist }
		for _, tc := range []struct {
			mount feed.Mounter
			name  string
			slot  byte
			via   string
		}{
			{mount: mount, name: "export", slot: feed.SlotUSB, via: "export"},
			{mount: none, name: "dbserver", slot: feed.SlotRekordbox, via: "dbserver"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := &feed.Resolver{Mount: tc.mount, QueryPort: serveFiles(t, files), Waveforms: &feed.Art{}}
				if tc.via == "export" {
					if err := r.Warm(t.Context(), feed.Media{Addr: loopback, Slot: tc.slot}); err != nil {
						t.Fatal(err)
					}
				}
				got, err := r.Resolve(t.Context(), feed.Key{Slot: tc.slot, Source: 2, Track: 1}, loopback)
				if err != nil || got.Via != tc.via || !reflect.DeepEqual(got.Cues, want) {
					t.Fatalf("cues %+v via %s %v, want %+v", got.Cues, got.Via, err, want)
				}
				if w, ok := r.Waveforms.Get(got.Waveform); !ok || !bytes.Equal(w.Data, []byte{10, 20, 30, 40, 50, 127}) {
					t.Fatalf("waveform %q is %v", got.Waveform, w.Data)
				}
				s := &feed.Store{Lookup: r}
				st := playing(1, 1)
				st.Slot, st.Source, st.Beat = tc.slot, 2, 3
				s.Device(l1nk.Device{Address: loopback, Number: 2})
				eventually(t, func() bool {
					s.Status(st)
					return s.Snapshot().Decks[0].Position == 1050
				})
			})
		}
	})
	t.Run("CuesLater", func(t *testing.T) {
		if testing.Short() {
			t.Skip("waits for the analysis to time out")
		}
		files := exportFS(t)
		analyzed(t, files, 1, []uint32{50, 550}, []feed.Cue{{Hot: "A", Time: 500}})
		none := func(context.Context, feed.Media) (fs.FS, io.Closer, error) { return nil, nil, fs.ErrNotExist }
		h := &flaky{Handler: fileLibrary(t, files)}
		h.fails.Store(1)
		r := &feed.Resolver{Mount: none, QueryPort: serveHandler(t, h)}
		for _, want := range []int{0, 1} {
			got, err := r.Resolve(t.Context(), feed.Key{Slot: feed.SlotRekordbox, Source: 2, Track: 1}, loopback)
			if err != nil || got.Title == "" || len(got.Cues) != want {
				t.Fatalf("%q with cues %+v %v, want %d", got.Title, got.Cues, err, want)
			}
		}
	})
	t.Run("AnalysisUnreadable", func(t *testing.T) {
		files := exportFS(t)
		analyzed(t, files, 1, []uint32{50, 550}, []feed.Cue{{Hot: "A", Time: 500}})
		var mounts int
		fsys := &unreadableFS{FS: files}
		fsys.fails.Store(2)
		r := &feed.Resolver{Mount: mountFS(fsys, &mounts)}
		if err := r.Warm(t.Context(), feed.Media{Addr: loopback, Slot: feed.SlotUSB}); err != nil {
			t.Fatal(err)
		}
		c := &clock{now: time.Unix(1000, 0)}
		s := &feed.Store{Clock: c.Now, Lookup: r}
		s.Device(l1nk.Device{Address: loopback, Number: 2})
		cues := func(want int) func() bool {
			return func() bool {
				s.Status(playing(2, 1))
				d, ok := s.Focus()
				return ok && d.Track != nil && len(d.Track.Cues) == want
			}
		}
		eventually(t, cues(0))
		eventually(t, func() bool {
			second := playing(3, 1)
			second.Source = 2
			s.Status(second)
			decks := s.Snapshot().Decks
			return len(decks) == 2 && decks[1].Track != nil
		})
		c.Add(feed.RetryAfter)
		eventually(t, cues(1))
	})
	t.Run("NFS", func(t *testing.T) {
		fsys := exportFS(t)
		fsys[getIt] = &fstest.MapFile{Data: tagged(apic(3, cover))}
		server := &nfs.Server{Addrs: []netip.Addr{loopback}, FS: fsys, Files: []string{"/" + getIt, "/" + export.Database}}
		if err := server.Listen(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- server.Serve(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
		r := &feed.Resolver{Art: &feed.Art{}, Mount: func(_ context.Context, m feed.Media) (fs.FS, io.Closer, error) {
			c, err := nfs.Dial(loopback, netip.AddrPortFrom(m.Addr, uint16(server.PortmapPort)), "/")
			return c, c, err
		}}
		t.Cleanup(func() { _ = r.Close() })
		if err := r.Warm(context.Background(), feed.Media{Addr: loopback, Slot: feed.SlotUSB}); err != nil {
			t.Fatal(err)
		}
		got, err := r.Resolve(context.Background(), feed.Key{Slot: feed.SlotUSB, Source: 1, Track: 1}, loopback)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "get it" || got.Via != "export" || got.ArtFrom != "tag" || got.Art != feed.Hash(cover) {
			t.Fatalf("track %+v", got)
		}
	})
}

func analyzed(t *testing.T, files fstest.MapFS, track uint32, grid []uint32, cues []feed.Cue) {
	t.Helper()
	be := binary.BigEndian
	section := func(name string, header, body []byte) []byte {
		b := be.AppendUint32([]byte(name), uint32(12+len(header)))
		b = be.AppendUint32(b, uint32(12+len(header)+len(body)))
		return append(append(b, header...), body...)
	}
	var beats []byte
	for i, at := range grid {
		beats = be.AppendUint32(be.AppendUint16(be.AppendUint16(beats, uint16(i%4+1)), 12000), at)
	}
	pqtz := section("PQTZ", be.AppendUint32(make([]byte, 8), uint32(len(grid))), beats)
	var entries []byte
	for _, c := range cues {
		e := make([]byte, 32)
		e[4] = 1
		if c.Hot != "" {
			be.PutUint32(e, uint32(c.Hot[0]-'A'+1))
		}
		be.PutUint32(e[8:], uint32(c.Time))
		be.PutUint32(e[12:], 0xffffffff)
		if c.End != 0 {
			e[4] = 2
			be.PutUint32(e[12:], uint32(c.End))
		}
		name := make([]byte, 0, 2*len(c.Name)+2)
		for _, r := range c.Name + "\x00" {
			name = be.AppendUint16(name, uint16(r))
		}
		be.PutUint32(e[28:], uint32(len(name)))
		e = append(e, name...)
		if c.Color != "" {
			e = append(e, 42, 0xff, 0, 0)
		} else {
			e = append(e, 0, 0, 0, 0)
		}
		entries = append(entries, section("PCP2", nil, e)...)
	}
	pco2 := section("PCO2", make([]byte, 8), entries)
	src, err := export.OpenFS(files, "/")
	if err != nil {
		t.Fatal(err)
	}
	tracks, _ := src.Tracks()
	for _, tr := range tracks {
		if tr.ID == track {
			base := strings.TrimPrefix(strings.TrimSuffix(tr.AnalysisDataPath, ".DAT"), "/")
			files[base+".DAT"] = &fstest.MapFile{Data: section("PMAI", nil, pqtz)}
			files[base+".EXT"] = &fstest.MapFile{Data: section("PMAI", nil, append(pco2, section("PWV4", make([]byte, 12), []byte{1, 2, 3, 10, 20, 30, 4, 5, 6, 40, 50, 200})...))}
		}
	}
}

func serveLibrary(t *testing.T) int { return serveFiles(t, exportFS(t)) }

// ! A flaky handler leaves the first requests for cues unanswered.
type flaky struct {
	dbserver.Handler
	fails atomic.Int32
}

func (f *flaky) Handle(ctx context.Context, req dbserver.Message) (dbserver.Reply, error) {
	if req.Type == dbserver.TypeCuesNXS2 && f.fails.Add(-1) >= 0 {
		<-ctx.Done()
		return dbserver.Reply{}, ctx.Err()
	}
	return f.Handler.Handle(ctx, req)
}

func serveFiles(t *testing.T, fsys fstest.MapFS) int {
	t.Helper()
	return serveHandler(t, fileLibrary(t, fsys))
}

func fileLibrary(t *testing.T, fsys fstest.MapFS) *library.Library {
	t.Helper()
	src, err := export.OpenFS(fsys, "/")
	if err != nil {
		t.Fatal(err)
	}
	lib := &library.Library{FS: fsys, Share: "/", Source: src}
	if err := lib.Load(); err != nil {
		t.Fatal(err)
	}
	return lib
}

func serveHandler(t *testing.T, h dbserver.Handler) int {
	t.Helper()
	query, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	db, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&dbserver.Server{Device: 0x11, Handler: h}).Serve(ctx, query, db) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	_, port, _ := net.SplitHostPort(query.Addr().String())
	n, _ := strconv.Atoi(port)
	return n
}

func TestArt(t *testing.T) {
	t.Run("Store", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			test func(t *testing.T)
		}{
			{name: "evicts-least-recent", test: testEvict},
			{name: "decodes-jpeg-and-png-only", test: testDecode},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
}

func testEvict(t *testing.T) {
	a := &feed.Art{Limit: 2}
	var hashes []string
	for size := 1; size <= 3; size++ {
		img, _ := feed.Decode(pngImage(t, size, size))
		hashes = append(hashes, a.Put(img))
		if size == 2 {
			if _, ok := a.Get(hashes[0]); !ok {
				t.Fatal("first image gone")
			}
		}
	}
	if _, ok := a.Get(hashes[1]); ok {
		t.Fatal("least recently used image kept")
	}
	if got, ok := a.Get(hashes[0]); !ok || got.Width != 1 {
		t.Fatal("recently used image dropped")
	}
}

func testDecode(t *testing.T) {
	if img, ok := feed.Decode(pngImage(t, 4, 3)); !ok || img.Type != "image/png" || img.Width != 4 || img.Height != 3 {
		t.Fatalf("png %+v", img)
	}
	if _, ok := feed.Decode([]byte("GIF89a")); ok {
		t.Fatal("decoded a gif")
	}
}

type slowFS struct {
	fs.FS
	release chan struct{}
}

type unreadableFS struct {
	fs.FS
	fails atomic.Int32
}

func (u *unreadableFS) Open(name string) (fs.File, error) {
	if strings.HasSuffix(name, ".EXT") && u.fails.Add(-1) >= 0 {
		return nil, context.DeadlineExceeded
	}
	return u.FS.Open(name)
}

func (u *unreadableFS) Stat(name string) (fs.FileInfo, error) { return fs.Stat(u.FS, name) }

func (s *slowFS) Open(name string) (fs.File, error) {
	if name == export.Database {
		<-s.release
	}
	return s.FS.Open(name)
}

func (s *slowFS) Stat(name string) (fs.FileInfo, error) { return fs.Stat(s.FS, name) }
