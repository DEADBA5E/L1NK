// ! Package masterdbtest makes rekordbox databases to test with.
package masterdbtest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha512"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

// ! Rounds is how many key derivation rounds rekordbox's own databases have.
const Rounds = 256000

const (
	magic    = "SQLite format 3\x00"
	pageSize = 4096
	reserve  = 80
	saltSize = 16
)

// ! An empty SQLite database whose pages reserve the 80 bytes SQLCipher uses for the IV and MAC.
func emptyDB() []byte {
	p := make([]byte, pageSize)
	copy(p, magic)
	binary.BigEndian.PutUint16(p[16:], pageSize)
	p[18], p[19], p[20], p[21], p[22], p[23] = 1, 1, reserve, 64, 32, 32
	binary.BigEndian.PutUint32(p[24:], 1)
	binary.BigEndian.PutUint32(p[28:], 1)
	binary.BigEndian.PutUint32(p[44:], 4)
	binary.BigEndian.PutUint32(p[56:], 1)
	binary.BigEndian.PutUint32(p[92:], 1)
	binary.BigEndian.PutUint32(p[96:], 3046000)
	p[100] = 0x0d
	binary.BigEndian.PutUint16(p[105:], pageSize-reserve)
	return p
}

var schema = []string{
	`CREATE TABLE djmdContent (ID TEXT PRIMARY KEY, FolderPath TEXT, Title TEXT, ArtistID TEXT, AlbumID TEXT, GenreID TEXT,
		BPM INTEGER, Length INTEGER, BitRate INTEGER, Commnt TEXT, Rating INTEGER, ReleaseYear INTEGER, RemixerID TEXT,
		LabelID TEXT, OrgArtistID TEXT, KeyID TEXT, ColorID TEXT, ImagePath TEXT, AnalysisDataPath TEXT, FileSize INTEGER,
		SampleRate INTEGER, DateCreated TEXT, rb_local_deleted TINYINT(1) DEFAULT 0, created_at TEXT, FileType INTEGER,
		TrackNo INTEGER, DJPlayCount INTEGER, HotCueAutoLoad TEXT, StockDate TEXT)`,
	`CREATE TABLE djmdArtist (ID TEXT PRIMARY KEY, Name TEXT, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdAlbum (ID TEXT PRIMARY KEY, Name TEXT, rb_local_deleted TINYINT(1) DEFAULT 0, ImagePath TEXT)`,
	`CREATE TABLE djmdGenre (ID TEXT PRIMARY KEY, Name TEXT, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdKey (ID TEXT PRIMARY KEY, ScaleName TEXT, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdLabel (ID TEXT PRIMARY KEY, Name TEXT, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdPlaylist (ID TEXT PRIMARY KEY, Seq INTEGER, Name TEXT, Attribute INTEGER, ParentID TEXT,
		rb_local_deleted TINYINT(1) DEFAULT 0, SmartList TEXT)`,
	`CREATE TABLE djmdSongPlaylist (ID TEXT PRIMARY KEY, PlaylistID TEXT, ContentID TEXT, TrackNo INTEGER,
		rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdCue (ID TEXT PRIMARY KEY, ContentID TEXT, InMsec INTEGER, InFrame INTEGER, InMpegFrame INTEGER,
		InMpegAbs INTEGER, OutMsec INTEGER, OutFrame INTEGER, OutMpegFrame INTEGER, OutMpegAbs INTEGER, Kind INTEGER,
		Color INTEGER, ColorTableIndex INTEGER, ActiveLoop INTEGER, Comment TEXT, created_at TEXT,
		rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdMenuItems (ID TEXT PRIMARY KEY, Class INTEGER, Name TEXT, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdCategory (ID TEXT PRIMARY KEY, MenuItemID TEXT, Seq INTEGER, Disable INTEGER,
		rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdHistory (ID TEXT PRIMARY KEY, Seq INTEGER, Name TEXT, Attribute INTEGER, ParentID TEXT,
		rb_local_deleted TINYINT(1) DEFAULT 0, created_at TEXT)`,
	`CREATE TABLE djmdSongHistory (ID TEXT PRIMARY KEY, HistoryID TEXT, ContentID TEXT, TrackNo INTEGER,
		rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdColor (ID TEXT PRIMARY KEY, Commnt TEXT, SortKey INTEGER, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdHotCueBanklist (ID TEXT PRIMARY KEY, Seq INTEGER, Name TEXT, Attribute INTEGER, ParentID TEXT,
		rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdSongHotCueBanklist (ID TEXT PRIMARY KEY, HotCueBanklistID TEXT, ContentID TEXT, TrackNo INTEGER,
		InMsec INTEGER, InMpegFrame INTEGER, InMpegAbs INTEGER, OutMsec INTEGER, OutMpegFrame INTEGER, OutMpegAbs INTEGER,
		Color INTEGER, ColorTableIndex INTEGER, Comment TEXT, rb_local_deleted TINYINT(1) DEFAULT 0)`,
	`CREATE TABLE djmdRecommendLike (ID TEXT PRIMARY KEY, ContentID1 TEXT, ContentID2 TEXT,
		rb_local_deleted TINYINT(1) DEFAULT 0)`,
}

type sealer struct {
	block cipher.Block
	mac   []byte
	salt  []byte
}

func newSealer(key string, rounds int) sealer {
	salt := bytes.Repeat([]byte{0x5a}, saltSize)
	masked := bytes.Repeat([]byte{0x5a ^ 0x3a}, saltSize)
	k, err := pbkdf2.Key(sha512.New, key, salt, rounds, 32)
	if err != nil {
		panic(err)
	}
	mac, err := pbkdf2.Key(sha512.New, string(k), masked, 2, 32)
	if err != nil {
		panic(err)
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		panic(err)
	}
	return sealer{block: block, mac: mac, salt: salt}
}

func (s sealer) page(plain []byte, pgno uint32) []byte {
	out := bytes.Clone(plain)
	off := 0
	if pgno == 1 {
		off = saltSize
		copy(out, s.salt)
	}
	end := pageSize - reserve
	iv := bytes.Repeat([]byte{byte(pgno)}, aes.BlockSize)
	cipher.NewCBCEncrypter(s.block, iv).CryptBlocks(out[off:end], plain[off:end])
	copy(out[end:], iv)
	m := hmac.New(sha512.New, s.mac)
	m.Write(out[off : end+aes.BlockSize])
	m.Write(binary.LittleEndian.AppendUint32(nil, pgno))
	copy(out[end+aes.BlockSize:], m.Sum(nil))
	return out
}

func EncryptPage(plain []byte, pgno uint32, key string, rounds int) []byte {
	return newSealer(key, rounds).page(plain, pgno)
}

// ! Create writes dir/master.db, encrypted as rekordbox does, with rekordbox's tables and what the statements add.
func Create(t testing.TB, dir, key string, rounds int, statements ...string) string {
	t.Helper()
	plain := filepath.Join(t.TempDir(), "plain.db")
	if err := os.WriteFile(plain, emptyDB(), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range slices.Concat(schema, statements) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	s := newSealer(key, rounds)
	var sealed []byte
	for i := 0; i < len(b); i += pageSize {
		sealed = append(sealed, s.page(b[i:i+pageSize], uint32(i/pageSize+1))...)
	}
	file := filepath.Join(dir, "master.db")
	if err := os.WriteFile(file, sealed, 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}
