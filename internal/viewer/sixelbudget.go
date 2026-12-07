package viewer

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"io"
	"math/bits"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
)

// sixelBudgetDefault leaves room below tmux's default 1 MiB input limit.
const sixelBudgetDefault = 900_000

// sixelBudgetRaised caps our per-image budget at 15 MiB. tmux 3.7 and later
// can sustain full-quality frames at the pacing floor with a large input
// buffer. Live tmux 3.7b consumed ~4 MB frames in about 230 ms.
const sixelBudgetRaised = 15 << 20

// sixelBudgetLegacyRate bounds the steady byte rate at about 5 MB/s on tmux
// 3.6.x. Larger frames can build a backlog in the host-facing output
// scheduler despite short write durations. A single idle redraw can exceed
// this rate target, but not the input buffer's hard limit.
const sixelBudgetLegacyRate = 1_500_000

// debugTimingEnv is the live timing control the budgeted Sixel path reads at
// configure time: set to any non-empty value, each budgeted frame reports its
// encoded byte size and active downscale factor on stderr. It is the same
// NYALA_DEBUG_TIMING switch the engine's load-milestone trace uses.
const debugTimingEnv = "NYALA_DEBUG_TIMING"

// sixelProbeInterval is how many budgeted frames pass before the encoder
// probes one ladder step weaker, so quality recovers once content calms down
// while steady state pays no double encode. Ten frames is about three
// seconds at the tmux emit pacing, so a scrolled text page climbs back to
// sharp soon after scrolling stops. The same count is the minimum length of
// the probe trial: the sharper factor survives only once the cadence has
// elapsed AND the stability window shows the writes flat or falling with
// every one inside the probe band. A window still rising at the cadence
// keeps the trial pending: live tmux 3.6a at the 300 ms floor ramped
// 30 -> 146 ms across the ten-frame trial, all inside the 180 ms band, so a
// cadence-only trial declared survival while tmux's buffer absorption still
// hid the saturation, the writes then climbed to 250-296 ms, the escalation
// backstop fired, and the ladder hunted on a cool-down cycle. No
// trial-length cap is needed: a ramp either stabilises (true survival) or
// crosses the band (immediate retreat in recordWrite).
const sixelProbeInterval = 10

// sixelSlowWriteStreak is how many consecutive slow writes must land before
// the ladder escalates one step, so a single stall (a host terminal hiccup, a
// one-off giant frame) does not blur the stream. A write is slow when its
// effective pacing interval (duration plus tmuxSixelWriteMargin) reaches the
// resolved pacing floor, that is a write of 200 ms or more at the 250/50
// values. The criterion is whether tmux ever idles between
// frames, not whether a write exceeds some multiple of the floor: a healthy
// drained pipe shows tiny writes (live tmux 3.7b at the floor: 33 ms mean,
// 40 ms max), while sustained writes near the floor mean tmux runs at exact
// capacity with zero slack, so backlog built during earlier bursts never
// drains and replays on quit (live tmux 3.6a under a 1.4x-floor threshold
// held ~215 ms writes at factor 2, under that threshold, and never drained
// its backlog). The same count is the number of post-escalation write
// samples recordWrite skips before a fresh streak can build, so backlog
// encoded at the pre-escalation factor cannot chain escalations.
const sixelSlowWriteStreak = 2

// sixelProbeWriteFraction bounds the weaker-quality probe: it fires only
// while the last measured write duration sits under this fraction of the
// resolved pacing floor (60 percent: 150 ms at the 250 ms floor, 180 ms at
// the legacy 300 ms floor), comfortably clear of the pacing-floor escalation
// threshold in recordWrite. The gap between the two bands is the hysteresis
// that keeps a system saturating at one factor from oscillating between it
// and the next sharper step. The same band judges a pending probe trial: any
// recorded write reaching it fails the trial immediately (recordWrite),
// because live tmux 3.6a showed tmux's buffers absorbing a failing sharper
// factor while writes ramped 20 -> 107 ms across the cadence without ever
// reaching the 200 ms escalation threshold, so the escalation streak blamed
// the next, sharper probe instead. probeBand carries the absolute value.
const sixelProbeWriteFraction = 0.6

// sixelProbeStabilityWindow is how many recent recorded writes the sharper
// probe inspects before it may fire: all must sit inside the probe band and
// they must not rise monotonically across the window. Steady-state jitter
// (18, 20, 19 ms) passes; a monotonic ramp (69, 83, 90 ms) is the signature
// of tmux buffering content the current pipe cannot sustain, so probing
// sharper mid-ramp would tip the accumulated queue.
const sixelProbeStabilityWindow = 3

