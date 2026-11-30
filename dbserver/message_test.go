package dbserver_test

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"

	"github.com/DEADBA5E/L1NK/dbserver"
)

func TestMessage(t *testing.T) {
	t.Run("Wire", func(t *testing.T) {
		for _, tc := range []struct {
			hex  string
			msg  dbserver.Message
			name string
		}{
			{
				hex:  "11872349ae11fffffffe1000000f021400000002060611000000011100000014",
				msg:  dbserver.Message{Args: []dbserver.Field{dbserver.Number(1), dbserver.Number(0x14)}, TxID: 0xfffffffe, Type: dbserver.TypeSetup},
				name: "setup",
			},
			{
				hex:  "11872349ae110000010d1042010f001400000000",
				msg:  dbserver.Message{TxID: 0x10d, Type: dbserver.TypeFooter},
				name: "footer",
			},
			{
				hex: "11872349ae110000010d1041010f1014000000100606060206020606060606060606020611000000001100000002110000001226" +
					"00000009fffa004100520054004900530054fffb000011000000022600000001000011000000811100000000110000000011000000001100000000" +
					"110000000011000000001100000002260000000100001100000000",
				msg: dbserver.Message{Args: []dbserver.Field{
					dbserver.Number(0), dbserver.Number(2), dbserver.Number(0x12), dbserver.String("￺ARTIST￻"),
					dbserver.Number(2), dbserver.String(""), dbserver.Number(0x81), dbserver.Number(0),
					dbserver.Number(0), dbserver.Number(0), dbserver.Number(0), dbserver.Number(0),
					dbserver.Number(0), dbserver.Number(2), dbserver.String(""), dbserver.Number(0),
				}, TxID: 0x10d, Type: dbserver.TypeItem},
				name: "item",
			},
			{
				hex: "11872349ae11000001141040020f041400000004060606031100002003110000003211000000" + "00",
				msg: dbserver.Message{Args: []dbserver.Field{
					dbserver.Number(uint32(dbserver.TypeArtwork)), dbserver.Number(0x32), dbserver.Number(0), dbserver.Blob(nil),
				}, TxID: 0x114, Type: dbserver.TypeArtworkReply},
				name: "empty-blob",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				want, err := hex.DecodeString(tc.hex)
				if err != nil {
					t.Fatal(err)
				}
				if got := tc.msg.Append(nil); !bytes.Equal(got, want) {
					t.Fatalf("append\n got %x\nwant %x", got, want)
				}
				got, err := dbserver.ReadMessage(bytes.NewReader(want))
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, tc.msg) {
					t.Fatalf("read\n got %#v\nwant %#v", got, tc.msg)
				}
			})
		}
	})
	t.Run("Reject", func(t *testing.T) {
		for _, tc := range []struct {
			hex  string
			name string
		}{
			{hex: "1100000001", name: "magic"},
			{hex: "11872349ae11000000011000000f0314000000010611", name: "tags"},
			{hex: "11872349ae11000000011000000f0114000000010699", name: "kind"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, err := hex.DecodeString(tc.hex)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := dbserver.ReadMessage(bytes.NewReader(b)); err == nil {
					t.Fatal("no error")
				}
			})
		}
	})
}
