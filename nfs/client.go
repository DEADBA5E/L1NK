package nfs

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"io"
	"io/fs"
	"math"
	"net"
	"net/netip"
	"path"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

const (
	authUnix      = 1
	cachedEntries = 4096
	maxData       = 8192
	nfsAccess     = 13
	readDirCount  = 4096
	readsInFlight = 8
	retries       = 5
)

var retryAfter = 250 * time.Millisecond

type Client struct {
	conn       *net.UDPConn
	done       chan struct{}
	entries    map[string]entry
	largeReads atomic.Bool
	mountPort  uint16
	mu         sync.Mutex
	nfsPort    uint16
	pending    map[uint32]chan []byte
	readSize   atomic.Uint32
	root       entry
	server     netip.AddrPort
	utf16      bool
	xid        uint32
}

type entry struct {
	attrs  attrs
	handle handle
}

type attrs struct {
	kind  uint32
	mode  uint32
	mtime time.Time
	size  uint32
}

type statusError uint32

func (e statusError) Error() string { return "nfs: status " + strconv.Itoa(int(e)) }

func (e statusError) Is(target error) bool {
	switch uint32(e) {
	case nfsNoEnt:
		return target == fs.ErrNotExist
	case nfsAccess:
		return target == fs.ErrPermission
	}
	return false
}

func Dial(local netip.Addr, server netip.AddrPort, dir string) (*Client, error) {
	conn, err := listen(netip.AddrPortFrom(local, 0))
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, done: make(chan struct{}), entries: map[string]entry{}, pending: map[uint32]chan []byte{}, server: server, xid: uint32(time.Now().UnixNano())}
	c.readSize.Store(maxRead)
	go c.receive()
	if err := c.mount(dir); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) LocalAddr() netip.AddrPort {
	return c.conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) receive() {
	defer close(c.done)
	buf := make([]byte, math.MaxUint16)
	for {
		n, err := c.conn.Read(buf)
		if err != nil {
			return
		}
		if n < 4 {
			continue
		}
		c.mu.Lock()
		ch := c.pending[binary.BigEndian.Uint32(buf)]
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- bytes.Clone(buf[:n]):
			default:
			}
		}
	}
}

func (c *Client) call(port uint16, prog program, proc uint32, args func(*encoder)) (*decoder, error) {
	return c.callTries(retries, port, prog, proc, args)
}

func (c *Client) callTries(tries int, port uint16, prog program, proc uint32, args func(*encoder)) (*decoder, error) {
	ch := make(chan []byte, 1)
	c.mu.Lock()
	c.xid++
	xid := c.xid
	c.pending[xid] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, xid)
		c.mu.Unlock()
	}()
	req := encoder{}
	req.uint32(xid, call, rpcVersion, prog.number, prog.version, proc, authUnix)
	cred := encoder{}
	cred.uint32(0)
	cred.opaque([]byte("l1nk"))
	cred.uint32(0, 0, 0)
	req.opaque(cred.b)
	req.uint32(authNull, 0)
	args(&req)
	to := netip.AddrPortFrom(c.server.Addr(), port)
	for try := range tries {
		if _, err := c.conn.WriteToUDPAddrPort(req.b, to); err != nil {
			return nil, errors.Wrapf(err, "nfs: call %v", to)
		}
		timer := time.NewTimer(retryAfter << try)
		select {
		case b := <-ch:
			timer.Stop()
			return accepted(b)
		case <-c.done:
			timer.Stop()
			return nil, errors.Wrapf(net.ErrClosed, "nfs: call %v", to)
		case <-timer.C:
		}
	}
	return nil, errors.Newf("nfs: no reply from %v", to)
}

func accepted(b []byte) (*decoder, error) {
	res := &decoder{b: b}
	res.uint32()
	kind, stat := res.uint32(), res.uint32()
	if kind != reply || stat != msgAccepted {
		return nil, errors.Newf("nfs: call denied (%d)", res.uint32())
	}
	res.auth()
	if stat := res.uint32(); stat != success {
		return nil, errors.Newf("nfs: call failed (%d)", stat)
	}
	return res, res.err
}

func (c *Client) port(prog program) (uint16, error) {
	res, err := c.call(c.server.Port(), portmapProgram, portmapGetPort, func(e *encoder) {
		e.uint32(prog.number, prog.version, protocolUDP, 0)
	})
	if err != nil {
		return 0, err
	}
	port := res.uint32()
	if res.err != nil || port == 0 || port > math.MaxUint16 {
		return 0, errors.Newf("nfs: %v has no program %d", c.server, prog.number)
	}
	return uint16(port), nil
}

