package export

import (
	"slices"
	"testing"

	"github.com/DEADBA5E/L1NK/masterdb"
)

func TestHistory(t *testing.T) {
	t.Run("Number", func(t *testing.T) {
		for _, tc := range []struct {
			ids  []uint32
			name string
			want []masterdb.History
		}{
			{name: "none"},
			{ids: []uint32{2, 7, 1}, name: "newest-first", want: []masterdb.History{{ID: 7, Seq: 3}, {ID: 2, Seq: 2}, {ID: 1, Seq: 1}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var got []masterdb.History
				for _, id := range tc.ids {
					got = append(got, masterdb.History{ID: id})
				}
				numberHistories(got)
				if !slices.Equal(got, tc.want) {
					t.Fatalf("%+v, want %+v", got, tc.want)
				}
			})
		}
	})
}
