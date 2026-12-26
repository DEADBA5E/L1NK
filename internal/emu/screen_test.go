package emu

import "testing"

func TestScreen(t *testing.T) {
	t.Run("Find", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			seen Screen
			want string
		}{
			{name: "abbreviated", seen: Screen{{Text: "O.ARTIST"}}},
			{name: "beside-an-icon", seen: Screen{{Text: "Q ARTIST"}}, want: "Q ARTIST"},
			{name: "exact", seen: Screen{{Text: "O.ARTIST"}, {Text: "ARTIST"}}, want: "ARTIST"},
			{name: "lookalike", seen: Screen{{Text: "ART1ST"}}, want: "ART1ST"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got, _ := tc.seen.find("ARTIST"); got.Text != tc.want {
					t.Fatalf("found %q, want %q", got.Text, tc.want)
				}
			})
		}
	})
}
