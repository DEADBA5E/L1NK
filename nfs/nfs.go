package nfs

import (
	"context"
	"encoding/binary"
	"io"
	"io/fs"
	"math"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/cockroachdb/errors"
)

const (
	NFSPort     = 2049
	PortmapPort = 50111
)

// ! maxRead matches rekordbox, which answers the OMNIS-DUO's 64512-byte reads in
// ! full. The Duo's FLAC and AAC decoders fail on short reads (MP3 recovers), and
// ! a full read plus the RPC header and 16-byte seal still fits one UDP datagram.
const (
	authNull       = 0
	blockSize      = 4096
	bufferSize     = 1 << 20
	call           = 0
	fsid           = 1
	garbageArgs    = 4
	maxRead        = 64512
	modeDir        = 0o040555
	modeRegular    = 0o100444
	mountNumber    = 100005
	mountVersion   = 1
	msgAccepted    = 0
	msgDenied      = 1
	nfsIO          = 5
	nfsIsDir       = 21
	nfsNXIO        = 6
	nfsNoEnt       = 2
	nfsNotDir      = 20
	nfsNumber      = 100003
	nfsOK          = 0
	nfsROFS        = 30
	nfsStale       = 70
	nfsVersion     = 2
	portmapNumber  = 100000
	portmapVersion = 2
	procUnavail    = 3
	progMismatch   = 2
	progUnavail    = 1
	protocolUDP    = 17
	reply          = 1
	rpcMismatch    = 0
	rpcVersion     = 2
	success        = 0
	typeDir        = 2
	typeRegular    = 1
	unixENOENT     = 2
)

const (
	mountDump      = 2
	mountExport    = 5
	mountMnt       = 1
	mountUmnt      = 3
	mountUmntAll   = 4
	nfsCreate      = 9
	nfsGetAttr     = 1
	nfsLink        = 12
	nfsLookup      = 4
	nfsMkdir       = 14
	nfsRead        = 6
	nfsReadDir     = 16
	nfsReadLink    = 5
	nfsRemove      = 10
	nfsRename      = 11
	nfsRmdir       = 15
	nfsRoot        = 3
	nfsSetAttr     = 2
	nfsStatFS      = 17
	nfsSymlink     = 13
	nfsWrite       = 8
	nfsWriteCache  = 7
	portmapGetPort = 3
	procNull       = 0
)

type handle [32]byte

type program struct {
	number  uint32
	serve   func(*Server, uint32, *decoder, *encoder) uint32
	version uint32
}

var (
	mountProgram   = program{number: mountNumber, serve: (*Server).mount, version: mountVersion}
	nfsProgram     = program{number: nfsNumber, serve: (*Server).nfs, version: nfsVersion}
	portmapProgram = program{number: portmapNumber, serve: (*Server).portmap, version: portmapVersion}
)

// ! Server is a read-only NFSv2 server for the files a CDJ loads in LINK mode.
// ! Each of Addrs gets its own UDP sockets so replies leave from the address a
// ! request was sent to; decks hang when a reply comes from another address on
// ! the same subnet, so the unspecified address is rejected. Only Files and
// ! their ancestor directories resolve. A zero port binds an ephemeral port,
// ! shared by every address, and Listen stores the bound port in its field.
type Server struct {
	Addrs []netip.Addr
	// ! Cipher opens a request from a peer on the encrypted link and returns
	// ! the seal for its reply. Requests it cannot open are served as plaintext.
	Cipher      func(from netip.AddrPort, request []byte) ([]byte, func([]byte) []byte, bool)
	FS          fs.FS
	Files       []string
	Groups      []string
	MountPort   int
	NFSPort     int
	PortmapPort int
	nodes       map[uint32]*node
	sockets     []socket
}

type socket struct {
	conn    *net.UDPConn
	program program
}