// sixelProbeCooldown is how many budgeted frames the weaker-quality probe
// stays suppressed after a latency-driven ladder escalation or an episode
// resume, roughly ten seconds at the paced rate. A saturated pipe drains
// once the ladder steps, so the very next writes are tiny and would pass the
// probe band within the normal sixelProbeInterval cadence, re-sharpen the
// frame, re-saturate the pipe, and flap the ladder. Byte-budget escalations
// do not arm the cool-down: they carry no latency signal, so the plain
// cadence applies.
const sixelProbeCooldown = 40

// sixelDownscaleLadder preserves the raster extent while reducing detail.
// Steps beyond sixelMotionMaxIdx are only for the hard tmux parser limit.
var sixelDownscaleLadder = [...]float64{1, 1.5, 2, 3, 4, 8, 16, 32}

const sixelMotionMaxIdx = 4

// Direct-terminal Sixel motion adaptation targets a 30 fps ceiling (~33 ms per
// frame write) while keeping the full 256-colour palette. Writes comfortably
// below directSixelProbeBand (~20 ms) allow a sharper probe; idle motion snaps
// back to 1.0x native pixels after directSixelSettleDelay.
const (
	directSixelTargetWrite = 33 * time.Millisecond
	directSixelProbeBand   = 20 * time.Millisecond
	directSixelSettleDelay = 150 * time.Millisecond
)

// directSixelDownscaleLadder is the gentler motion ladder for direct Sixel
// terminals: 1080p/1440p stays at 1.0x whenever writes fit inside 33 ms, and
// ultrawide motion steps down only as little as needed while retaining all 256
// palette entries.
var directSixelDownscaleLadder = [...]float64{1, 1.25, 1.5, 2}

const directSixelMaxIdx = len(directSixelDownscaleLadder) - 1

// sixelBudget is the Sixel write-pressure and byte-budget state the viewer
// keeps across frames. Under tmux, limit > 0 enforces byte caps and pacing;
// on direct Sixel terminals, directAdaptive adapts the downscale ladder to
// keep writes within the 30 fps target with no byte cap. When both are off
// (default NewState, offline tests, diagnostics), the path pays one check.
type sixelBudget struct {
	limit          int  // tmux motion byte target; 0 disables byte budgeting
	hardLimit      int  // tmux maximum size of a complete DCS
	directAdaptive bool // direct-terminal 30 fps write-pressure adaptation
	idx            int  // motion ladder index, remembered across frames
	hasFrame       bool // a Sixel frame fits the current geometry and backend stint

	// minInterval is the resolved tmux Sixel pacing floor, written once at
	// configure time by resolveTmuxSixelMinInterval (250 ms on tmux 3.7 and
	// later, 300 ms below 3.7 or when the version is unknown) and read only
	// on the producer goroutine through floor(). The zero value (non-tmux
	// paths, directly constructed test states) falls back to
	// tmuxSixelMinInterval.
	minInterval time.Duration

	sinceProbe int // budgeted frames since the last weaker-quality probe

	// lastWriteDur is the most recent measured tmux Sixel frame write
	// duration, folded in through recordWrite on the producer goroutine. It
	// gates the weaker-quality probe. The zero value (no write measured yet)
	// leaves the probe free to fire, matching the pre-latency behaviour.
	lastWriteDur time.Duration

	// recentWrites holds the last sixelProbeStabilityWindow recorded write
	// durations, oldest first. The stability gate reads it before a sharper
	// probe may fire; an incomplete window (fresh state, or just after a
	// settle emit) leaves the probe free to fire.
	recentWrites []time.Duration

	// preProbeIdx is the ladder index the last fired sharper probe stepped
	// from. A failed trial retreats straight back to it instead of walking
	// the ladder through escalations.
	preProbeIdx int

	// slowStreak counts consecutive slow writes toward the latency
	// escalation; any write under the threshold resets it.
	slowStreak int

	// escalationSkips counts write samples still ignored after a ladder
	// escalation or probe retreat. Frames encoded at the previous factor are
	// in flight through the writer handoff, and tmux itself holds backlog
	// encoded at that factor, so the first write durations after the step
	// measure the old factor's cost. Counting them would chain escalations
	// before the new factor is ever observed (live tmux 3.6a stepped
	// 1.5 -> 4 within four frames). Any escalation or retreat arms it to
	// sixelSlowWriteStreak. It never filters the probe-band trial check:
	// that check runs only while a probe is pending, and a pending probe
	// cannot coexist with a fresh escalation (the band breach retreats it
	// first).
	escalationSkips int

	// probeCooldown is how many budgeted frames the weaker-quality probe
	// stays suppressed. A latency escalation and an episode resume arm it
	// to sixelProbeCooldown; each budgeted frame spends one.
	probeCooldown int

	// probePending marks a fired weaker-quality probe whose outcome is
	// undecided. Any recorded write reaching the probe band while pending
	// fails the trial: the ladder retreats to preProbeIdx and probing
	// switches off for the rest of the episode. Survival needs the full
	// sixelProbeInterval cadence AND a stable window (probeWindowStable):
	// writes flat or falling, all inside the band. A window still rising at
	// the cadence keeps the trial pending until it stabilises or breaches
	// the band; surviving keeps probing enabled.
	probePending bool

	// probesExhausted disables the weaker-quality probe for the remainder
	// of the motion episode once a sharper probe trial fails. The ladder
	// watched that factor fail, so re-testing it during sustained motion
	// only buys a saturation ramp per retry (live tmux 3.6a: factor 2 just
	// over capacity bred a ~15 s quality-breathing cycle). The settle emit
	// that ends the episode clears it, so the next episode probes afresh.
	probesExhausted bool

	// resumeIdx is the ladder index the last settle emit stepped down from.
	// The first budgeted frame of the next motion episode resumes there
	// instead of at index 0, so resuming motion does not re-run the whole
	// discovery cascade the previous episode already paid for (live tmux
	// 3.6a: 1 -> 1.5 -> 2 -> 3 with 400-535 ms writes after every settle).
	// Consuming it clears it.
	resumeIdx int

	buf       bytes.Buffer // reused whole-frame encode buffer the budget measures
	small     *image.RGBA  // reused downscale destination for generic image fallback
	fitted    *image.RGBA  // reused bucket-blur destination for RGBA inputs
	ycbcr     *image.YCbCr // reused bucket-blur destination for 4:2:0 YCbCr inputs
	settleImg *image.RGBA  // reused copy buffer for pooled or scratch-backed settle sources

	// lastImg retains the source of the last emitted frame if it was blurred.
	// A rejected frame does not replace the image on screen.
	lastImg image.Image

	// debug arms the per-frame stderr trace of the encoded byte size and the
	// active factor. It follows NYALA_DEBUG_TIMING, the existing live timing
	// control, resolved once at configure time.
	debug bool
}

