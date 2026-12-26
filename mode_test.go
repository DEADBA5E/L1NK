package l1nk

import "testing"

func TestMode(t *testing.T) {
	t.Run("Check", func(t *testing.T) {
		for _, tc := range []struct {
			cabinet   string
			fails     bool
			mode      Mode
			name      string
			rekordbox bool
		}{
			{mode: "", name: "DefaultIsCDJ"},
			{mode: ModeCDJ, name: "CDJ"},
			{mode: ModeRekordbox, name: "Rekordbox", rekordbox: true},
			{cabinet: "cab", mode: ModeEncrypted, name: "Encrypted", rekordbox: true},
			{fails: true, mode: ModeEncrypted, name: "EncryptedNeedsCabinet", rekordbox: true},
			{cabinet: "cab", fails: true, mode: ModeCDJ, name: "CDJRejectsCabinet"},
			{cabinet: "cab", fails: true, mode: ModeRekordbox, name: "RekordboxRejectsCabinet", rekordbox: true},
			{fails: true, mode: "rb", name: "Unknown"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := tc.mode.check(tc.cabinet); (err != nil) != tc.fails {
					t.Errorf("check(%q) = %v", tc.cabinet, err)
				}
				if tc.mode.rekordbox() != tc.rekordbox {
					t.Errorf("rekordbox() = %v", !tc.rekordbox)
				}
			})
		}
	})
	t.Run("JoinsAsRekordbox", func(t *testing.T) {
		for _, tc := range []struct {
			mode   Mode
			name   string
			number byte
			want   bool
		}{
			{mode: ModeCDJ, name: "link", number: 0x12},
			{mode: ModeCDJ, name: "wlan", number: 0x29, want: true},
			{mode: ModeRekordbox, name: "rekordbox", number: 0x29, want: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := tc.mode.joinsAsRekordbox(tc.number); got != tc.want {
					t.Errorf("joinsAsRekordbox(%d) = %v", tc.number, got)
				}
			})
		}
	})
}