func (s *Server) Listen() error {
	if s.sockets != nil {
		return errors.New("nfs: already listening")
	}
	if len(s.Addrs) == 0 {
		return errors.New("nfs: no addresses")
	}
	for _, addr := range s.Addrs {
		if !addr.IsValid() || addr.IsUnspecified() {
			return errors.Newf("nfs: cannot listen on %v", addr)
		}
	}
	root := s.FS
	if root == nil {
		root = os.DirFS("/")
	}
	nodes, err := tree(root, s.Files)
	if err != nil {
		return err
	}
	s.nodes = nodes
	for _, listener := range []struct {
		port    *int
		program program
	}{
		{port: &s.PortmapPort, program: portmapProgram},
		{port: &s.MountPort, program: mountProgram},
		{port: &s.NFSPort, program: nfsProgram},
	} {
		if *listener.port < 0 || *listener.port > math.MaxUint16 {
			s.Close()
			return errors.Newf("nfs: invalid port %d", *listener.port)
		}
		for _, addr := range s.Addrs {
			conn, err := listen(netip.AddrPortFrom(addr.Unmap(), uint16(*listener.port)))
			if err != nil {
				s.Close()
				return err
			}
			s.sockets = append(s.sockets, socket{conn: conn, program: listener.program})
			*listener.port = conn.LocalAddr().(*net.UDPAddr).Port
		}
	}
	return nil
}

func listen(addr netip.AddrPort) (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(addr))
	if err != nil {
		return nil, errors.Wrapf(err, "nfs: listen on %v", addr)
	}
	if err := errors.CombineErrors(conn.SetReadBuffer(bufferSize), conn.SetWriteBuffer(bufferSize)); err != nil {
		_ = conn.Close()
		return nil, errors.Wrapf(err, "nfs: size buffers on %v", addr)
	}
	return conn, nil
}

func (s *Server) Close() {
	for _, sock := range s.sockets {
		_ = sock.conn.Close()
	}
	s.sockets = nil
}

func (s *Server) Serve(ctx context.Context) error {
	if s.sockets == nil {
		if err := s.Listen(); err != nil {
			return err
		}
	}
	errs := make(chan error, len(s.sockets))
	var wg sync.WaitGroup
	for _, sock := range s.sockets {
		wg.Go(func() { errs <- s.serve(sock) })
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-errs:
	}
	s.Close()
	wg.Wait()
	return err
}

func (s *Server) serve(sock socket) error {
	request := make([]byte, math.MaxUint16)
	for {
		n, from, err := sock.conn.ReadFromUDPAddrPort(request)
		if err != nil {
			return errors.Wrap(err, "nfs: read request")
		}
		req, seal := request[:n], func(b []byte) []byte { return b }
		if s.Cipher != nil {
			if plain, sealer, ok := s.Cipher(from, req); ok && sealer != nil {
				req, seal = plain, sealer
			}
		}
		if response := s.respond(sock.program, req); response != nil {
			response = seal(response)
			if _, err := sock.conn.WriteToUDPAddrPort(response, from); errors.Is(err, net.ErrClosed) {
				return errors.Wrap(err, "nfs: write reply")
			}
		}
	}
}

func (s *Server) respond(prog program, request []byte) []byte {
	args := decoder{b: request}
	xid, kind := args.uint32(), args.uint32()
	if args.err != nil || kind != call {
		return nil
	}
	res := encoder{}
	res.uint32(xid, reply)
	if args.uint32() != rpcVersion {
		res.uint32(msgDenied, rpcMismatch, rpcVersion, rpcVersion)
		return res.b
	}
	number, version, proc := args.uint32(), args.uint32(), args.uint32()
	args.auth()
	args.auth()
	if args.err != nil {
		return nil
	}
	res.uint32(msgAccepted, authNull, 0)
	switch {
	case number != prog.number:
		res.uint32(progUnavail)
	case version != prog.version:
		res.uint32(progMismatch, prog.version, prog.version)
	default:
		start := len(res.b)
		res.uint32(success)
		if stat := prog.serve(s, proc, &args, &res); stat != success {
			res.b = res.b[:start]
			res.uint32(stat)
		}
	}
	return res.b
}

func (s *Server) portmap(proc uint32, args *decoder, res *encoder) uint32 {
	switch proc {
	case procNull:
	case portmapGetPort:
		number, version, protocol := args.uint32(), args.uint32(), args.uint32()
		args.uint32()
		if args.err != nil {
			return garbageArgs
		}
		res.uint32(s.port(number, version, protocol))
	default:
		return procUnavail
	}
	return success
}

