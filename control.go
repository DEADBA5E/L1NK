package l1nk

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DEADBA5E/L1NK/cabinet"
	"github.com/DEADBA5E/L1NK/session"
	"github.com/cockroachdb/errors"
)

const ControlPort = 50006

type keyStore struct {
	m      map[string][]session.Key
	mu     sync.Mutex
	static []session.Key
}

func (s *keyStore) addStatic(k session.Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.static {
		if e.AES == k.AES && e.Nonce == k.Nonce {
			return
		}
	}
	s.static = append(s.static, k)
}

func (s *keyStore) set(peer string, k session.Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.m[peer] {
		if e.AES == k.AES && e.Nonce == k.Nonce {
			return
		}
	}
	s.m[peer] = append(s.m[peer], k)
	if len(s.m[peer]) > 64 {
		s.m[peer] = s.m[peer][len(s.m[peer])-64:]
	}
}

func (s *keyStore) get(peer string) (session.Key, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ks := s.m[peer]; len(ks) > 0 {
		return ks[len(ks)-1], true
	}
	if len(s.static) > 0 {
		return s.static[len(s.static)-1], true
	}
	return session.Key{}, false
}

func (s *keyStore) decrypt(peer string, ct []byte) ([]byte, bool) {
	s.mu.Lock()
	static := append([]session.Key(nil), s.static...)
	derived := append([]session.Key(nil), s.m[peer]...)
	s.mu.Unlock()
	for i := len(derived) - 1; i >= 0; i-- {
		if dec, ok := open(derived[i], ct); ok {
			return dec, true
		}
	}
	for _, k := range static {
		if dec, ok := open(k, ct); ok {
			return dec, true
		}
	}
	return nil, false
}

func open(k session.Key, ct []byte) ([]byte, bool) {
	if dec, ok := k.Open(ct); ok {
		return dec, true
	}
	dec := make([]byte, len(ct))
	if k.Crypt(dec, ct) == nil && len(dec) >= 10 && string(dec[:10]) == packetMagic {
		return dec, true
	}
	return nil, false
}

func (a *Announcer) openMedia(host string, pkt []byte) ([]byte, func([]byte) []byte, bool) {
	if a.link == nil {
		return nil, nil, false
	}
	dec, seal, store, ok := a.link.open(host, pkt)
	if !ok || len(dec) < 0x24 {
		if a.Trace != nil {
			a.Trace("media rx UNDECRYPTABLE len=" + strconv.Itoa(len(pkt)) + " from " + host)
		}
		return nil, nil, false
	}
	if a.Trace != nil && dec[0x0a] != typeStatusCDJ {
		a.Trace("media rx type=" + strconv.FormatUint(uint64(dec[0x0a]), 16) + " len=" + strconv.Itoa(len(dec)) + " key=" + store + " " + hex.EncodeToString(dec))
	}
	return dec, seal, true
}

// ! controlLink holds the session keys of each encrypted peer: rx from the peer's dial
// ! to L1NK, tx from L1NK's dial back, which is the key the OMNIS-DUO opens
// ! L1NK's packets with.
type controlLink struct {
	cab      *cabinet.Cabinet
	dialing  map[string]bool
	mu       sync.Mutex
	port     int
	relinked map[string]bool
	rx       *keyStore
	trace    func(string)
	tx       *keyStore
}

func newLink(cab *cabinet.Cabinet, trace func(string)) *controlLink {
	return &controlLink{
		cab: cab, dialing: map[string]bool{}, port: ControlPort, relinked: map[string]bool{}, rx: &keyStore{m: map[string][]session.Key{}},
		trace: trace, tx: &keyStore{m: map[string][]session.Key{}},
	}
}

func (l *controlLink) addStatic(k session.Key) {
	l.rx.addStatic(k)
	l.tx.addStatic(k)
}

