package catalog

import (
	"context"
	"sync"

	"github.com/DEADBA5E/DEADBEA7/assets"
	"github.com/DEADBA5E/DEADBEA7/beat/grid"
	"github.com/DEADBA5E/DEADBEA7/key"
	"github.com/DEADBA5E/DEADBEA7/pipeline"
	"github.com/cockroachdb/errors"
)

type Analysis struct {
	BPM  int
	Cues []Cue
	Key  string
	Tags map[string][]byte
}

type Analyzer interface {
	Analyze(ctx context.Context, path string) (*Analysis, error)
}

type DEADBEA7 struct {
	Assets string
	engine *pipeline.Engine
	err    error
	once   sync.Once
}

func (d *DEADBEA7) Analyze(ctx context.Context, path string) (*Analysis, error) {
	d.once.Do(func() {
		if d.Assets == "" {
			d.err = errors.New("catalog: DEADBEA7 needs an exported asset directory")
			return
		}
		pack := assets.OpenDir(d.Assets)
		if d.err = pack.Verify(); d.err != nil {
			d.err = errors.Wrapf(d.err, "catalog: assets in %s", d.Assets)
			return
		}
		d.engine, d.err = pipeline.New(pack)
	})
	if d.err != nil {
		return nil, d.err
	}
	r, err := d.engine.File(ctx, path, pipeline.Options{})
	if err != nil {
		return nil, errors.Wrapf(err, "catalog: analyze %s", path)
	}
	a := &Analysis{BPM: int(r.BPM), Tags: map[string][]byte{"PQT2": grid.PQT2Tag(r.Beats, 1, 0, 0), "PQTZ": grid.PQTZTag(r.Beats)}}
	if r.Key != nil {
		a.Key = key.Name(r.Key.Key)
	}
	if r.Phrase != nil {
		a.Tags["PSSI"] = r.Phrase.PSSI()
	}
	if r.Waveform != nil {
		for n, t := range r.Waveform.Tags() {
			a.Tags[n] = t
		}
	}
	if r.Cue != nil {
		for _, c := range r.Cue.Rows {
			a.Cues = append(a.Cues, Cue{InFrame: c.InFrame, InMpegAbs: c.InMpegAbs, InMpegFrame: c.InMpegFrame, InMsec: c.InMsec, Kind: c.Kind})
		}
	}
	return a, nil
}
