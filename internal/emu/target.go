package emu

type area struct{ bottom, left, right, top int }

type key struct{ bit, offset int }

type point struct{ x, y int }

// ! Target is one player on one firmware: its profile in the emulator, how L1NK joins it, the column headers
// ! that sort its tracks, the device numbers it opens sources on, and where its controls are.
type Target struct {
	Columns []string
	Mode    string
	Model   string
	Numbers []byte
	buttons map[string]key
	headers area
	home    point
	knob    int
	rows    area
	sidebar area
}

func cdj3000(model string) Target {
	return Target{
		Columns: []string{"BPM", "KEY", "TRACK"}, Mode: "cdj", Model: model, Numbers: []byte{17, 18, 41, 42, 43, 44},
		buttons: map[string]key{
			"back": {bit: 0, offset: 0x0b}, "browse": {bit: 1, offset: 0x0a}, "cue": {bit: 1, offset: 0x05}, "play": {bit: 0, offset: 0x05},
			"playlist": {bit: 3, offset: 0x0a}, "push": {bit: 4, offset: 0x0b}, "source": {bit: 0, offset: 0x0a},
		},
		headers: area{bottom: 190, left: 92, right: 1280, top: 134},
		knob:    0x0e,
		rows:    area{bottom: 660, left: 92, right: 1280, top: 194},
		sidebar: area{bottom: 668, left: 0, right: 92, top: 134},
	}
}

func omnisDuo(model string) Target {
	return Target{
		Columns: []string{"BPM", "TRACK"}, Mode: "rekordbox", Model: model, Numbers: []byte{41, 42, 43, 44},
		buttons: map[string]key{"load1": {bit: 5, offset: 0x4f}, "load2": {bit: 4, offset: 0x4f}},
		headers: area{bottom: 210, left: 220, right: 1152, top: 166},
		home:    point{x: 160, y: 132},
		knob:    0x4c,
		rows:    area{bottom: 638, left: 220, right: 1152, top: 212},
		sidebar: area{bottom: 640, left: 128, right: 220, top: 212},
	}
}

// ! CDJ3000Aux is a second firmware to compare with, 3.30, which was recalled: replace it with a later one.
var (
	CDJ3000      = cdj3000("cdj3000v322")
	CDJ3000Aux   = cdj3000("cdj3000v330")
	OmnisDuov123 = omnisDuo("omnisduov123")
	OmnisDuov200 = omnisDuo("omnisduo")
)