// ! open opens a packet host sealed with either of its session keys. The seal
// ! it returns uses the tx key; it is nil before L1NK's dial back has keyed.
func (l *controlLink) open(host string, pkt []byte) ([]byte, func([]byte) []byte, string, bool) {
	store := "rx"
	dec, ok := l.rx.decrypt(host, pkt)
	if !ok {
		store = "tx"
		dec, ok = l.tx.decrypt(host, pkt)
	}
	if !ok {
		return nil, nil, "", false
	}
	k, keyed := l.tx.get(host)
	if !keyed {
		return dec, nil, store, true
	}
	return dec, func(b []byte) []byte {
		out, err := k.Seal(b)
		if err != nil {
			return b
		}
		return out
	}, store, true
}

func (s *keyStore) staticKey() (session.Key, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.static) > 0 {
		return s.static[len(s.static)-1], true
	}
	return session.Key{}, false
}

type helloConn struct {
	net.Conn
	hello []byte
	read  bool
}

func (c *helloConn) keep(b []byte) {
	if len(c.hello) < 43 {
		c.hello = append(c.hello, b...)
		if len(c.hello) > 43 {
			c.hello = c.hello[:43]
		}
	}
}

func (c *helloConn) Write(b []byte) (int, error) {
	if !c.read {
		c.keep(b)
	}
	return c.Conn.Write(b)
}

func (c *helloConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.read && n > 0 {
		c.keep(b[:n])
	}
	return n, err
}

func (c *helloConn) serverRandom() []byte {
	if len(c.hello) >= 43 {
		return c.hello[11:43]
	}
	return nil
}

func trafficSecret(keylog string) (secret, clientRandom []byte) {
	for _, line := range strings.Split(keylog, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == "CLIENT_TRAFFIC_SECRET_0" {
			clientRandom, _ = hex.DecodeString(f[1])
			secret, _ = hex.DecodeString(f[2])
			return
		}
	}
	return nil, nil
}

var keyLog = func() io.Writer {
	p := os.Getenv("L1NK_KEYLOG")
	if p == "" {
		return nil
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	return f
}()

func serverConfig(cab *cabinet.Cabinet) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cab.Cert},
		ClientAuth:   tls.RequestClientCert,
		KeyLogWriter: keyLog,
		MinVersion:   tls.VersionTLS12,
	}
}

func clientConfig(cab *cabinet.Cabinet) *tls.Config {
	cfg := cab.ClientConfig()
	cfg.KeyLogWriter = keyLog
	return cfg
}

// ! dialBack answers each link a peer opens with a link of L1NK's own, as
// ! rekordbox does, so a peer that rebooted gets a fresh tx key. While the last
// ! one is still open, the answer waits until it closes: a peer may link again in
// ! answer to L1NK's own link, and the two must not keep setting each other off.
func (l *controlLink) dialBack(ctx context.Context, host string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dialing[host] {
		l.relinked[host] = true
		return
	}
	l.dialing[host] = true
	go func() {
		for again := true; again; {
			l.dial(ctx, host)
			l.mu.Lock()
			again = l.relinked[host] && ctx.Err() == nil
			delete(l.relinked, host)
			if !again {
				delete(l.dialing, host)
			}
			l.mu.Unlock()
		}
	}()
}

// ! A peer that lost power never closes its connections, but once it is back it
// ! resets one that is probed.
var controlKeepAlive = net.KeepAliveConfig{Count: 6, Enable: true, Idle: 5 * time.Second, Interval: 5 * time.Second}

