package library

import (
	"sync"

	"github.com/DEADBA5E/DEADBEA7/audio/m4a"
	"github.com/DEADBA5E/DEADBEA7/pipeline"
	"github.com/DEADBA5E/DEADBEA7/waveform"
	"github.com/cockroachdb/errors"
)

type Waveforms int

const (
	WaveformsAuto Waveforms = iota
	WaveformsLibrary
	WaveformsGenerate
)

var waveformTags = map[string][]string{
	"2EX": {"PWV6", "PWV7", "PWVC"},
	"DAT": {"PWAV", "PWV2"},
	"EXT": {"PWV3", "PWV4", "PWV5"},
}

type Generator interface {
	Waveforms(path string) (map[string][]byte, error)
}

type DEADBEA7 struct{}

// ! DEADBEA7 decodes a track and runs DEADBEA7's port of rekordbox's waveform analysis,
// ! which needs none of rekordbox's model weights and matches its tags byte for byte.
func (DEADBEA7) Waveforms(path string) (map[string][]byte, error) {
	d, err := pipeline.Decode(path, m4a.DefaultBackend())
	if err != nil {
		return nil, errors.Wrap(err, "library: decode")
	}
	l, r := d.Fed()
	w, err := waveform.Analyze(waveform.Input{Channels: d.Legacy.Channels, L: l, R: r, ReaderSR: d.ReaderSR, SR: d.Legacy.SR})
	if err != nil {
		return nil, errors.Wrap(err, "library: waveform")
	}
	return w.Tags(), nil
}

type generated struct {
	err  error
	once sync.Once
	tags map[string][]byte
}

func (l *Library) generated(id uint32, path string) (map[string][]byte, error) {
	l.mu.Lock()
	if l.cache == nil {
		l.cache = map[uint32]*generated{}
	}
	g, ok := l.cache[id]
	if !ok {
		g = &generated{}
		l.cache[id] = g
	}
	l.mu.Unlock()
	g.once.Do(func() { g.tags, g.err = l.Generator.Waveforms(path) })
	return g.tags, g.err
}

func (l *Library) overlay(id uint32, path, ext string, tags map[string][]byte, fileErr error) (map[string][]byte, error) {
	names := waveformTags[ext]
	if l.Generator == nil || l.Waveforms == WaveformsLibrary || len(names) == 0 || path == "" {
		return tags, fileErr
	}
	needed := l.Waveforms == WaveformsGenerate || fileErr != nil
	for _, n := range names {
		if _, ok := tags[n]; !ok {
			needed = true
		}
	}
	if !needed {
		return tags, fileErr
	}
	gen, err := l.generated(id, path)
	if err != nil {
		return tags, errors.CombineErrors(fileErr, err)
	}
	out := make(map[string][]byte, len(tags)+len(names))
	for k, v := range tags {
		out[k] = v
	}
	for _, n := range names {
		if _, ok := out[n]; !ok || l.Waveforms == WaveformsGenerate {
			out[n] = gen[n]
		}
	}
	return out, nil
}
