package feed

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/cockroachdb/errors"
)

const (
	analysisTimeout = 2 * time.Second
	hotCues         = 8
	menuAnalysis    = 8
	pqtzBeat        = 8
	pqtzHeader      = 24
	replyBeat       = 16
	replyCue        = 0x38
	replyGrid       = 20
	replyLength     = 4
	replyLoopCue    = 2
	sectionHeader   = 12
)

type analysis struct {
	cues     []Cue
	grid     []gridBeat
	waveform []byte
}

type gridBeat struct {
	at    uint32
	bar   byte
	tempo float64
}

func newGridBeat(bar, tempo uint16, at uint32) gridBeat {
	return gridBeat{at: at, bar: byte(bar), tempo: float64(tempo) / 100}
}

type Cue struct {
	Beat  uint32 `json:"beat,omitempty"`
	Color string `json:"color,omitempty"`
	End   int    `json:"end,omitempty"`
	Hot   string `json:"hot,omitempty"`
	Name  string `json:"name,omitempty"`
	Time  int    `json:"time"`
}

func hotCueLetter(slot int) string {
	if slot < 1 || slot > hotCues {
		return ""
	}
	return string(rune('A' + slot - 1))
}

func rgbHex(rgb [3]byte) string { return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]) }

// ! nearestBeat counts from 1, as players do, and is 0 without a beat grid.
func nearestBeat(grid []gridBeat, ms int) uint32 {
	if len(grid) == 0 {
		return 0
	}
	at := uint32(max(ms, 0))
	i, _ := slices.BinarySearchFunc(grid, at, func(b gridBeat, at uint32) int { return cmp.Compare(b.at, at) })
	if i == len(grid) || i > 0 && at-grid[i-1].at < grid[i].at-at {
		i--
	}
	return uint32(i + 1)
}

func gridTime(grid []gridBeat, beat uint32) int {
	if beat == 0 || int(beat) > len(grid) {
		return 0
	}
	return int(grid[beat-1].at)
}

func onGrid(cues []Cue, grid []gridBeat) []Cue {
	for i := range cues {
		cues[i].Beat = nearestBeat(grid, cues[i].Time)
	}
	slices.SortStableFunc(cues, func(a, b Cue) int { return cmp.Compare(a.Time, b.Time) })
	return cues
}

func (a *analysis) section(tag []byte) {
	be := binary.BigEndian
	switch name := string(tag[:4]); {
	case name == "PQTZ" && a.grid == nil && len(tag) >= pqtzHeader:
		for beat := range slices.Chunk(tag[pqtzHeader:], pqtzBeat) {
			if len(beat) == pqtzBeat {
				a.grid = append(a.grid, newGridBeat(be.Uint16(beat), be.Uint16(beat[2:]), be.Uint32(beat[4:])))
			}
		}
	case name == colorPreview || name == bluePreview && a.waveform == nil:
		if w := waveform(tag); w != nil {
			a.waveform = w
		}
	}
}

func (a *analysis) sections(b []byte) {
	be := binary.BigEndian
	if len(b) < sectionHeader || string(b[:4]) != "PMAI" {
		return
	}
	for off := uint64(be.Uint32(b[4:])); off+sectionHeader <= uint64(len(b)); {
		size := uint64(be.Uint32(b[off+8:]))
		if size < sectionHeader || off+size > uint64(len(b)) {
			return
		}
		a.section(b[off : off+size])
		off += size
	}
}

func exportAnalysis(fsys fs.FS, name string) (analysis, error) {
	base := strings.TrimPrefix(strings.TrimSuffix(path.Clean(name), ".DAT"), "/")
	var a analysis
	var files []cdb.AnalysisFile
	for _, kind := range []string{"DAT", "EXT"} {
		b, err := fs.ReadFile(fsys, base+"."+kind)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return a, errors.Wrap(err, "feed: analysis")
		}
		files = append(files, cdb.AnalysisFile{Data: b, Kind: kind})
		a.sections(b)
	}
	for _, c := range anlz.Cues(files) {
		cue := Cue{Time: int(*c.TimeMs)}
		if c.HotCue != nil {
			cue.Hot = hotCueLetter(int(cdb.HotCueSlot(*c.HotCue)))
			if rgb, ok := cdb.CueColor(c.HotCueColor()); ok {
				cue.Color = rgbHex(rgb)
			}
		}
		if c.LoopTimeMs != nil {
			cue.End = int(*c.LoopTimeMs)
		}
		if c.Comment != nil {
			cue.Name = *c.Comment
		}
		a.cues = append(a.cues, cue)
	}
	a.cues = onGrid(a.cues, a.grid)
	return a, nil
}