func (l *controlLink) dial(ctx context.Context, host string) {
	trace, cab := l.trace, l.cab
	addr := net.JoinHostPort(host, strconv.Itoa(l.port))
	conn, err := (&net.Dialer{KeepAliveConfig: controlKeepAlive, Timeout: 5 * time.Second}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		trace("control dial " + addr + " failed: " + err.Error())
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if _, err := conn.Write([]byte{0x01}); err != nil {
		trace("control dial " + addr + " prefix failed: " + err.Error())
		return
	}
	reply := make([]byte, 1)
	if _, err := io.ReadFull(conn, reply); err != nil {
		trace("control dial " + addr + " no server prefix: " + err.Error())
		return
	}
	var klog bytes.Buffer
	cfg := clientConfig(cab)
	if keyLog != nil {
		cfg.KeyLogWriter = io.MultiWriter(keyLog, &klog)
	} else {
		cfg.KeyLogWriter = &klog
	}
	hc := &helloConn{Conn: conn, read: true}
	tc := tls.Client(hc, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		trace("control dial " + addr + " handshake failed: " + err.Error())
		return
	}
	state := tc.ConnectionState()
	trace("control dialed " + addr + " linked tls=" + strconv.FormatUint(uint64(state.Version), 16) +
		" cipher=" + strconv.FormatUint(uint64(state.CipherSuite), 16))
	secret, clientRandom := trafficSecret(klog.String())
	if serverRandom := hc.serverRandom(); secret != nil && serverRandom != nil {
		k := session.Derive(secret, clientRandom, serverRandom)
		l.tx.set(host, k)
		trace("control txkey " + addr + " " + hex.EncodeToString(k.AES[:]) + hex.EncodeToString(k.Nonce[:]))
	}
	buf := make([]byte, 8192)
	for {
		n, err := tc.Read(buf)
		if n > 0 {
			trace("control dial recv " + strconv.Itoa(n) + "B " + hex.EncodeToString(buf[:n]))
		}
		if err != nil {
			trace("control dial closed " + addr + ": " + err.Error())
			return
		}
	}
}

func (l *controlLink) serve(ctx context.Context, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return errors.Wrap(err, "l1nk: control accept")
		}
		if host, _, err := net.SplitHostPort(conn.RemoteAddr().String()); err == nil {
			l.dialBack(ctx, host)
		}
		go l.handle(ctx, conn)
	}
}

func (l *controlLink) handle(ctx context.Context, conn net.Conn) {
	trace, cab := l.trace, l.cab
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	prefix := make([]byte, 1)
	if _, err := io.ReadFull(conn, prefix); err != nil {
		trace("control prefix from " + conn.RemoteAddr().String() + " failed: " + err.Error())
		return
	}
	trace("control prefix from " + conn.RemoteAddr().String() + " " + hex.EncodeToString(prefix))
	if _, err := conn.Write([]byte{0x01}); err != nil {
		trace("control reply to " + conn.RemoteAddr().String() + " failed: " + err.Error())
		return
	}
	var klog bytes.Buffer
	cfg := serverConfig(cab)
	if keyLog != nil {
		cfg.KeyLogWriter = io.MultiWriter(keyLog, &klog)
	} else {
		cfg.KeyLogWriter = &klog
	}
	hc := &helloConn{Conn: conn}
	tc := tls.Server(hc, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		trace("control handshake from " + conn.RemoteAddr().String() + " failed: " + err.Error())
		return
	}
	state := tc.ConnectionState()
	peer := ""
	if len(state.PeerCertificates) > 0 {
		peer = state.PeerCertificates[0].Subject.CommonName
	}
	trace("control linked " + conn.RemoteAddr().String() + " tls=" + strconv.FormatUint(uint64(state.Version), 16) +
		" cipher=" + strconv.FormatUint(uint64(state.CipherSuite), 16) + " peer=" + peer)
	secret, clientRandom := trafficSecret(klog.String())
	serverRandom := hc.serverRandom()
	if secret != nil && serverRandom != nil {
		k := session.Derive(secret, clientRandom, serverRandom)
		if host, _, err := net.SplitHostPort(conn.RemoteAddr().String()); err == nil {
			l.rx.set(host, k)
		}
		trace("control rxkey " + conn.RemoteAddr().String() + " " + hex.EncodeToString(k.AES[:]) + hex.EncodeToString(k.Nonce[:]))
	}
	buf := make([]byte, 8192)
	for {
		n, err := tc.Read(buf)
		if n > 0 {
			trace("control recv " + strconv.Itoa(n) + "B " + hex.EncodeToString(buf[:n]))
		}
		if err != nil {
			trace("control closed " + conn.RemoteAddr().String() + ": " + err.Error())
			return
		}
	}
}
