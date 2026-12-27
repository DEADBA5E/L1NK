package masterdb

import cdb "github.com/DEADBA5E/CDB"

// ! CueOf is a CDB cue as a rekordbox collection has it. CDB doesn't keep MPEG frames, which are -1 when unknown.
func CueOf(trackID, id uint32, c cdb.Cue) Cue {
	out := Cue{
		Color: -1, Comment: value(c.Comment), ContentID: trackID, ID: id, InMsec: int(value(c.TimeMs)),
		Kind: int(cdb.HotCueNumber(cdb.HotCueSlot(value(c.HotCue)))), OutFrame: -1, OutMpegAbs: -1, OutMpegFrame: -1, OutMsec: -1,
	}
	if out.Kind == 0 {
		out.Color = int(value(c.ColorID)) - 1
	} else {
		out.ColorTableIndex = int(c.HotCueColor())
	}
	if c.LoopTimeMs != nil {
		out.OutMsec = int(*c.LoopTimeMs)
	}
	return out
}

func value[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