func replyBlob(msgs []dbserver.Message, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	for _, m := range msgs {
		if len(m.Args) > 3 {
			return m.Args[3].Blob, nil
		}
	}
	return nil, nil
}

func parseReplyGrid(b []byte) []gridBeat {
	if len(b) < replyGrid {
		return nil
	}
	le := binary.LittleEndian
	var grid []gridBeat
	for beat := range slices.Chunk(b[replyGrid:], replyBeat) {
		if len(beat) >= 8 {
			grid = append(grid, newGridBeat(le.Uint16(beat), le.Uint16(beat[2:]), le.Uint32(beat[4:])))
		}
	}
	return grid
}

func parseReplyCues(b []byte) []Cue {
	const end, kind, slot, time = 0x10, 0x06, 0x04, 0x0c
	const size, text = replyCue + 0x10, replyCue + 0x12
	le := binary.LittleEndian
	var cues []Cue
	for len(b) >= replyCue {
		n := int64(le.Uint32(b))
		if n < replyCue || n > int64(len(b)) {
			break
		}
		e := b[:n]
		b = b[n:]
		if e[kind] == 0 {
			continue
		}
		cue := Cue{Hot: hotCueLetter(int(e[slot])), Time: int(le.Uint32(e[time:]))}
		if e[kind] == replyLoopCue {
			cue.End = int(le.Uint32(e[end:]))
		}
		if len(e) >= text {
			comment := int(le.Uint16(e[size:]))
			if text+comment <= len(e) {
				units := make([]uint16, comment/2)
				for i := range units {
					units[i] = le.Uint16(e[text+2*i:])
				}
				cue.Name = strings.TrimRight(string(utf16.Decode(units)), "\x00")
			}
			if rgb := text + comment + 5; cue.Hot != "" && rgb+3 <= len(e) {
				if c := [3]byte(e[rgb:]); c != [3]byte{} {
					cue.Color = rgbHex(c)
				}
			}
		}
		cues = append(cues, cue)
	}
	return cues
}

// ! dbAnalysis gives up early, because players from before the CDJ-2000NXS2 don't know the requests for named cues and
// ! color waveforms. It returns what it has by then.
func dbAnalysis(c *dbserver.Client, device byte, k Key) (analysis, error) {
	stop := time.AfterFunc(analysisTimeout, func() { _ = c.Close() })
	defer stop.Stop()
	var a analysis
	rmst, track := dbserver.Number(dbserver.Rmst(device, menuAnalysis, k.Slot, trackTypeAudio)), dbserver.Number(k.Track)
	b, err := replyBlob(c.Request(dbserver.TypeBeatGrid, rmst, track))
	if err != nil {
		return a, errors.Wrap(err, "feed: beat grid")
	}
	a.grid = parseReplyGrid(b)
	if b, err = replyBlob(c.Request(dbserver.TypeCuesNXS2, rmst, track, dbserver.Number(0))); err != nil {
		return a, errors.Wrap(err, "feed: cues")
	}
	a.cues = onGrid(parseReplyCues(b), a.grid)
	for _, tag := range [][2]string{{colorPreview, "EXT"}, {bluePreview, "DAT"}} {
		b, err := replyBlob(c.Request(dbserver.TypeAnlzTag, rmst, track, fourCC(tag[0]), fourCC(tag[1])))
		if err != nil {
			return a, errors.Wrap(err, "feed: waveform")
		}
		if len(b) > replyLength {
			a.waveform = waveform(b[replyLength:])
		}
		if a.waveform != nil {
			break
		}
	}
	return a, nil
}

func fourCC(s string) dbserver.Field {
	var b [4]byte
	copy(b[:], s)
	return dbserver.Number(binary.LittleEndian.Uint32(b[:]))
}