// floor returns the resolved tmux Sixel pacing floor: the configure-time
// minInterval when one landed, otherwise the tmuxSixelMinInterval default,
// so non-tmux paths and directly constructed test states keep the 250 ms
// behaviour.
func (b *sixelBudget) floor() time.Duration {
	if b.minInterval > 0 {
		return b.minInterval
	}
	return tmuxSixelMinInterval
}

// active reports whether either tmux budgeting or direct Sixel motion
// adaptation is armed.
func (b *sixelBudget) active() bool {
	return b.limit > 0 || b.directAdaptive
}

// maxMotionIdx returns the highest motion-ladder index for the active mode.
func (b *sixelBudget) maxMotionIdx() int {
	if b.directAdaptive && b.limit == 0 {
		return directSixelMaxIdx
	}
	return sixelMotionMaxIdx
}

// factorAt returns the downscale factor at idx for the active mode.
func (b *sixelBudget) factorAt(idx int) float64 {
	if b.directAdaptive && b.limit == 0 {
		return directSixelDownscaleLadder[idx]
	}
	return sixelDownscaleLadder[idx]
}

// probeBand returns the write-duration ceiling of the probe machinery:
// directSixelProbeBand (~20 ms) on direct Sixel terminals, or
// sixelProbeWriteFraction of the resolved pacing floor under tmux (150 ms at
// the 250 ms floor, 180 ms at the legacy 300 ms floor). It gates firing a
// sharper probe and judges a pending trial.
func (b *sixelBudget) probeBand() time.Duration {
	if b.directAdaptive && b.limit == 0 {
		return directSixelProbeBand
	}
	return time.Duration(sixelProbeWriteFraction * float64(b.floor()))
}

// writeSlow reports whether write duration d exceeds the escalation threshold
// for the active mode.
func (b *sixelBudget) writeSlow(d time.Duration) bool {
	if b.directAdaptive && b.limit == 0 {
		return d >= directSixelTargetWrite
	}
	return d+tmuxSixelWriteMargin >= b.floor()
}

