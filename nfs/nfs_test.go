package nfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

type client struct {
	conn *net.UDPConn
	xid  uint32
}

func dial(t *testing.T, port int) *client {
	t.Helper()
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetReadBuffer(bufferSize); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return &client{conn: conn, xid: rand.Uint32()}
}

func (c *client) call(t *testing.T, prog program, proc uint32, args ...func(*encoder)) *decoder {
	t.Helper()
	c.xid++
	req := encoder{}
	req.uint32(c.xid, call, rpcVersion, prog.number, prog.version, proc, 1)
	req.opaque([]byte("\x00\x00\x00\x00\x00\x00\x00\x03cdj\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"))
	req.uint32(authNull, 0)
	for _, arg := range args {
		arg(&req)
	}
	if _, err := c.conn.Write(req.b); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1<<16)
	n, err := c.conn.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	res := &decoder{b: buf[:n]}
	header := []uint32{res.uint32(), res.uint32(), res.uint32(), res.uint32(), res.uint32(), res.uint32()}
	if want := []uint32{c.xid, reply, msgAccepted, authNull, 0, success}; res.err != nil || !slices.Equal(header, want) {
		t.Fatalf("reply header %v, want %v", header, want)
	}
	return res
}

func utf16le(s string) []byte {
	var b []byte
	for _, unit := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, unit)
	}
	return b
}

func words(values ...uint32) func(*encoder) {
	return func(e *encoder) { e.uint32(values...) }
}

func bytesArg(p []byte) func(*encoder) {
	return func(e *encoder) { e.opaque(p) }
}

func handleArg(h handle) func(*encoder) {
	return func(e *encoder) { e.b = append(e.b, h[:]...) }
}

type fixture struct {
	data   []byte
	mount  *client
	nfs    *client
	path   string
	server *Server
}

func start(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	track := filepath.Join(dir, "Downloads", "Crate", "track.mp3")
	data := make([]byte, 3*maxRead+maxRead/8)
	for i := range data {
		data[i] = byte(rand.Uint32())
	}
	for name, content := range map[string][]byte{track: data, filepath.Join(filepath.Dir(track), "other.mp3"): []byte("secret")} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	server := &Server{Addrs: []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}, Files: []string{track}, Groups: []string{"127.0.0.1/255.0.0.0"}}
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
	return &fixture{data: data, mount: dial(t, server.MountPort), nfs: dial(t, server.NFSPort), path: track, server: server}
}

func (f *fixture) root(t *testing.T) handle {
	t.Helper()
	res := f.mount.call(t, mountProgram, mountMnt, bytesArg(utf16le("/")))
	if stat := res.uint32(); stat != 0 {
		t.Fatalf("mnt status %d", stat)
	}
	return res.handle()
}

func (f *fixture) lookup(t *testing.T, path string) (handle, uint32, int) {
	t.Helper()
	h := f.root(t)
	for name := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		res := f.nfs.call(t, nfsProgram, nfsLookup, handleArg(h), bytesArg(utf16le(name)))
		size := len(res.b)
		if stat := res.uint32(); stat != nfsOK {
			return handle{}, stat, size
		}
		h = res.handle()
		if size != 104 {
			t.Fatalf("lookup %q reply %d bytes, want 104", name, size)
		}
	}
	return h, nfsOK, 104
}

