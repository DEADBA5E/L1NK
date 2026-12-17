package dbserver_test

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/session"
)

func TestSealed(t *testing.T) {
	// ! A session key and request captured from an OMNIS-DUO (fw 1.23) browsing L1NK.
	k, err := session.ParseKey("7823ae8a95a751391eb4b1d5b2f28aeb3ee8ff53808cd7b2f3ce1e96c74d0815 a92bd2a466e91798b75e3f67")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("Duo", func(t *testing.T) {
		wire, err := hex.DecodeString("14000000145386793e77d47ad7918be246b6fb8be5816b2b371400000014ffcf5ab9fea81f387925a5a0a3891820cb05edcd" +
			"1400000012faff4d0e37681780a6f4ebba85f4f9d9640a1400000011ff34819a3ee0f73af7b9958ce4fd16e20d1400000012fbc9d557a9d6" +
			"1d32eb83223d6e6fa493a6ac1400000014fccb52b28c0de5f8d108513581895c5b7e55ff671400000014fdcf5ab9650c3ccdb5b18147fd70" +
			"60994c11d4ad")
		if err != nil {
			t.Fatal(err)
		}
		got, err := dbserver.ReadSealedMessage(bytes.NewReader(wire), k)
		if err != nil {
			t.Fatal(err)
		}
		want := dbserver.Message{Args: []dbserver.Field{dbserver.Number(0x0b080401), dbserver.Number(0)}, TxID: 2, Type: 0x3007}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
	t.Run("RoundTrip", func(t *testing.T) {
		for _, msg := range []dbserver.Message{
			{Args: []dbserver.Field{dbserver.Number(uint32(dbserver.TypeRender)), dbserver.Number(7)}, TxID: 5, Type: dbserver.TypeAvailable},
			{TxID: 9, Type: dbserver.TypeFooter},
			{Args: []dbserver.Field{
				dbserver.Number(0), dbserver.Number(2), dbserver.Number(0x12), dbserver.String("￺ARTIST￻"),
				dbserver.Number(2), dbserver.String(""), dbserver.Number(0x81), dbserver.Blob([]byte{1, 2, 3}),
			}, TxID: 0x10d, Type: dbserver.TypeItem},
		} {
			wire, err := msg.AppendSealed(nil, k)
			if err != nil {
				t.Fatal(err)
			}
			got, err := dbserver.ReadSealedMessage(bytes.NewReader(wire), k)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, msg) {
				t.Fatalf("got %+v, want %+v", got, msg)
			}
		}
	})
}