// recordWrite folds one measured tmux Sixel frame write duration into the
// ladder state. The write blocks at tmux's own read pace, so the duration is
// a direct consumption signal. While a sharper probe trial is pending, any
// write reaching the probe band fails the trial at once and retreats the
// ladder: tmux's buffers absorb a failing sharper factor, so live 3.6a
// writes ramped 20 -> 107 ms across a cadence without ever reaching the
// 200 ms escalation threshold, and waiting for the escalation streak blamed
// the next, sharper probe instead. The band check is never filtered by the
// post-step sample skip, which only follows a ladder step. Outside a trial,
// when the effective pacing interval (duration plus tmuxSixelWriteMargin)
// reaches the resolved pacing floor for sixelSlowWriteStreak
// consecutive writes, tmux never idles between frames, so the ladder
// escalates one step and arms the sixelProbeCooldown, trading one mild blur
// step for frame rate on a tmux running at exact capacity: the hard
// backstop for content that saturates a settled factor. A sub-threshold
// write resets the streak, and the duration also gates the weaker-quality
// probe in renderSixelBudgeted. The first escalationSkips samples after any
// escalation or retreat are ignored for the streak: they measure backlog
// encoded at the previous factor, so counting them would chain escalations
// before the new factor's true cost is observed. The producer goroutine
// calls this while folding in the writer's free-channel result, so the
// ladder state stays single-goroutine.
func (b *sixelBudget) recordWrite(d time.Duration) {
	b.lastWriteDur = d
	if len(b.recentWrites) == sixelProbeStabilityWindow {
		copy(b.recentWrites, b.recentWrites[1:])
		b.recentWrites[len(b.recentWrites)-1] = d
	} else {
		b.recentWrites = append(b.recentWrites, d)
	}
	if b.probePending && d >= b.probeBand() {
		b.retreatProbe()
		return
	}
	if b.escalationSkips > 0 {
		b.escalationSkips--
		return
	}
	if !b.writeSlow(d) {
		b.slowStreak = 0
		return
	}
	b.slowStreak++
	if b.slowStreak < sixelSlowWriteStreak {
		return
	}
	b.slowStreak = 0
	if b.idx < b.maxMotionIdx() {
		b.idx++
		b.sinceProbe = 0
		b.escalationSkips = sixelSlowWriteStreak
		b.probeCooldown = sixelProbeCooldown
	}
}

// retreatProbe fails the pending sharper-probe trial: the ladder steps
// straight back to the pre-probe index (never sharper than where the
// byte-budget loop has meanwhile settled) and probing switches off for the
// rest of the motion episode, because the ladder just watched that sharper
// factor fail and retrying it during sustained motion buys one saturation
// ramp per retry. The sample skip is armed too: the writes that follow
// measure backlog encoded at the failed sharper factor.
func (b *sixelBudget) retreatProbe() {
	b.probePending = false
	b.probesExhausted = true
	b.idx = max(b.idx, b.preProbeIdx)
	b.sinceProbe = 0
	b.slowStreak = 0
	b.escalationSkips = sixelSlowWriteStreak
}

// probeWindowStable reports whether the recent-write window clears the
// sharper probe's stability gate: every recorded write sits inside the probe
// band and, once the window is full, the writes do not rise
// monotonically. Steady-state jitter (18, 20, 19 ms) passes; a monotonic
// ramp (69, 83, 90 ms) means tmux is buffering content the pipe cannot
// sustain, so a sharper probe would tip the accumulated queue. An
// incomplete window passes the trend check, matching the fresh-state
// probe-free-to-fire behaviour. The same check judges a pending trial's
// survival in renderSixelBudgeted once the cadence has elapsed.
func (b *sixelBudget) probeWindowStable() bool {
	band := b.probeBand()
	for _, d := range b.recentWrites {
		if d >= band {
			return false
		}
	}
	if len(b.recentWrites) < sixelProbeStabilityWindow {
		return true
	}
	for i := 1; i < len(b.recentWrites); i++ {
		if b.recentWrites[i] <= b.recentWrites[i-1] {
			return true
		}
	}
	return false
}

