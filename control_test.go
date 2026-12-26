package l1nk

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"os"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/cabinet"
	"github.com/cockroachdb/errors"
)

func testCabinet(t *testing.T) *cabinet.Cabinet {
	t.Helper()
	caKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	caTmpl := &x509.Certificate{
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign,
		NotAfter: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), NotBefore: time.Unix(0, 0),
		SerialNumber: big.NewInt(0), Subject: pkix.Name{CommonName: "AlphaTheta"},
	}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	caCert, _ := x509.ParseCertificate(caDER)
	leafKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	leafTmpl := &x509.Certificate{
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		NotAfter:    time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), NotBefore: time.Unix(0, 0),
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "OMNIS-DUO"},
	}
	leafDER, _ := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return &cabinet.Cabinet{CA: pool, Cert: tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}
}

func prefixed(t *testing.T, conn net.Conn) {
	t.Helper()
	if _, err := conn.Write([]byte{0x01}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

func TestControlLink(t *testing.T) {
	cab := testCabinet(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	duo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer duo.Close()
	accepted := make(chan struct{}, 4)
	closes := make(chan struct{})
	go func() {
		for {
			conn, err := duo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
					return
				}
				_, _ = conn.Write([]byte{0x01})
				if tls.Server(conn, cab.ServerConfig()).HandshakeContext(ctx) == nil {
					accepted <- struct{}{}
					select {
					case <-closes:
					case <-ctx.Done():
					}
				}
			}()
		}
	}()

	l := newLink(cab, func(string) {})
	l.port = duo.Addr().(*net.TCPAddr).Port
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = l.serve(ctx, ln) }()

	open := func() {
		t.Helper()
		conn, err := net.Dial("tcp4", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		prefixed(t, conn)
		if err := tls.Client(conn, cab.ClientConfig()).HandshakeContext(ctx); err != nil {
			t.Fatal(err)
		}
	}
	answered := func() {
		t.Helper()
		select {
		case <-accepted:
		case <-time.After(5 * time.Second):
			t.Fatal("L1NK did not dial back")
		}
	}
	link := func() {
		t.Helper()
		open()
		answered()
		closes <- struct{}{}
	}
	txKeys := func() int {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			l.tx.mu.Lock()
			n := len(l.tx.m["127.0.0.1"])
			l.tx.mu.Unlock()
			if n > 0 {
				return n
			}
			time.Sleep(10 * time.Millisecond)
		}
		return 0
	}

	t.Run("DialsBack", func(t *testing.T) {
		link()
		if txKeys() != 1 {
			t.Fatal("no tx key after the first link")
		}
	})

	t.Run("RekeysAfterReboot", func(t *testing.T) {
		before, _ := l.tx.get("127.0.0.1")
		link()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if after, _ := l.tx.get("127.0.0.1"); after.AES != before.AES {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("tx key unchanged after the peer linked again")
	})

	t.Run("LinksAgainWhileOpen", func(t *testing.T) {
		open()
		answered()
		open()
		select {
		case <-accepted:
			t.Fatal("L1NK dialed back twice at once")
		case <-time.After(50 * time.Millisecond):
		}
		closes <- struct{}{}
		answered()
		closes <- struct{}{}
	})

	t.Run("Separate", func(t *testing.T) {
		other := newLink(cab, func(string) {})
		if _, ok := other.tx.get("127.0.0.1"); ok {
			t.Fatal("a second link shares the first one's keys")
		}
	})

	t.Run("ClosesWhenStopped", func(t *testing.T) {
		stopped := newLink(cab, func(string) {})
		stopped.port = l.port
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		go func() { _ = stopped.serve(ctx, ln) }()
		conn, err := net.Dial("tcp4", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		prefixed(t, conn)
		tc := tls.Client(conn, cab.ClientConfig())
		if err := tc.HandshakeContext(ctx); err != nil {
			t.Fatal(err)
		}
		answered()
		stop()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := tc.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Error("the player's link stayed open")
		}
		dialing := true
		for deadline := time.Now().Add(5 * time.Second); dialing && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			stopped.mu.Lock()
			dialing = stopped.dialing["127.0.0.1"]
			stopped.mu.Unlock()
		}
		if dialing {
			t.Error("L1NK's own link stayed open")
		}
		closes <- struct{}{}
	})
}
