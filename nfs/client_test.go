package nfs

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cockroachdb/errors"
)

const clientTrack = "Contents/Artist/track.flac"

var loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})

func serveFS(t *testing.T, fsys fs.FS, files ...string) *Server {
	t.Helper()
	server := &Server{Addrs: []netip.Addr{loopback}, FS: fsys, Files: files}
	if err := server.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- server.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return server
}

func dialFS(t *testing.T, server *Server) *Client {
	t.Helper()
	c, err := Dial(loopback, netip.AddrPortFrom(loopback, uint16(server.PortmapPort)), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestClient(t *testing.T) {
	data := make([]byte, 5*maxRead+123)
	for i := range data {
		data[i] = byte(rand.Uint32())
	}
	server := serveFS(t, fstest.MapFS{clientTrack: {Data: data}}, "/"+clientTrack)
	c := dialFS(t, server)
	readAt := func(offset int64, size int) func(fs.File) ([]byte, error) {
		return func(f fs.File) ([]byte, error) {
			p := make([]byte, size)
			n, err := f.(io.ReaderAt).ReadAt(p, offset)
			return p[:n], err
		}
	}
	t.Run("Read", func(t *testing.T) {
		for _, tc := range []struct {
			err  error
			name string
			read func(fs.File) ([]byte, error)
			want []byte
		}{
			{name: "start", read: readAt(0, 100), want: data[:100]},
			{name: "across chunks", read: readAt(maxRead-10, 3*maxRead), want: data[maxRead-10 : 4*maxRead-10]},
			{err: io.EOF, name: "tail", read: readAt(int64(len(data)-50), 100), want: data[len(data)-50:]},
			{err: io.EOF, name: "past end", read: readAt(int64(len(data)), 10), want: []byte{}},
			{name: "all", read: func(f fs.File) ([]byte, error) { return io.ReadAll(f) }, want: data},
			{name: "seek", read: func(f fs.File) ([]byte, error) {
				if _, err := f.(io.Seeker).Seek(-10, io.SeekEnd); err != nil {
					return nil, err
				}
				return io.ReadAll(f)
			}, want: data[len(data)-10:]},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f, err := c.Open(clientTrack)
				if err != nil {
					t.Fatal(err)
				}
				b, err := tc.read(f)
				if !errors.Is(err, tc.err) || !bytes.Equal(b, tc.want) {
					t.Fatalf("read %d bytes, err %v; want %d bytes, err %v", len(b), err, len(tc.want), tc.err)
				}
			})
		}
	})
	t.Run("Stat", func(t *testing.T) {
		for _, tc := range []struct {
			dir  bool
			err  error
			name string
			path string
			size int64
		}{
			{name: "file", path: clientTrack, size: int64(len(data))},
			{dir: true, name: "directory", path: "Contents/Artist"},
			{dir: true, name: "root", path: "."},
			{err: fs.ErrNotExist, name: "missing", path: "Contents/other.flac"},
			{err: fs.ErrInvalid, name: "invalid", path: "/" + clientTrack},
		} {
			t.Run(tc.name, func(t *testing.T) {
				info, err := fs.Stat(c, tc.path)
				if tc.err != nil {
					if !errors.Is(err, tc.err) {
						t.Fatalf("err %v, want %v", err, tc.err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if info.IsDir() != tc.dir || (!tc.dir && info.Size() != tc.size) {
					t.Fatalf("dir %v size %d, want dir %v size %d", info.IsDir(), info.Size(), tc.dir, tc.size)
				}
			})
		}
	})
	t.Run("Mount", func(t *testing.T) {
		for _, tc := range []struct {
			dir    string
			mounts bool
			name   string
		}{
			{dir: "/", mounts: true, name: "root"},
			{dir: "/B/", name: "missing"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m, err := Dial(loopback, netip.AddrPortFrom(loopback, uint16(server.PortmapPort)), tc.dir)
				if (err == nil) != tc.mounts {
					t.Fatalf("mount %s: %v", tc.dir, err)
				}
				if m != nil {
					_ = m.Close()
				}
			})
		}
	})
	t.Run("SmallReadsOnly", func(t *testing.T) {
		defer func(d time.Duration) { retryAfter = d }(retryAfter)
		retryAfter = 20 * time.Millisecond
		small := dialFS(t, server)
		fwd, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(loopback, 0)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = fwd.Close() })
		nfsd := netip.AddrPortFrom(loopback, uint16(server.NFSPort))
		var dropped atomic.Int32
		go func() {
			buf := make([]byte, 1<<16)
			var client netip.AddrPort
			for {
				n, from, err := fwd.ReadFromUDPAddrPort(buf)
				if err != nil {
					return
				}
				switch {
				case from != nfsd:
					client = from
					_, _ = fwd.WriteToUDPAddrPort(buf[:n], nfsd)
				case n <= maxData+512:
					_, _ = fwd.WriteToUDPAddrPort(buf[:n], client)
				default:
					dropped.Add(1)
				}
			}
		}()
		small.nfsPort = fwd.LocalAddr().(*net.UDPAddr).AddrPort().Port()
		b, err := fs.ReadFile(small, clientTrack)
		if err != nil || !bytes.Equal(b, data) {
			t.Fatalf("read %d bytes, err %v", len(b), err)
		}
		if n := dropped.Load(); n > readsInFlight {
			t.Fatalf("%d large replies dropped, want at most %d", n, readsInFlight)
		}
		if got := small.readSize.Load(); got != maxData {
			t.Fatalf("read size %d, want %d", got, maxData)
		}
	})
	t.Run("ReadFile", func(t *testing.T) {
		for _, tc := range []struct {
			fsys func(*testing.T) fs.FS
			name string
		}{
			{fsys: func(*testing.T) fs.FS { return c }, name: "direct"},
			{fsys: func(t *testing.T) fs.FS { return dialFS(t, serveFS(t, c, "/"+clientTrack)) }, name: "proxied"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, err := fs.ReadFile(tc.fsys(t), clientTrack)
				if err != nil || !bytes.Equal(b, data) {
					t.Fatalf("read %d bytes, err %v", len(b), err)
				}
			})
		}
	})
}