// renderSixelBudgeted encodes one Sixel frame under the byte budget: it
// encodes at the remembered ladder factor, escalates the factor until the
// output fits, and skips the frame when even the ladder floor exceeds the
// hard limit. Extra steps for the hard limit apply only to this frame.
// A factor above 1 downscales the source and
// upscales it back to the exact input extent before encoding, so the DCS
// raster W;H is unchanged and the page keeps covering the full grid; the
// round trip acts as a blur that shortens the encoded output on noisy
// content. The first budgeted frame after a settle emit opens a new motion
// episode: the ladder resumes at the index the settle stepped down from, so
// resuming motion does not re-run the discovery cascade, and probing is
// freshly enabled behind the base cool-down. Every sixelProbeInterval frames
// it retries one step weaker so quality recovers when content calms down,
// but only while the episode has not exhausted its probes, only outside the
// post-escalation cool-down, and only when the stability gate passes: the
// last sixelProbeStabilityWindow recorded writes all inside the probe band
// with no monotonic rise, so a pipe that drained only because the ladder
// stepped, or one already ramping toward saturation, is not probed straight
// back into it. The fired probe is a judged trial: recordWrite retreats it
// on any band breach and silences probing until the next settle, while
// survival needs both the elapsed cadence and a stable window (writes flat
// or falling, all inside the band) and keeps probing enabled. A window
// still rising at the cadence keeps the trial pending; it either stabilises
// later (survival) or crosses the band (retreat), so no trial-length cap is
// needed. The whole frame lands in the reused scratch buffer first, so the
// caller sees one write.
func (s *State) renderSixelBudgeted(img image.Image, pooled bool, w io.Writer) error {
	b := &s.sixelBudget
	if b.resumeIdx > 0 {
		b.idx = max(b.idx, b.resumeIdx)
		b.resumeIdx = 0
		b.probeCooldown = sixelProbeCooldown
	}
	b.sinceProbe++
	if b.probePending && b.sinceProbe >= sixelProbeInterval && b.probeWindowStable() {
		b.probePending = false
	}
	if b.probeCooldown > 0 {
		b.probeCooldown--
	} else if !b.probesExhausted && b.idx > 0 && b.sinceProbe >= sixelProbeInterval &&
		b.lastWriteDur < b.probeBand() && b.probeWindowStable() {
		b.preProbeIdx = b.idx
		b.idx--
		b.sinceProbe = 0
		b.probePending = true
	}
	if b.directAdaptive && b.limit == 0 {
		return s.renderSixelDirectAdaptive(img, pooled, w)
	}
	buf := &b.buf
	idx := b.idx
	for ; ; idx++ {
		buf.Reset()
		if err := s.sixelEnc.Render(render.Frame{Img: s.sixelAtFactor(img, idx)}, buf); err != nil {
			return err
		}
		overMotion := buf.Len() > b.limit && idx < sixelMotionMaxIdx
		if idx == len(sixelDownscaleLadder)-1 || (!overMotion && !b.overHardLimit(buf.Len())) {
			break
		}
		if overMotion {
			b.idx = idx + 1
			b.sinceProbe = 0
			b.escalationSkips = sixelSlowWriteStreak
		}
	}
	if b.overHardLimit(buf.Len()) {
		return nil
	}
	if b.debug {
		fmt.Fprintf(os.Stderr, "nyala timing: sixel frame_bytes=%d downscale_factor=%g\n",
			buf.Len(), sixelDownscaleLadder[idx])
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return err
	}
	b.hasFrame = true
	if idx == 0 {
		b.lastImg = nil
	} else {
		b.lastImg = s.retainSettleSource(img, pooled)
	}
	return nil
}

// retainSettleSource keeps a stable copy of img for idle settle re-encoding.
// Non-pooled decoded frames (such as live JPEG YCbCr) are retained directly;
// pooled or scratch-backed frames copy into a reused RGBA buffer so zoomed
// motion avoids per-frame full-frame heap allocations.
func (s *State) retainSettleSource(img image.Image, pooled bool) image.Image {
	if !pooled && img != s.scratch.dst {
		return img
	}
	bounds := img.Bounds()
	dst := reuseRGBA(s.sixelBudget.settleImg, bounds.Dx(), bounds.Dy())
	s.sixelBudget.settleImg = dst
	draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Src)
	return dst
}

// renderSixelDirectAdaptive encodes one direct-terminal Sixel frame at the
// current write-pressure ladder index with zero byte caps and full 256-colour
// fidelity. At index 0 it writes directly into w with no intermediate buffer
// copy and no settle source retention. At indices > 0 it applies the gentle
// bucket-blur factor and retains the native 1.0x source for sharp settle once
// motion stops.
func (s *State) renderSixelDirectAdaptive(img image.Image, pooled bool, w io.Writer) error {
	b := &s.sixelBudget
	idx := b.idx
	src := s.sixelAtFactor(img, idx)
	if b.debug {
		buf := &b.buf
		buf.Reset()
		if err := s.sixelEnc.Render(render.Frame{Img: src}, buf); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "nyala timing: sixel direct frame_bytes=%d downscale_factor=%g\n",
			buf.Len(), b.factorAt(idx))
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
	} else {
		if err := s.sixelEnc.Render(render.Frame{Img: src}, w); err != nil {
			return err
		}
	}
	b.hasFrame = true
	if idx == 0 {
		b.lastImg = nil
		return nil
	}
	b.lastImg = s.retainSettleSource(img, pooled)
	return nil
}

