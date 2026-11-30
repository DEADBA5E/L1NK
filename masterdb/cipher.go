package masterdb

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha512"
	"encoding/binary"

	"github.com/cockroachdb/errors"
)

// ! rekordbox 6/7 encrypt master.db with SQLCipher 4 defaults under one passphrase shared by every
// ! installation (https://github.com/liamcottle/pioneer-rekordbox-database-encryption).
const Key = "402fd482c38817c35ffa8ffb8c7d93143b749e7d315df7a81732a1ff43608497"

const (
	iterations = 256000
	pageSize   = 4096
	reserve    = 80
	saltSize   = 16
)

var ErrKey = errors.New("masterdb: wrong key or not a SQLCipher 4 database")

type codec struct {
	block   cipher.Block
	hmacKey []byte
}

func newCodec(passphrase string, salt []byte, rounds int) (*codec, error) {
	key, err := pbkdf2.Key(sha512.New, passphrase, salt, rounds, 32)
	if err != nil {
		return nil, errors.Wrap(err, "masterdb")
	}
	hsalt := make([]byte, len(salt))
	for i, b := range salt {
		hsalt[i] = b ^ 0x3a
	}
	hk, err := pbkdf2.Key(sha512.New, string(key), hsalt, 2, 32)
	if err != nil {
		return nil, errors.Wrap(err, "masterdb")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.Wrap(err, "masterdb")
	}
	return &codec{block: block, hmacKey: hk}, nil
}

func (c *codec) decrypt(page []byte, pgno uint32) ([]byte, error) {
	if len(page) != pageSize {
		return nil, errors.Newf("masterdb: page %d has %d bytes", pgno, len(page))
	}
	off := 0
	if pgno == 1 {
		off = saltSize
	}
	end := pageSize - reserve
	iv, tag := page[end:end+aes.BlockSize], page[end+aes.BlockSize:]
	m := hmac.New(sha512.New, c.hmacKey)
	m.Write(page[off : end+aes.BlockSize])
	m.Write(binary.LittleEndian.AppendUint32(nil, pgno))
	if !hmac.Equal(m.Sum(nil), tag) {
		return nil, errors.Wrapf(ErrKey, "page %d", pgno)
	}
	out := make([]byte, pageSize)
	cipher.NewCBCDecrypter(c.block, iv).CryptBlocks(out[off:end], page[off:end])
	if pgno == 1 {
		copy(out, "SQLite format 3\x00")
	}
	return out, nil
}

func decryptFile(db, wal []byte, passphrase string, rounds int) ([]byte, error) {
	if len(db) < pageSize || len(db)%pageSize != 0 {
		return nil, errors.Newf("masterdb: %d bytes is not a whole number of %d-byte pages", len(db), pageSize)
	}
	c, err := newCodec(passphrase, db[:saltSize], rounds)
	if err != nil {
		return nil, err
	}
	pages := map[uint32][]byte{}
	n := uint32(len(db) / pageSize)
	for i := range n {
		pages[i+1] = db[int(i)*pageSize : int(i+1)*pageSize]
	}
	n = applyWAL(pages, n, wal)
	out := make([]byte, 0, int(n)*pageSize)
	for pgno := uint32(1); pgno <= n; pgno++ {
		p, ok := pages[pgno]
		if !ok {
			return nil, errors.Newf("masterdb: page %d missing", pgno)
		}
		d, err := c.decrypt(p, pgno)
		if err != nil {
			return nil, err
		}
		out = append(out, d...)
	}
	// ! Mark the copy as a rollback-journal database so it opens read-only without -wal and -shm files.
	out[18], out[19] = 1, 1
	return out, nil
}

// ! Committed WAL frames hold encrypted pages too: take each page's last frame up to the last commit
// ! frame whose salts match the WAL header (frames from an older WAL generation are ignored).
func applyWAL(pages map[uint32][]byte, n uint32, wal []byte) uint32 {
	const hdr, fhdr = 32, 24
	if len(wal) < hdr || binary.BigEndian.Uint32(wal[8:]) != pageSize {
		return n
	}
	salt := wal[16:24]
	pending := map[uint32][]byte{}
	for off := hdr; off+fhdr+pageSize <= len(wal); off += fhdr + pageSize {
		f := wal[off : off+fhdr]
		if !bytes.Equal(f[8:16], salt) {
			break
		}
		pending[binary.BigEndian.Uint32(f)] = wal[off+fhdr : off+fhdr+pageSize]
		if size := binary.BigEndian.Uint32(f[4:]); size != 0 {
			for k, v := range pending {
				pages[k] = v
			}
			clear(pending)
			n = size
		}
	}
	return n
}
