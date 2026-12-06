package engine

import (
	"errors"
	"image/color"
	"reflect"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
)

// errSnapshot is the canned snapshot-read failure the holdDecision tests feed,
// standing in for a real in-page text-walk read error. No browser involved.
var errSnapshot = errors.New("snapshot read failed")

// decodedRuns is the freshly decoded text, the "current snapshot" set. A held
// frame must never emit this set.
var decodedRuns = []render.GlyphRun{
	{Col: 0, Row: 0, Text: "now", FG: color.RGBA{R: 255, A: 255}},
}

// priorRuns is the last-matched text from an earlier successful frame. The hold
// case emits this set.
var priorRuns = []render.GlyphRun{
	{Col: 1, Row: 2, Text: "before", FG: color.RGBA{G: 255, A: 255}},
}

func TestHoldDecision(t *testing.T) {
	start := time.Unix(100, 0)
	cases := []struct {
		name         string
		snapshotErr  error
		decoded      []render.GlyphRun
		lastMatched  []render.GlyphRun
		failingSince time.Time
		now          time.Time
		wantEmit     []render.GlyphRun
		wantLast     []render.GlyphRun
		wantFailing  time.Time
	}{
		{
			name:         "success emits decoded and resets clock",
			decoded:      decodedRuns,
			lastMatched:  priorRuns,
			failingSince: start,
			now:          start,
			wantEmit:     decodedRuns,
			wantLast:     decodedRuns,
		},
		{
			name:        "first failure holds prior and starts clock",
			snapshotErr: errSnapshot,
			lastMatched: priorRuns,
			now:         start,
			wantEmit:    priorRuns,
			wantLast:    priorRuns,
			wantFailing: start,
		},
		{
			name:         "within inclusive bound holds prior",
			snapshotErr:  errSnapshot,
			lastMatched:  priorRuns,
			failingSince: start,
			now:          start.Add(holdStalenessLimit),
			wantEmit:     priorRuns,
			wantLast:     priorRuns,
			wantFailing:  start,
		},
		{
			name:         "past bound drops to bitmap-only",
			snapshotErr:  errSnapshot,
			lastMatched:  priorRuns,
			failingSince: start,
			now:          start.Add(holdStalenessLimit + time.Millisecond),
			wantFailing:  start,
		},
		{
			name:        "first failure with no prior emits bitmap-only",
			snapshotErr: errSnapshot,
			now:         start,
			wantFailing: start,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			emit, last, failing := holdDecision(c.snapshotErr, c.decoded, c.lastMatched, c.failingSince, c.now)
			if !reflect.DeepEqual(emit, c.wantEmit) {
				t.Errorf("emit = %v, want %v", emit, c.wantEmit)
			}
			if !reflect.DeepEqual(last, c.wantLast) {
				t.Errorf("last-matched = %v, want %v", last, c.wantLast)
			}
			if !failing.Equal(c.wantFailing) {
				t.Errorf("failingSince = %v, want %v", failing, c.wantFailing)
			}
		})
	}
}