// invalidateFrame drops the retained image and current presentation state
// after a resize or backend change. For direct Sixel adaptation, it also
// resets the motion ladder so a resize to a smaller window starts sharp at 1.0x.
func (b *sixelBudget) invalidateFrame() {
	b.hasFrame = false
	b.lastImg = nil
	b.buf.Reset()
	if b.directAdaptive && b.limit == 0 {
		b.idx = 0
		b.sinceProbe = 0
		b.slowStreak = 0
		b.escalationSkips = 0
		b.probeCooldown = 0
		b.probePending = false
		b.probesExhausted = false
		b.preProbeIdx = 0
		b.resumeIdx = 0
		b.recentWrites = b.recentWrites[:0]
	}
}

// sixelSettleNeeded reports whether the idle settle-to-sharp emit is due:
// budgeting or direct adaptation is armed, the last emit was downscaled
// (ladder factor above 1), and its native 1.0x source is retained.
func (s *State) sixelSettleNeeded() bool {
	b := &s.sixelBudget
	return b.active() && b.lastImg != nil
}

// renderSixelSettle re-encodes the retained last budgeted frame at ladder
// factor 1 and writes it, so an idle page settles to crisp text. It ends the
// motion episode: the pre-settle ladder index is remembered in resumeIdx so
// the next episode resumes at the sustained factor, the rest of the ladder
// state resets (probing re-enabled), and the retained source drops, so the
// settle cannot re-fire until a new budgeted frame goes out. The encode
// bypasses the motion byte target, but skips the redraw if it exceeds the
// hard limit. The terminal then keeps the existing blurred image.
func (s *State) renderSixelSettle(w io.Writer) error {
	b := &s.sixelBudget
	img := b.lastImg
	b.lastImg = nil
	if img == nil {
		return nil
	}
	buf := &b.buf
	buf.Reset()
	if err := s.sixelEnc.Render(render.Frame{Img: img}, buf); err != nil {
		return err
	}
	if b.overHardLimit(buf.Len()) {
		return nil
	}
	if b.limit > 0 {
		b.resumeIdx = b.idx
	} else {
		b.resumeIdx = 0
	}
	b.idx = 0
	b.sinceProbe = 0
	b.slowStreak = 0
	b.escalationSkips = 0
	b.probeCooldown = 0
	b.probePending = false
	b.probesExhausted = false
	b.preProbeIdx = 0
	b.recentWrites = b.recentWrites[:0]
	if b.debug {
		fmt.Fprintf(os.Stderr, "nyala timing: sixel settle frame_bytes=%d downscale_factor=1\n", buf.Len())
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// sixelAtFactor returns img downscaled-in-place by one ladder factor while
// keeping its exact raster dimensions. Each bucket averages its source tile
// and fills that exact tile, avoiding spatial phase shifts on fractional
// factors (1.25x, 1.5x). Native 4:2:0 YCbCr inputs stay in YCbCr so the Sixel
// encoder remains on its SIMD YCbCr hot path without a full-frame RGBA copy.
// Index 0 returns img untouched.
func (s *State) sixelAtFactor(img image.Image, idx int) image.Image {
	if idx == 0 {
		return img
	}
	f := s.sixelBudget.factorAt(idx)
	if f <= 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return img
	}
	s.ensureScratchPool()
	if yc, ok := img.(*image.YCbCr); ok && yc.SubsampleRatio == image.YCbCrSubsampleRatio420 && b.Min == (image.Point{}) {
		return s.bucketBlurYCbCr420(yc, f)
	}
	if rgba, ok := img.(*image.RGBA); ok && b.Min == (image.Point{}) {
		return s.bucketBlurRGBA(rgba, f)
	}
	sw := max(int(float64(w)/f), 1)
	sh := max(int(float64(h)/f), 1)
	s.sixelBudget.small = reuseRGBA(s.sixelBudget.small, sw, sh)
	s.scratch.downscale.DownscaleInto(s.sixelBudget.small, img, s.scratch.pool)
	s.sixelBudget.fitted = reuseRGBA(s.sixelBudget.fitted, w, h)
	return s.scratch.downscale.DownscaleInto(s.sixelBudget.fitted, s.sixelBudget.small, s.scratch.pool)
}

func (s *State) bucketBlurYCbCr420(src *image.YCbCr, f float64) *image.YCbCr {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := reuseYCbCr420(s.sixelBudget.ycbcr, w, h)
	s.sixelBudget.ycbcr = dst

	sw := max(int(float64(w)/f), 1)
	sh := max(int(float64(h)/f), 1)
	s.scratch.pool.Run(sh, 16, func(by0, by1 int) {
		bucketBlurPlane(dst.Y, dst.YStride, src.Y, src.YStride, w, h, sw, sh, by0, by1)
	})

	cw, ch := (w+1)/2, (h+1)/2
	csw := max(int(float64(cw)/f), 1)
	csh := max(int(float64(ch)/f), 1)
	s.scratch.pool.Run(csh, 16, func(by0, by1 int) {
		bucketBlurPlanePair(dst.Cb, dst.Cr, dst.CStride, src.Cb, src.Cr, src.CStride, cw, ch, csw, csh, by0, by1)
	})
	return dst
}

func bucketBlurPlane(dst []byte, dstStride int, src []byte, srcStride, w, h, sw, sh, by0, by1 int) {
	for by := by0; by < by1; by++ {
		sy0 := by * h / sh
		sy1 := (by + 1) * h / sh
		bh := sy1 - sy0
		for bx := range sw {
			sx0 := bx * w / sw
			sx1 := (bx + 1) * w / sw
			bw := sx1 - sx0
			if bw == 1 && bh == 1 {
				dst[sy0*dstStride+sx0] = src[sy0*srcStride+sx0]
				continue
			}
			var sum uint32
			for sy := sy0; sy < sy1; sy++ {
				row := src[sy*srcStride:]
				for sx := sx0; sx < sx1; sx++ {
					sum += uint32(row[sx])
				}
			}
			avg := byte(sum / uint32(bw*bh)) //nolint:gosec // mean of uint8 stays in 0..255
			for sy := sy0; sy < sy1; sy++ {
				row := dst[sy*dstStride:]
				for sx := sx0; sx < sx1; sx++ {
					row[sx] = avg
				}
			}
		}
	}
}

func bucketBlurPlanePair(dstA, dstB []byte, dstStride int, srcA, srcB []byte, srcStride, w, h, sw, sh, by0, by1 int) {
	for by := by0; by < by1; by++ {
		sy0 := by * h / sh
		sy1 := (by + 1) * h / sh
		bh := sy1 - sy0
		for bx := range sw {
			sx0 := bx * w / sw
			sx1 := (bx + 1) * w / sw
			bw := sx1 - sx0
			if bw == 1 && bh == 1 {
				sOff := sy0*srcStride + sx0
				dOff := sy0*dstStride + sx0
				dstA[dOff] = srcA[sOff]
				dstB[dOff] = srcB[sOff]
				continue
			}
			var sumA, sumB uint32
			for sy := sy0; sy < sy1; sy++ {
				rowA := srcA[sy*srcStride:]
				rowB := srcB[sy*srcStride:]
				for sx := sx0; sx < sx1; sx++ {
					sumA += uint32(rowA[sx])
					sumB += uint32(rowB[sx])
				}
			}
			n := uint32(bw * bh) //nolint:gosec // tile pixel count is positive and small
			avgA := byte((sumA / n) & 0xff)
			avgB := byte((sumB / n) & 0xff)
			for sy := sy0; sy < sy1; sy++ {
				rowA := dstA[sy*dstStride:]
				rowB := dstB[sy*dstStride:]
				for sx := sx0; sx < sx1; sx++ {
					rowA[sx] = avgA
					rowB[sx] = avgB
				}
			}
		}
	}
}

func (s *State) bucketBlurRGBA(src *image.RGBA, f float64) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := reuseRGBA(s.sixelBudget.fitted, w, h)
	s.sixelBudget.fitted = dst
	sw := max(int(float64(w)/f), 1)
	sh := max(int(float64(h)/f), 1)
	s.scratch.pool.Run(sh, 16, func(by0, by1 int) {
		for by := by0; by < by1; by++ {
			sy0 := by * h / sh
			sy1 := (by + 1) * h / sh
			bh := sy1 - sy0
			for bx := range sw {
				sx0 := bx * w / sw
				sx1 := (bx + 1) * w / sw
				bw := sx1 - sx0
				if bw == 1 && bh == 1 {
					so := sy0*src.Stride + sx0*4
					do := sy0*dst.Stride + sx0*4
					dst.Pix[do] = src.Pix[so]
					dst.Pix[do+1] = src.Pix[so+1]
					dst.Pix[do+2] = src.Pix[so+2]
					dst.Pix[do+3] = src.Pix[so+3]
					continue
				}
				var sr, sg, sb, sa uint32
				for sy := sy0; sy < sy1; sy++ {
					off := sy*src.Stride + sx0*4
					for range bw {
						sr += uint32(src.Pix[off])
						sg += uint32(src.Pix[off+1])
						sb += uint32(src.Pix[off+2])
						sa += uint32(src.Pix[off+3])
						off += 4
					}
				}
				n := uint32(bw * bh) //nolint:gosec // tile pixel count is positive and small
				r, g, bl, a := byte((sr/n)&0xff), byte((sg/n)&0xff), byte((sb/n)&0xff), byte((sa/n)&0xff)
				for sy := sy0; sy < sy1; sy++ {
					off := sy*dst.Stride + sx0*4
					for range bw {
						dst.Pix[off] = r
						dst.Pix[off+1] = g
						dst.Pix[off+2] = bl
						dst.Pix[off+3] = a
						off += 4
					}
				}
			}
		}
	})
	return dst
}

