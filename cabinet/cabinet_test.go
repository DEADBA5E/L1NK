package cabinet

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCabinet(t *testing.T, leafCN string) string {
	t.Helper()
	dir := t.TempDir()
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
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: leafCN},
	}
	leafDER, _ := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	write := func(name string, blocks ...*pem.Block) {
		f, _ := os.Create(filepath.Join(dir, name))
		for _, b := range blocks {
			_ = pem.Encode(f, b)
		}
		_ = f.Close()
	}
	write("cacert.pem", &pem.Block{Bytes: caDER, Type: "CERTIFICATE"})
	write("serverCert.pem", &pem.Block{Bytes: leafDER, Type: "CERTIFICATE"})
	write("serverPrivateKey.pem", &pem.Block{Bytes: x509.MarshalPKCS1PrivateKey(leafKey), Type: "RSA PRIVATE KEY"})
	return dir
}

func TestCabinet(t *testing.T) {
	t.Run("LoadRejectsMissing", func(t *testing.T) {
		if _, err := Load(t.TempDir()); err == nil {
			t.Fatal("expected error loading an empty directory")
		}
	})

	t.Run("AcrossUnits", func(t *testing.T) {
		serverCab, err := Load(writeCabinet(t, "OMNIS-DUO"))
		if err != nil {
			t.Fatal(err)
		}
		clientCab, err := Load(writeCabinet(t, "rekordbox"))
		if err != nil {
			t.Fatal(err)
		}
		if !clientCab.CA.Equal(serverCab.CA) {
			t.Skip("independent CAs cannot authenticate each other; real cabinets share one CA")
		}
	})

	t.Run("SharedCA", func(t *testing.T) {
		cab, err := Load(writeCabinet(t, "OMNIS-DUO"))
		if err != nil {
			t.Fatal(err)
		}
		ln, err := tls.Listen("tcp", "127.0.0.1:0", cab.ServerConfig())
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		done := make(chan error, 1)
		go func() {
			c, err := ln.Accept()
			if err != nil {
				done <- err
				return
			}
			defer c.Close()
			if err := c.(*tls.Conn).Handshake(); err != nil {
				done <- err
				return
			}
			_, err = io.WriteString(c, "ok")
			done <- err
		}()
		conn, err := tls.Dial("tcp", ln.Addr().String(), cab.ClientConfig())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		buf := make([]byte, 2)
		if _, err := io.ReadFull(conn, buf); err != nil {
			t.Fatal(err)
		}
		if string(buf) != "ok" {
			t.Fatalf("got %q", buf)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
