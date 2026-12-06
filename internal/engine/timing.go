package engine

import (
	"fmt"
	"os"
	"sync"
	"time"
)

// debugTimingEnv is the environment variable that turns on the load-path timing
// trace. Set to any non-empty value, the engine prints one stderr line per launch
// milestone with the elapsed milliseconds since launch; unset, it prints nothing.
// It follows the NYALA_* environment convention the rest of the project uses for
// diagnostic switches.
const debugTimingEnv = "NYALA_DEBUG_TIMING"

// The load-path milestone labels are kept exact so debug output does not drift.
// labelRemoteAttached follows labelProcessSpawned only on a remote attach, where
// the mark carries the launch-only controls the remote browser fixed itself.
const (
	labelProcessSpawned    = "process spawned"
	labelRemoteAttached    = "remote attach, launch-only controls unavailable"
	labelScreencastStarted = "screencast started"
	labelFirstFrame        = "first frame emitted"
	labelFirstText         = "first text published"
)

// loadTimer traces the launch to first-frame to first-text load path when
// NYALA_DEBUG_TIMING is set. Armed, every milestone reports the milliseconds
// elapsed since launch. A nil *loadTimer is a disabled timer whose methods
// perform no clock read.
type loadTimer struct {
	start time.Time // launch instant elapsed spans measure from
	frame sync.Once // guards the one-shot first-frame milestone
	text  sync.Once // guards the one-shot first-text milestone
}

// newLoadTimer returns a loadTimer armed at now when NYALA_DEBUG_TIMING is set,
// or nil otherwise.
func newLoadTimer() *loadTimer {
	if os.Getenv(debugTimingEnv) == "" {
		return nil
	}
	return &loadTimer{start: time.Now()}
}

// mark prints the milestone's elapsed milliseconds when debug timing is enabled.
// It does nothing on a nil timer.
func (t *loadTimer) mark(label string) {
	if t == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "nyala timing: %s +%.1fms\n", label, msSince(t.start))
}

// markFrame marks the first-frame-emitted milestone once, then does nothing on
// later frames or a nil timer, so the frame loop can call it every frame.
func (t *loadTimer) markFrame() {
	if t == nil {
		return
	}
	t.frame.Do(func() { t.mark(labelFirstFrame) })
}

// markText marks the first-text-published milestone once, then does nothing on
// later publishes or a nil timer, so the snapshot goroutine can call it on
// every publish.
func (t *loadTimer) markText() {
	if t == nil {
		return
	}
	t.text.Do(func() { t.mark(labelFirstText) })
}