func reuseYCbCr420(cur *image.YCbCr, w, h int) *image.YCbCr {
	if cur != nil && cur.SubsampleRatio == image.YCbCrSubsampleRatio420 &&
		cur.Rect.Min == (image.Point{}) && cur.Rect.Dx() == w && cur.Rect.Dy() == h {
		return cur
	}
	return image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
}

// reuseRGBA returns cur when it already spans w x h, or a fresh RGBA image
// otherwise. The scale kernels fully overwrite every destination pixel, so a
// reused image carries no stale content.
func reuseRGBA(cur *image.RGBA, w, h int) *image.RGBA {
	if cur != nil && cur.Bounds().Dx() == w && cur.Bounds().Dy() == h {
		return cur
	}
	return image.NewRGBA(image.Rect(0, 0, w, h))
}

// parseTmuxVersion extracts the major and minor version from a tmux XTVERSION
// identity such as "tmux 3.5a". A trailing patch letter is ignored. It
// tolerates a missing or foreign identity by reporting ok false.
func parseTmuxVersion(termID string) (major, minor int, ok bool) {
	fields := strings.Fields(termID)
	if len(fields) < 2 || !strings.EqualFold(fields[0], "tmux") {
		return 0, 0, false
	}
	majorPart, minorPart, found := strings.Cut(fields[1], ".")
	if !found {
		return 0, 0, false
	}
	major, err := strconv.Atoi(leadingDigits(majorPart))
	if err != nil {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(leadingDigits(minorPart))
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// leadingDigits returns the leading decimal-digit run of s, so "5a" parses as
// 5 while a digit-free token stays unparseable.
func leadingDigits(s string) string {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return s[:i]
		}
	}
	return s
}

