package session

import (
	"encoding/hex"
	"testing"
)

func TestSession(t *testing.T) {
	t.Run("Derive", func(t *testing.T) {
		secret := unhex(t, "0c93f4e71b4d0b4cd2165ed64b771caf6b6d052d8a90671a93ccf90f6c29670d")
		random := unhex(t, "16d501994ad9869c0ab564bd4b0e3b4fd3d398021b14ff227384b5d22f1b26f595f6d9c8f6dc4d7993173abd29c1d01935dfaad195dc66c054ac6e528bb59b9d")
		want := "a44403b08d00970b0b9331453422bd3fd81686c57a0e847b321b1514a3e9197f581cdb672a00ab7a21170267"
		k := Derive(secret, random[:32], random[32:])
		got := hex.EncodeToString(k.AES[:]) + hex.EncodeToString(k.Nonce[:])
		if got != want {
			t.Fatalf("Derive = %s, want %s", got, want)
		}
	})

	t.Run("ParseKey", func(t *testing.T) {
		aesHex := "da5fa55d740b200a7c8f47e8cade09adf11101a1b1e4de588824657adb4701ea"
		nonceHex := "05294440d8610506f19076c1"
		k, err := ParseKey(aesHex + "\n" + nonceHex + "\n")
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(k.AES[:]) != aesHex || hex.EncodeToString(k.Nonce[:]) != nonceHex {
			t.Fatalf("round-trip mismatch: %x %x", k.AES, k.Nonce)
		}
		for _, bad := range []string{"", aesHex, aesHex + " 00", "zz " + nonceHex} {
			if _, err := ParseKey(bad); err == nil {
				t.Fatalf("ParseKey(%q) accepted bad input", bad)
			}
		}
	})

	t.Run("Crypt", func(t *testing.T) {
		var k Key
		copy(k.AES[:], unhex(t, "da5fa55d740b200a7c8f47e8cade09adf11101a1b1e4de588824657adb4701ea"))
		copy(k.Nonce[:], unhex(t, "05294440d8610506f19076c1"))
		ct := unhex(t, "6b924604fce437b1fb1a9e9f36ad8f3e1683d4b12662deeabadd0f5eb15dd0ae36acc29e917240eb09c7f1bb761a03ff")
		want := "5173707431576d4a4f4c104f4d4e49532d44554f000000000000000000000001000b00003cbe9a03a2c1bab552909a14"
		out := make([]byte, len(ct))
		if err := k.Crypt(out, ct); err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(out) != want {
			t.Fatalf("Crypt = %x, want %s", out, want)
		}
	})
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