func (s *Server) port(number, version, protocol uint32) uint32 {
	if protocol != protocolUDP {
		return 0
	}
	switch [2]uint32{number, version} {
	case [2]uint32{portmapNumber, portmapVersion}:
		return uint32(s.PortmapPort)
	case [2]uint32{mountNumber, mountVersion}:
		return uint32(s.MountPort)
	case [2]uint32{nfsNumber, nfsVersion}:
		return uint32(s.NFSPort)
	}
	return 0
}

func (s *Server) mount(proc uint32, args *decoder, res *encoder) uint32 {
	switch proc {
	case procNull, mountUmntAll:
	case mountMnt:
		dir := args.name()
		if args.err != nil {
			return garbageArgs
		}
		if path.Clean(dir) != "/" {
			res.uint32(unixENOENT)
			break
		}
		res.uint32(0)
		root := s.nodes[0].handle()
		res.b = append(res.b, root[:]...)
	case mountDump:
		res.uint32(0)
	case mountUmnt:
		args.name()
		if args.err != nil {
			return garbageArgs
		}
	case mountExport:
		res.uint32(1)
		res.opaque([]byte{'/', 0})
		for _, g := range s.Groups {
			res.uint32(1)
			res.opaque([]byte(g))
		}
		res.uint32(0, 0)
	default:
		return procUnavail
	}
	return success
}

func (s *Server) nfs(proc uint32, args *decoder, res *encoder) uint32 {
	switch proc {
	case procNull, nfsRoot, nfsWriteCache:
	case nfsGetAttr:
		h := args.handle()
		if args.err != nil {
			return garbageArgs
		}
		n, stat := s.node(h)
		res.attributes(n, stat, false)
	case nfsLookup:
		h, name := args.handle(), args.name()
		if args.err != nil {
			return garbageArgs
		}
		n, stat := s.node(h)
		if stat == nfsOK {
			n, stat = n.lookup(name)
		}
		res.attributes(n, stat, true)
	case nfsReadLink:
		h := args.handle()
		if args.err != nil {
			return garbageArgs
		}
		if _, stat := s.node(h); stat != nfsOK {
			res.uint32(stat)
			break
		}
		res.uint32(nfsNXIO)
	case nfsRead:
		h, offset, count := args.handle(), args.uint32(), args.uint32()
		args.uint32()
		if args.err != nil {
			return garbageArgs
		}
		s.read(res, h, offset, min(count, maxRead))
	case nfsReadDir:
		h := args.handle()
		args.uint32()
		args.uint32()
		if args.err != nil {
			return garbageArgs
		}
		n, stat := s.node(h)
		if stat == nfsOK && !n.dir {
			stat = nfsNotDir
		}
		res.uint32(stat)
		if stat == nfsOK {
			res.uint32(0, 1)
		}
	case nfsStatFS:
		h := args.handle()
		if args.err != nil {
			return garbageArgs
		}
		_, stat := s.node(h)
		res.uint32(stat)
		if stat == nfsOK {
			res.uint32(maxRead, blockSize, 0, 0, 0)
		}
	case nfsSetAttr, nfsWrite, nfsCreate, nfsRemove, nfsRename, nfsLink, nfsSymlink, nfsMkdir, nfsRmdir:
		res.uint32(nfsROFS)
	default:
		return procUnavail
	}
	return success
}

func (s *Server) node(h handle) (*node, uint32) {
	n := s.nodes[binary.BigEndian.Uint32(h[:])]
	if n == nil || n.handle() != h {
		return nil, nfsStale
	}
	return n, nfsOK
}

func (s *Server) read(res *encoder, h handle, offset, count uint32) {
	n, stat := s.node(h)
	if stat == nfsOK && n.dir {
		stat = nfsIsDir
	}
	var data []byte
	if stat == nfsOK {
		data, stat = n.read(offset, count)
	}
	var info fs.FileInfo
	if stat == nfsOK {
		info, stat = n.stat()
	}
	res.uint32(stat)
	if stat == nfsOK {
		res.fattr(n, info)
		res.opaque(data)
	}
}

