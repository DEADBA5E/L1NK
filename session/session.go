package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/cockroachdb/errors"
)

const (
	expansion     = "key Expansion"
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

func (k Key) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(k.AES[:])
	if err != nil {
		return nil, errors.Wrap(err, "session: cipher")
	}
	return cipher.NewGCM(block)
}

func (k Key) Seal(plaintext []byte) ([]byte, error) {
	g, err := k.gcm()
	if err != nil {
		return nil, err
	}
	return g.Seal(nil, k.Nonce[:], plaintext, nil), nil
}

func (k Key) Open(packet []byte) ([]byte, bool) {
	g, err := k.gcm()
	if err != nil {
		return nil, false
	}
	pt, err := g.Open(nil, k.Nonce[:], packet, nil)
	if err != nil {
		return nil, false
	}
	return pt, true
}

func ParseKey(s string) (Key, error) {
	f := strings.Fields(s)
	if len(f) != 2 {
		return Key{}, errors.New("session: want \"<aes-256-hex> <nonce-96-hex>\"")
	}
	aesKey, err := hex.DecodeString(f[0])
	if err != nil || len(aesKey) != 32 {
		return Key{}, errors.New("session: aes key must be 32 bytes of hex")
	}
	nonce, err := hex.DecodeString(f[1])
	if err != nil || len(nonce) != 12 {
		return Key{}, errors.New("session: nonce must be 12 bytes of hex")
	}
	var k Key
	copy(k.AES[:], aesKey)
	copy(k.Nonce[:], nonce)
	return k, nil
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
