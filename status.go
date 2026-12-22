package l1nk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	BeatPort       = 50001
	beatSize       = 0x60
	flagMaster     = 0x20
	flagOnAir      = 0x08
	flagPlay       = 0x40
	flagSync       = 0x10
	noBPM          = 0xffff
	noBeat         = 0xffffffff
	pitchUnity     = 0x100000
	statusExtended = 0xa7
	typeBeat       = 0x28
)

type Observer interface {
	Beat(Beat)
	Device(Device)
	Status(PlayerStatus)
}

type PlayerStatus struct {
	BPM       float64
	Beat      uint32
	BeatInBar byte
	Extended  bool
	Master    bool
	Model     string
	OnAir     bool
	Pitch     float64
	Play      byte
	Player    byte
	Playing   bool
	Slot      byte
	Source    byte
	Sync      bool
	Track     uint32
	TrackType byte
}

func ParseStatus(packet []byte) (PlayerStatus, bool) {
	if len(packet) < 0x80 || string(packet[:10]) != packetMagic || packet[10] != typeStatusCDJ {
		return PlayerStatus{}, false
	}
	s := PlayerStatus{
		Model: name(packet[0x0b:0x1f]), Play: packet[0x7b], Player: packet[0x21], Slot: packet[0x29], Source: packet[0x28],
		Track: binary.BigEndian.Uint32(packet[0x2c:]), TrackType: packet[0x2a],
	}
	if len(packet) < statusExtended {
		return s, true
	}
	flags := packet[0x89]
	s.Extended = true
	s.Master, s.OnAir, s.Playing, s.Sync = flags&flagMaster != 0, flags&flagOnAir != 0, flags&flagPlay != 0, flags&flagSync != 0
	s.Pitch = pitch(binary.BigEndian.Uint32(packet[0x8c:]))
	if bpm := binary.BigEndian.Uint16(packet[0x92:]); bpm != noBPM {
		s.BPM = float64(bpm) / 100
	}
	if beat := binary.BigEndian.Uint32(packet[0xa0:]); beat != noBeat {
		s.Beat, s.BeatInBar = beat, packet[0xa6]
	}
	return s, true
}

func (s PlayerStatus) Tempo() float64 { return s.BPM * (1 + s.Pitch/100) }

func (s PlayerStatus) String() string {
	return fmt.Sprintf("player %d track %d from %d slot %d play %#x", s.Player, s.Track, s.Source, s.Slot, s.Play)
}

type Beat struct {
	BPM       float64
	BeatInBar byte
	Model     string
	Next      time.Duration
	Pitch     float64
	Player    byte
}

func ParseBeat(packet []byte) (Beat, bool) {
	if len(packet) < beatSize || string(packet[:10]) != packetMagic || packet[10] != typeBeat {
		return Beat{}, false
	}
	return Beat{
		BPM: float64(binary.BigEndian.Uint16(packet[0x5a:])) / 100, BeatInBar: packet[0x5c], Model: name(packet[0x0b:0x1f]),
		Next: time.Duration(binary.BigEndian.Uint32(packet[0x24:])) * time.Millisecond, Pitch: pitch(binary.BigEndian.Uint32(packet[0x54:])),
		Player: packet[0x21],
	}, true
}

func (b Beat) Tempo() float64 { return b.BPM * (1 + b.Pitch/100) }

func pitch(raw uint32) float64 {
	return math.Round((float64(raw)-pitchUnity)*10000/pitchUnity) / 100
}

func name(b []byte) string {
	return strings.TrimSpace(string(bytes.TrimRight(b, "\x00")))
}
