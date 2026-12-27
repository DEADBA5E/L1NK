package nowplaying_test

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
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DEADBA5E/CDB/cdbtest"
	"github.com/DEADBA5E/CDB/onelib"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/export"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/nfs"
	"github.com/DEADBA5E/L1NK/nowplaying"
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

func mountFS(fsys fs.FS, mounts *int) nowplaying.Mounter {
	return func(context.Context, nowplaying.Media) (fs.FS, io.Closer, error) {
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
				art := &nowplaying.Art{}
				r := &nowplaying.Resolver{Art: art, Mount: mountFS(fsys, &mounts), QueryPort: port}
				if err := r.Warm(context.Background(), nowplaying.Media{Addr: loopback, Slot: nowplaying.SlotSD}); err != nil {
					t.Fatal(err)
				}
				got, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: tc.track}, loopback)
				if (err != nil) != tc.wantErr {
					t.Fatalf("resolve: %v", err)
				}
				if tc.wantErr {
					if _, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: tc.track}, loopback); err == nil || mounts != 2 {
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
					if !ok || !bytes.Equal(img.Data, tc.want) || got.Art != nowplaying.Hash(tc.want) {
						t.Fatalf("art %q %v", got.Art, ok)
					}
				}
				again, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: tc.track}, loopback)
				if err != nil || again != got || mounts != 2 {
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
					mount = func(context.Context, nowplaying.Media) (fs.FS, io.Closer, error) { return nil, nil, fs.ErrNotExist }
				}
				art := &nowplaying.Art{}
				r := &nowplaying.Resolver{Art: art, Mount: mount, QueryPort: port}
				got, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotRekordbox, Source: 0x11, Track: 1}, loopback)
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
				r := &nowplaying.Resolver{Art: &nowplaying.Art{}, Mount: mountFS(fsys, &mounts), QueryPort: port}
				got, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: 1}, loopback)
				if err != nil || got.Via != "dbserver" || got.Title != "get it" || got.ArtFrom != "tag" {
					t.Fatalf("track %+v %v", got, err)
				}
				close(fsys.release)
				if err := r.Warm(context.Background(), nowplaying.Media{Addr: loopback, Slot: nowplaying.SlotSD}); err != nil {
					t.Fatal(err)
				}
				got, err = r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: 2}, loopback)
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
				r := &nowplaying.Resolver{Mount: mountFS(os.DirFS(drive), &mounts), QueryPort: port}
				if err := r.Warm(t.Context(), nowplaying.Media{Addr: loopback, Slot: nowplaying.SlotUSB}); err != nil {
					t.Fatal(err)
				}
				got, err := r.Resolve(t.Context(), nowplaying.Key{Slot: nowplaying.SlotUSB, Source: 2, Track: tracks[0].ID}, loopback)
				if err != nil || got.Via != "export" || got.Title != tracks[0].Title {
					t.Fatalf("track %+v %v", got, err)
				}
			}},
			{name: "swapped-media", test: func(t *testing.T) {
				fsys := exportFS(t)
				fsys[getIt] = &fstest.MapFile{Data: tagged(apic(3, cover))}
				var mounts int
				r := &nowplaying.Resolver{Art: &nowplaying.Art{}, Mount: mountFS(fsys, &mounts), QueryPort: port}
				media := nowplaying.Media{Addr: loopback, Slot: nowplaying.SlotSD}
				key := nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: 1}
				if err := r.Warm(context.Background(), media); err != nil {
					t.Fatal(err)
				}
				if got, err := r.Resolve(context.Background(), key, loopback); err != nil || got.Via != "export" || got.Art != nowplaying.Hash(cover) {
					t.Fatalf("track %+v %v", got, err)
				}
				fsys[export.Database].ModTime = time.Unix(1, 0)
				fsys[getIt] = &fstest.MapFile{Data: tagged(apic(3, back))}
				got, err := r.Resolve(context.Background(), key, loopback)
				if err != nil || got.Via != "dbserver" || got.Art != nowplaying.Hash(back) {
					t.Fatalf("track %+v %v after the media changed", got, err)
				}
				if err := r.Warm(context.Background(), media); err != nil {
					t.Fatal(err)
				}
				if got, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotSD, Source: 2, Track: 2}, loopback); err != nil || got.Via != "export" {
					t.Fatalf("track %+v %v from the reloaded export", got, err)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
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
		r := &nowplaying.Resolver{Art: &nowplaying.Art{}, Mount: func(_ context.Context, m nowplaying.Media) (fs.FS, io.Closer, error) {
			c, err := nfs.Dial(loopback, netip.AddrPortFrom(m.Addr, uint16(server.PortmapPort)), "/")
			return c, c, err
		}}
		t.Cleanup(func() { _ = r.Close() })
		if err := r.Warm(context.Background(), nowplaying.Media{Addr: loopback, Slot: nowplaying.SlotUSB}); err != nil {
			t.Fatal(err)
		}
		got, err := r.Resolve(context.Background(), nowplaying.Key{Slot: nowplaying.SlotUSB, Source: 1, Track: 1}, loopback)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "get it" || got.Via != "export" || got.ArtFrom != "tag" || got.Art != nowplaying.Hash(cover) {
			t.Fatalf("track %+v", got)
		}
	})
}

func serveLibrary(t *testing.T) int {
	t.Helper()
	fsys := exportFS(t)
	src, err := export.OpenFS(fsys, "/")
	if err != nil {
		t.Fatal(err)
	}
	lib := &library.Library{FS: fsys, Share: "/", Source: src}
	if err := lib.Load(); err != nil {
		t.Fatal(err)
	}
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
	go func() { done <- (&dbserver.Server{Device: 0x11, Handler: lib}).Serve(ctx, query, db) }()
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
	a := &nowplaying.Art{Limit: 2}
	var hashes []string
	for size := 1; size <= 3; size++ {
		img, _ := nowplaying.Decode(pngImage(t, size, size))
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
	if img, ok := nowplaying.Decode(pngImage(t, 4, 3)); !ok || img.Type != "image/png" || img.Width != 4 || img.Height != 3 {
		t.Fatalf("png %+v", img)
	}
	if _, ok := nowplaying.Decode([]byte("GIF89a")); ok {
		t.Fatal("decoded a gif")
	}
}

type slowFS struct {
	fs.FS
	release chan struct{}
}

func (s *slowFS) Open(name string) (fs.File, error) {
	if name == export.Database {
		<-s.release
	}
	return s.FS.Open(name)
}

func (s *slowFS) Stat(name string) (fs.FileInfo, error) { return fs.Stat(s.FS, name) }