// resolveTmuxSixelMinInterval returns the version-tuned tmux Sixel pacing
// floor: tmuxSixelMinInterval (250 ms) on tmux 3.7 and later,
// tmuxSixelMinIntervalLegacy (300 ms) below 3.7 or when the version is
// unknown. Live tmux 3.6a at a settled factor 3 kept its pty writes fully
// drained (~20 ms) at the 250 ms floor yet showed periodic display stalls
// followed by a rapid release of several frames: the backlog sits in 3.6a's
// output scheduler toward the host terminal, invisible to the write-duration
// signal, and the same run at 300 ms showed no bursts.
func resolveTmuxSixelMinInterval(termID string) time.Duration {
	major, minor, ok := parseTmuxVersion(termID)
	if ok && (major > 3 || (major == 3 && minor >= 7)) {
		return tmuxSixelMinInterval
	}
	return tmuxSixelMinIntervalLegacy
}

// resolveTmuxSixelBudget reads the existing parser limit without changing
// the server. An unknown limit cannot safely enable native Sixel.
func resolveTmuxSixelBudget(termID string, query func(...string) (string, error)) (target, hardLimit int) {
	out, err := query("show-options", "-sv", "input-buffer-size")
	size, parseErr := strconv.ParseUint(strings.TrimSpace(out), 10, 32)
	if err != nil || parseErr != nil || size < 1<<20 {
		return 0, 0
	}

	// tmux grows its buffer in powers of two and discards a sequence if
	// the next allocation exceeds the option. Bound the complete DCS, not
	// just the image bytes that tmux counts.
	capacity := uint64(1) << (bits.Len64(size) - 1)
	hardLimit = int(min(capacity-1, sixelBudgetRaised))
	if capacity == 1<<20 {
		hardLimit = sixelBudgetDefault
	}
	target = hardLimit
	if resolveTmuxSixelMinInterval(termID) == tmuxSixelMinIntervalLegacy {
		target = min(target, sixelBudgetLegacyRate)
	}
	return target, hardLimit
}

func (b *sixelBudget) overHardLimit(size int) bool {
	return b.hardLimit > 0 && size > b.hardLimit
}
