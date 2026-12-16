package cabinet

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"

	"github.com/cockroachdb/errors"
)

type Cabinet struct {
	CA   *x509.CertPool
	Cert tls.Certificate
}

func Load(dir string) (*Cabinet, error) {
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "serverCert.pem"), filepath.Join(dir, "serverPrivateKey.pem"))
	if err != nil {
		return nil, errors.Wrap(err, "cabinet: leaf certificate")
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, "cacert.pem"))
	if err != nil {
		return nil, errors.Wrap(err, "cabinet: ca certificate")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("cabinet: cacert.pem has no certificates")
	}
	return &Cabinet{CA: pool, Cert: cert}, nil
}

// ! The cabinet leaf's CN is a model name (OMNIS-DUO), not a hostname, and the
// ! peers reach each other by link-local address, so both sides verify the
// ! chain to the shared AlphaTheta CA and skip the hostname match.
func (c *Cabinet) verifyChain(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	if len(rawCerts) == 0 {
		return errors.New("cabinet: peer sent no certificate")
	}
	leaf, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return errors.Wrap(err, "cabinet: peer certificate")
	}
	inter := x509.NewCertPool()
	for _, raw := range rawCerts[1:] {
		if c, err := x509.ParseCertificate(raw); err == nil {
			inter.AddCert(c)
		}
	}
	_, err = leaf.Verify(x509.VerifyOptions{
		Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, Roots: c.CA,
	})
	return errors.Wrap(err, "cabinet: peer chain")
}

func (c *Cabinet) ServerConfig() *tls.Config {
	return &tls.Config{
		Certificates:          []tls.Certificate{c.Cert},
		ClientAuth:            tls.RequireAnyClientCert,
		MinVersion:            tls.VersionTLS12,
		VerifyPeerCertificate: c.verifyChain,
	}
}

func (c *Cabinet) ClientConfig() *tls.Config {
	return &tls.Config{
		Certificates:          []tls.Certificate{c.Cert},
		InsecureSkipVerify:    true,
		MinVersion:            tls.VersionTLS12,
		VerifyPeerCertificate: c.verifyChain,
	}
}
