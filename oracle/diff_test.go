package oracle_test

import (
	"testing"

	"github.com/DEADBA5E/L1NK/oracle"
)

func TestDiff(t *testing.T) {
	t.Run("Records", func(t *testing.T) {
		row := func(id float64, title string) []any { return []any{0.0, id, 2.0, title} }
		for _, tc := range []struct {
			diffs   int
			excused int
			got     oracle.Record
			name    string
			want    oracle.Record
		}{
			{
				got:  oracle.Record{Items: [][]any{row(1, "A"), row(2, "B")}, Request: "0x001002"},
				name: "equal",
				want: oracle.Record{Items: [][]any{row(1, "A"), row(2, "B")}, Request: "0x001002"},
			},
			{
				diffs: 1,
				got:   oracle.Record{Items: [][]any{row(2, "B"), row(1, "A")}, Request: "0x001002"},
				name:  "reordered",
				want:  oracle.Record{Items: [][]any{row(1, "A"), row(2, "B")}, Request: "0x001002"},
			},
			{
				excused: 1,
				got:     oracle.Record{Args: []any{0.0, 1.0}, Items: [][]any{row(2, "Same"), row(1, "Same")}, Request: "0x001004"},
				name:    "tie-excused",
				want:    oracle.Record{Args: []any{0.0, 1.0}, Items: [][]any{row(1, "Same"), row(2, "Same")}, Request: "0x001004"},
			},
			{
				diffs: 1,
				got:   oracle.Record{Args: []any{0.0, 0.0}, Items: [][]any{row(2, "Same"), row(1, "Same")}, Request: "0x001004"},
				name:  "tie-in-default-order",
				want:  oracle.Record{Args: []any{0.0, 0.0}, Items: [][]any{row(1, "Same"), row(2, "Same")}, Request: "0x001004"},
			},
			{
				diffs: 1,
				got:   oracle.Record{Items: [][]any{row(2, "Same"), row(1, "Same")}, Replies: [][]any{{1.0}}, Request: "0x001004"},
				name:  "tie-with-changed-reply",
				want:  oracle.Record{Items: [][]any{row(1, "Same"), row(2, "Same")}, Request: "0x001004"},
			},
			{
				diffs: 1,
				name:  "missing",
				want:  oracle.Record{Args: []any{1.0}, Request: "0x001002"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := []oracle.Record{tc.got}
				if tc.got.Request == "" {
					got = nil
				}
				diffs, excused := oracle.Diff([]oracle.Record{tc.want}, got)
				if len(diffs) != tc.diffs || len(excused) != tc.excused {
					t.Fatalf("%d differences %v, %d known %v", len(diffs), diffs, len(excused), excused)
				}
			})
		}
	})
}
