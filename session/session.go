package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"

	"github.com/cockroachdb/errors"
)

const (
	expansion    = "key Expansion"
	statusCounter = 2
)

type Key struct {
	AES   [32]byte
	Nonce [12]byte
}

func (k Key) Crypt(dst, src []byte) error {
	block, err := aes.NewCipher(k.AES[:])
	if err != nil {
		return errors.Wrap(err, "session: cipher")
	}
	iv := make([]byte, aes.BlockSize)
	copy(iv, k.Nonce[:])
	iv[aes.BlockSize-1] = statusCounter
	cipher.NewCTR(block, iv).XORKeyStream(dst, src)
	return nil
}

func Derive(clientTrafficSecret, clientRandom, serverRandom []byte) Key {
	seed := make([]byte, 0, len(clientRandom)+len(serverRandom))
	seed = append(seed, clientRandom...)
	seed = append(seed, serverRandom...)
	block := prf(clientTrafficSecret, []byte(expansion), seed, 44)
	var k Key
	copy(k.AES[:], block[:32])
	copy(k.Nonce[:], block[32:44])
	return k
}

func prf(secret, label, seed []byte, n int) []byte {
	s := make([]byte, 0, len(label)+len(seed))
	s = append(s, label...)
	s = append(s, seed...)
	out := make([]byte, 0, n)
	a := s
	for len(out) < n {
		m := hmac.New(sha256.New, secret)
		m.Write(a)
		a = m.Sum(nil)
		m2 := hmac.New(sha256.New, secret)
		m2.Write(a)
		m2.Write(s)
		out = m2.Sum(out)
	}
	return out[:n]
}