func TestServer(t *testing.T) {
	f := start(t)
	t.Run("Null", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			port    int
			program program
		}{
			{name: "mount", port: f.server.MountPort, program: mountProgram},
			{name: "nfs", port: f.server.NFSPort, program: nfsProgram},
			{name: "portmap", port: f.server.PortmapPort, program: portmapProgram},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if res := dial(t, tc.port).call(t, tc.program, procNull); len(res.b) != 0 {
					t.Fatalf("null result %x", res.b)
				}
			})
		}
	})
	t.Run("GetPort", func(t *testing.T) {
		portmap := dial(t, f.server.PortmapPort)
		for _, tc := range []struct {
			name     string
			number   uint32
			protocol uint32
			version  uint32
			want     int
		}{
			{name: "mount", number: mountNumber, protocol: protocolUDP, version: mountVersion, want: f.server.MountPort},
			{name: "nfs", number: nfsNumber, protocol: protocolUDP, version: nfsVersion, want: f.server.NFSPort},
			{name: "nfs3", number: nfsNumber, protocol: protocolUDP, version: 3},
			{name: "tcp", number: nfsNumber, protocol: 6, version: nfsVersion},
		} {
			t.Run(tc.name, func(t *testing.T) {
				port := portmap.call(t, portmapProgram, portmapGetPort, words(tc.number, tc.version, tc.protocol, 0)).uint32()
				if int(port) != tc.want {
					t.Fatalf("port %d, want %d", port, tc.want)
				}
			})
		}
	})
	t.Run("Mount", func(t *testing.T) {
		for _, tc := range []struct {
			dir  []byte
			name string
			want uint32
		}{
			{dir: utf16le("/"), name: "utf16", want: 0},
			{dir: []byte("/"), name: "plain", want: 0},
			{dir: utf16le("/Users"), name: "subdirectory", want: unixENOENT},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := f.mount.call(t, mountProgram, mountMnt, bytesArg(tc.dir))
				if stat := res.uint32(); stat != tc.want {
					t.Fatalf("status %d, want %d", stat, tc.want)
				}
				if h := res.handle(); tc.want == 0 && (res.err != nil || h != handle{}) {
					t.Fatalf("root handle %x, err %v", h, res.err)
				}
			})
		}
	})
	t.Run("Export", func(t *testing.T) {
		for _, tc := range []struct {
			dir    []byte
			groups []string
			name   string
		}{
			{dir: []byte{'/', 0}, groups: []string{"127.0.0.1/255.0.0.0"}, name: "rekordbox"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := f.mount.call(t, mountProgram, mountExport)
				if more := res.uint32(); more != 1 {
					t.Fatalf("no export")
				}
				if dir := res.opaque(); !bytes.Equal(dir, tc.dir) {
					t.Fatalf("export dir %q, want %q", dir, tc.dir)
				}
				for _, g := range tc.groups {
					if more, got := res.uint32(), res.opaque(); more != 1 || string(got) != g {
						t.Fatalf("group %q, want %q", got, g)
					}
				}
				if end, last := res.uint32(), res.uint32(); end != 0 || last != 0 || res.err != nil {
					t.Fatalf("list end %d %d, err %v", end, last, res.err)
				}
			})
		}
	})
	t.Run("Lookup", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			path string
			want uint32
		}{
			{name: "track", path: f.path, want: nfsOK},
			{name: "ancestor", path: filepath.Dir(f.path), want: nfsOK},
			{name: "sibling", path: filepath.Join(filepath.Dir(f.path), "other.mp3"), want: nfsNoEnt},
			{name: "etc", path: "/etc/passwd", want: nfsNoEnt},
			{name: "below file", path: filepath.Join(f.path, "x"), want: nfsNotDir},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h, stat, _ := f.lookup(t, tc.path)
				if stat != tc.want {
					t.Fatalf("status %d, want %d", stat, tc.want)
				}
				if stat != nfsOK {
					return
				}
				again, _, _ := f.lookup(t, tc.path)
				if again != h || binary.BigEndian.Uint32(h[:]) == 0 || !bytes.Equal(h[8:], make([]byte, 24)) {
					t.Fatalf("handle %x, again %x", h, again)
				}
			})
		}
	})
	t.Run("GetAttr", func(t *testing.T) {
		for _, tc := range []struct {
			kind uint32
			mode uint32
			name string
			path string
			size uint32
		}{
			{kind: typeRegular, mode: modeRegular, name: "track", path: f.path, size: uint32(len(f.data))},
			{kind: typeDir, mode: modeDir, name: "root", path: "/"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := f.root(t)
				if tc.path != "/" {
					h, _, _ = f.lookup(t, tc.path)
				}
				res := f.nfs.call(t, nfsProgram, nfsGetAttr, handleArg(h))
				if len(res.b) != 72 {
					t.Fatalf("getattr reply %d bytes, want 72", len(res.b))
				}
				stat, kind, mode := res.uint32(), res.uint32(), res.uint32()
				res.next(12)
				size := res.uint32()
				if stat != nfsOK || kind != tc.kind || mode != tc.mode || (tc.size != 0 && size != tc.size) {
					t.Fatalf("status %d type %d mode %o size %d", stat, kind, mode, size)
				}
			})
		}
	})
	t.Run("Read", func(t *testing.T) {
		track, _, _ := f.lookup(t, f.path)
		dir, _, _ := f.lookup(t, filepath.Dir(f.path))
		for _, tc := range []struct {
			chunk  uint32
			handle handle
			name   string
			want   uint32
		}{
			{chunk: maxRead, handle: track, name: "chunks", want: nfsOK},
			{chunk: 4096, handle: track, name: "small chunks", want: nfsOK},
			{chunk: maxRead, handle: dir, name: "directory", want: nfsIsDir},
			{chunk: maxRead, handle: handle{0xff}, name: "stale", want: nfsStale},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var got []byte
				for {
					res := f.nfs.call(t, nfsProgram, nfsRead, handleArg(tc.handle), words(uint32(len(got)), tc.chunk, 0))
					if stat := res.uint32(); stat != tc.want || stat != nfsOK {
						if stat != tc.want {
							t.Fatalf("status %d, want %d", stat, tc.want)
						}
						return
					}
					res.next(68)
					data := res.opaque()
					if res.err != nil || len(data) > int(tc.chunk) {
						t.Fatalf("read %d bytes, err %v", len(data), res.err)
					}
					if len(data) == 0 {
						break
					}
					got = append(got, data...)
				}
				if !bytes.Equal(got, f.data) {
					t.Fatalf("read %d bytes, want %d matching", len(got), len(f.data))
				}
			})
		}
	})
	t.Run("ReadOnly", func(t *testing.T) {
		root := f.root(t)
		for _, tc := range []struct {
			args []func(*encoder)
			name string
			proc uint32
		}{
			{args: []func(*encoder){handleArg(root), words(0, 0, 0), bytesArg([]byte("x"))}, name: "write", proc: nfsWrite},
			{args: []func(*encoder){handleArg(root), bytesArg([]byte("x")), words(0o644, 0, 0, 0, 0, 0, 0, 0)}, name: "create", proc: nfsCreate},
			{args: []func(*encoder){handleArg(root), bytesArg([]byte("Users"))}, name: "remove", proc: nfsRemove},
			{args: []func(*encoder){handleArg(root), words(0o777, 0, 0, 0, 0, 0, 0, 0)}, name: "setattr", proc: nfsSetAttr},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if stat := f.nfs.call(t, nfsProgram, tc.proc, tc.args...).uint32(); stat != nfsROFS {
					t.Fatalf("status %d, want %d", stat, nfsROFS)
				}
			})
		}
	})
}

func TestListen(t *testing.T) {
	t.Run("Invalid", func(t *testing.T) {
		loopback := []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}
		for _, tc := range []struct {
			name   string
			server Server
		}{
			{name: "no addresses", server: Server{Files: []string{"/a"}}},
			{name: "unspecified", server: Server{Addrs: []netip.Addr{netip.IPv4Unspecified()}, Files: []string{"/a"}}},
			{name: "relative", server: Server{Addrs: loopback, Files: []string{"a/b"}}},
			{name: "root", server: Server{Addrs: loopback, Files: []string{"/"}}},
			{name: "file and directory", server: Server{Addrs: loopback, Files: []string{"/a", "/a/b"}}},
			{name: "port", server: Server{Addrs: loopback, Files: []string{"/a"}, NFSPort: 1 << 16}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := tc.server.Listen(); err == nil {
					tc.server.Close()
					t.Fatal("listen succeeded")
				}
				if tc.server.sockets != nil {
					t.Fatal("sockets left open")
				}
			})
		}
	})
}