func (c *Client) mount(dir string) error {
	var err error
	if c.mountPort, err = c.port(mountProgram); err != nil {
		return err
	}
	if c.nfsPort, err = c.port(nfsProgram); err != nil {
		return err
	}
	var h handle
	for _, wide := range []bool{true, false} {
		c.utf16 = wide
		res, err := c.call(c.mountPort, mountProgram, mountMnt, func(e *encoder) { e.opaque(c.name(dir)) })
		if err != nil {
			return err
		}
		if stat := res.uint32(); stat != 0 {
			err = errors.Wrapf(statusError(stat), "nfs: mount %s", dir)
			if !wide {
				return err
			}
			continue
		}
		h = res.handle()
		if res.err != nil {
			return errors.Wrap(res.err, "nfs: mount")
		}
		break
	}
	a, err := c.getattr(h)
	if err != nil {
		return err
	}
	c.root = entry{attrs: a, handle: h}
	return nil
}

func (c *Client) name(s string) []byte {
	if !c.utf16 {
		return []byte(s)
	}
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func (c *Client) nfs(proc uint32, args func(*encoder)) (*decoder, error) {
	return c.nfsTries(retries, proc, args)
}

func (c *Client) nfsTries(tries int, proc uint32, args func(*encoder)) (*decoder, error) {
	res, err := c.callTries(tries, c.nfsPort, nfsProgram, proc, args)
	if err != nil {
		return nil, err
	}
	if stat := res.uint32(); stat != nfsOK {
		return nil, statusError(stat)
	}
	return res, nil
}

func (d *decoder) attrs() attrs {
	var a attrs
	a.kind, a.mode = d.uint32(), d.uint32()
	d.uint32()
	d.uint32()
	d.uint32()
	a.size = d.uint32()
	for range 7 {
		d.uint32()
	}
	sec, usec := d.uint32(), d.uint32()
	a.mtime = time.Unix(int64(sec), int64(usec)*1000)
	d.uint32()
	d.uint32()
	return a
}

func (c *Client) getattr(h handle) (attrs, error) {
	res, err := c.nfs(nfsGetAttr, func(e *encoder) { e.b = append(e.b, h[:]...) })
	if err != nil {
		return attrs{}, err
	}
	a := res.attrs()
	return a, res.err
}

func (c *Client) lookup(name string) (entry, error) {
	if name == "." {
		return c.root, nil
	}
	c.mu.Lock()
	e, ok := c.entries[name]
	c.mu.Unlock()
	if ok {
		return e, nil
	}
	dir, err := c.lookup(path.Dir(name))
	if err != nil {
		return entry{}, err
	}
	if dir.attrs.kind != typeDir {
		return entry{}, statusError(nfsNotDir)
	}
	res, err := c.nfs(nfsLookup, func(e *encoder) {
		e.b = append(e.b, dir.handle[:]...)
		e.opaque(c.name(path.Base(name)))
	})
	if err != nil {
		return entry{}, err
	}
	e = entry{handle: res.handle()}
	e.attrs = res.attrs()
	if res.err != nil {
		return entry{}, res.err
	}
	c.mu.Lock()
	if len(c.entries) >= cachedEntries {
		clear(c.entries)
	}
	c.entries[name] = e
	c.mu.Unlock()
	return e, nil
}

func (c *Client) read(h handle, offset uint32, p []byte, tries int) (int, error) {
	res, err := c.nfsTries(tries, nfsRead, func(e *encoder) {
		e.b = append(e.b, h[:]...)
		e.uint32(offset, uint32(len(p)), 0)
	})
	if err != nil {
		return 0, err
	}
	res.attrs()
	data := res.opaque()
	if res.err != nil {
		return 0, res.err
	}
	return copy(p, data), nil
}

func (c *Client) readFull(e entry, offset int64, p []byte) error {
	for len(p) > 0 {
		want := min(len(p), int(c.readSize.Load()))
		tries := retries
		if want > maxData && !c.largeReads.Load() {
			tries = 1
		}
		n, err := c.read(e.handle, uint32(offset), p[:want], tries)
		var status statusError
		if err != nil && want > maxData && !errors.As(err, &status) {
			c.readSize.Store(maxData)
			continue
		}
		if err == nil && want > maxData {
			c.largeReads.Store(true)
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		if n < want && offset+int64(n) < int64(e.attrs.size) {
			c.readSize.Store(uint32(n))
		}
		p, offset = p[n:], offset+int64(n)
	}
	return nil
}

func (c *Client) readDir(h handle) ([]string, error) {
	var names []string
	cookie := uint32(0)
	for {
		res, err := c.nfs(nfsReadDir, func(e *encoder) {
			e.b = append(e.b, h[:]...)
			e.uint32(cookie, readDirCount)
		})
		if err != nil {
			return nil, err
		}
		for res.uint32() == 1 {
			res.uint32()
			name := res.name()
			cookie = res.uint32()
			if name != "." && name != ".." {
				names = append(names, name)
			}
		}
		eof := res.uint32()
		if res.err != nil {
			return nil, res.err
		}
		if eof == 1 {
			return names, nil
		}
	}
}

func (c *Client) Open(name string) (fs.File, error) {
	e, err := c.entry("open", name)
	if err != nil {
		return nil, err
	}
	return &file{client: c, entry: e, name: name}, nil
}

func (c *Client) Stat(name string) (fs.FileInfo, error) {
	e, err := c.entry("stat", name)
	if err != nil {
		return nil, err
	}
	return info{attrs: e.attrs, name: path.Base(name)}, nil
}

func (c *Client) entry(op, name string) (entry, error) {
	if !fs.ValidPath(name) {
		return entry{}, &fs.PathError{Err: fs.ErrInvalid, Op: op, Path: name}
	}
	e, err := c.lookup(name)
	if err != nil {
		return entry{}, &fs.PathError{Err: err, Op: op, Path: name}
	}
	return e, nil
}

type file struct {
	client *Client
	entry  entry
	name   string
	offset int64
}

func (f *file) Stat() (fs.FileInfo, error) {
	return info{attrs: f.entry.attrs, name: path.Base(f.name)}, nil
}

func (f *file) Read(p []byte) (int, error) {
	n, err := f.ReadAt(p, f.offset)
	f.offset += int64(n)
	return n, err
}

func (f *file) ReadAt(p []byte, offset int64) (int, error) {
	if f.entry.attrs.kind == typeDir {
		return 0, &fs.PathError{Err: statusError(nfsIsDir), Op: "read", Path: f.name}
	}
	size := int64(f.entry.attrs.size)
	if offset < 0 {
		return 0, &fs.PathError{Err: fs.ErrInvalid, Op: "read", Path: f.name}
	}
	if offset >= size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), size-offset))
	chunk := int(f.client.readSize.Load())
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	slots := make(chan struct{}, readsInFlight)
	for at := 0; at < n; at += chunk {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := f.client.readFull(f.entry, offset+int64(at), p[at:min(at+chunk, n)]); err != nil {
				mu.Lock()
				first = cmp.Or(first, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if first != nil {
		return 0, &fs.PathError{Err: first, Op: "read", Path: f.name}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (f *file) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.offset
	case io.SeekEnd:
		offset += int64(f.entry.attrs.size)
	}
	if offset < 0 {
		return 0, &fs.PathError{Err: fs.ErrInvalid, Op: "seek", Path: f.name}
	}
	f.offset = offset
	return offset, nil
}

func (f *file) ReadDir(n int) ([]fs.DirEntry, error) {
	names, err := f.client.readDir(f.entry.handle)
	if err != nil {
		return nil, &fs.PathError{Err: err, Op: "readdir", Path: f.name}
	}
	var out []fs.DirEntry
	for _, name := range names[min(int(f.offset), len(names)):] {
		if n > 0 && len(out) == n {
			break
		}
		info, err := f.client.Stat(path.Join(f.name, name))
		if err != nil {
			return out, err
		}
		out = append(out, fs.FileInfoToDirEntry(info))
	}
	f.offset += int64(len(out))
	if n > 0 && len(out) == 0 {
		return nil, io.EOF
	}
	return out, nil
}

func (*file) Close() error { return nil }

type info struct {
	attrs attrs
	name  string
}

func (i info) IsDir() bool        { return i.attrs.kind == typeDir }
func (i info) ModTime() time.Time { return i.attrs.mtime }
func (i info) Name() string       { return i.name }
func (i info) Size() int64        { return int64(i.attrs.size) }
func (i info) Sys() any           { return nil }

func (i info) Mode() fs.FileMode {
	mode := fs.FileMode(i.attrs.mode) & fs.ModePerm
	if i.IsDir() {
		mode |= fs.ModeDir
	}
	return mode
}