func (e *encoder) attributes(n *node, stat uint32, withHandle bool) {
	var info fs.FileInfo
	if stat == nfsOK {
		info, stat = n.stat()
	}
	e.uint32(stat)
	if stat != nfsOK {
		return
	}
	if withHandle {
		h := n.handle()
		e.b = append(e.b, h[:]...)
	}
	e.fattr(n, info)
}

func (e *encoder) fattr(n *node, info fs.FileInfo) {
	kind, mode, links := uint32(typeRegular), uint32(modeRegular), uint32(1)
	if n.dir {
		kind, mode, links = typeDir, modeDir, 2
	}
	size := uint32(min(info.Size(), math.MaxUint32))
	t := info.ModTime()
	sec, usec := uint32(t.Unix()), uint32(t.Nanosecond()/1000)
	e.uint32(kind, mode, links, 0, 0, size, blockSize, 0, (size+blockSize-1)/blockSize, fsid, n.id, sec, usec, sec, usec, sec, usec)
}

type node struct {
	children map[string]*node
	dir      bool
	fs       fs.FS
	id       uint32
	parent   *node
	path     string
}

func tree(fsys fs.FS, files []string) (map[uint32]*node, error) {
	root := &node{children: map[string]*node{}, dir: true, fs: fsys, path: "/"}
	nodes := map[uint32]*node{0: root}
	paths := slices.Clone(files)
	slices.Sort(paths)
	for _, file := range slices.Compact(paths) {
		if !filepath.IsAbs(file) {
			return nil, errors.Newf("nfs: %q is not an absolute path", file)
		}
		names := strings.Split(strings.TrimPrefix(filepath.ToSlash(filepath.Clean(file)), "/"), "/")
		if names[0] == "" {
			return nil, errors.Newf("nfs: %q is not a file", file)
		}
		n := root
		for i, name := range names {
			dir := i < len(names)-1
			child := n.children[name]
			if child == nil {
				child = &node{dir: dir, fs: fsys, id: uint32(len(nodes)), parent: n, path: path.Join(n.path, name)}
				if dir {
					child.children = map[string]*node{}
				}
				n.children[name] = child
				nodes[child.id] = child
			}
			if child.dir != dir {
				return nil, errors.Newf("nfs: %q is both a file and a directory", child.path)
			}
			n = child
		}
	}
	return nodes, nil
}

func (n *node) handle() handle {
	var h handle
	if n.parent != nil {
		binary.BigEndian.PutUint32(h[:], n.id)
		binary.BigEndian.PutUint32(h[4:], n.parent.id)
	}
	return h
}

func (n *node) lookup(name string) (*node, uint32) {
	if !n.dir {
		return nil, nfsNotDir
	}
	switch name {
	case ".":
		return n, nfsOK
	case "..":
		if n.parent != nil {
			return n.parent, nfsOK
		}
		return n, nfsOK
	}
	if child := n.children[name]; child != nil {
		return child, nfsOK
	}
	return nil, nfsNoEnt
}

func (n *node) stat() (fs.FileInfo, uint32) {
	info, err := fs.Stat(n.fs, n.name())
	if err != nil {
		return nil, status(err)
	}
	if info.IsDir() != n.dir {
		return nil, nfsNoEnt
	}
	return info, nfsOK
}

func (n *node) name() string {
	if n.parent == nil {
		return "."
	}
	return strings.TrimPrefix(n.path, "/")
}

func (n *node) read(offset, count uint32) ([]byte, uint32) {
	f, err := n.fs.Open(n.name())
	if err != nil {
		return nil, status(err)
	}
	defer func() { _ = f.Close() }()
	r, ok := f.(io.ReaderAt)
	if !ok {
		return nil, nfsIO
	}
	data := make([]byte, count)
	read, err := r.ReadAt(data, int64(offset))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nfsIO
	}
	return data[:read], nfsOK
}

func status(err error) uint32 {
	if errors.Is(err, fs.ErrNotExist) {
		return nfsNoEnt
	}
	return nfsIO
}
