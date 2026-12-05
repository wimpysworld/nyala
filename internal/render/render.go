// Package render defines the frame and renderer seam for Nyala.
//
// One Frame and one Renderer sit at the boundary between the frame source and
// the terminal backends. Everything downstream swaps behind this seam.
package render

import (
	"image"
	"image/color"
	"io"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

// init pins go-runewidth's global condition so ambiguous-width characters count
// as one cell, matching the wezterm and kitty defaults. StringWidth reads
// DefaultCondition, so this makes CellWidth deterministic and independent of the
// process locale, keeping the overlay's cell count aligned with the terminal.
func init() {
	runewidth.DefaultCondition.EastAsianWidth = false
}

// CellWidth measures the display width of one grapheme cluster, clamped to 1 or
// 2. A cluster of measured width 2 or more claims two cells, while everything
// else (including a width-0 standalone
// combining mark) claims one. The clip budget and the cell binning both use it
// so a width-2 cluster is never half-emitted.
func CellWidth(grapheme string) int {
	if runewidth.StringWidth(grapheme) >= 2 {
		return 2
	}
	return 1
}

// DisplayWidth returns the total display-cell width of text, summing each
// grapheme cluster's CellWidth. It is the whole-run counterpart of CellWidth and
// lets a run cache its display width at decode, so the compose path reads the
// cached value instead of re-segmenting the run every frame.
func DisplayWidth(text string) int {
	cells := 0
	gr := uniseg.NewGraphemes(text)
	for gr.Next() {
		cells += CellWidth(gr.Str())
	}
	return cells
}

// ClipToCells trims text to at most maxCells display cells, measuring each
// grapheme cluster with CellWidth. A width-2 cluster that would exceed the
// budget is dropped whole, never half-emitted. A non-positive maxCells yields
// the empty string.
func ClipToCells(text string, maxCells int) string {
	if maxCells <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	gr := uniseg.NewGraphemes(text)
	for gr.Next() {
		cluster := gr.Str()
		w := CellWidth(cluster)
		if used+w > maxCells {
			break
		}
		b.WriteString(cluster)
		used += w
	}
	return b.String()
}

// GlyphRun is a run of one or more graphemes at a cell position, drawn in a
// single foreground colour. The engine builds these runs from the DOM text
// snapshot and the block backend folds them onto the grid as the crisp text
// overlay.
type GlyphRun struct {
	Col, Row int        // cell position
	Text     string     // one or more graphemes
	FG       color.RGBA // foreground colour
	// BG is the DOM effective background colour resolved for the run's box, in
	// RGBA order. A zero-alpha BG means "no opaque background resolved". The block
	// overlay no longer reads it (the bitmap carries the real background with no
	// painted text ink), but diagnostics retain it for inspection.
	BG color.RGBA
	X  float64 // box left, CSS pixels, on-screen (scroll subtracted)
	Y  float64 // box top, CSS pixels, on-screen (scroll subtracted)
	W  float64 // box width, CSS pixels
	H  float64 // box height, CSS pixels
	// CellW is the CSS-pixel cell width the run was snapped with. It is zero when
	// unknown, which disables the sub-cell recompose for the run.
	CellW float64
	// DisplayCells is the run's total display-cell width, cached at decode via
	// DisplayWidth so the compose boundary recompose reads it instead of
	// re-segmenting the run every frame. It is zero when unset (a hand-built run),
	// in which case the compose path falls back to measuring Text. It is excluded
	// from serialised diagnostic runs because it is derived data.
	DisplayCells int `json:"-"`
	// StackRank is the run's front-to-back stacking rank, 0 being front-most. The
	// page derives it from the CSS stacking order of the run's element and the
	// client only carries it, so it is page data rather than derived data. The
	// Block overlay fold orders runs by it, front-most first.
	StackRank int
	// ViewportAnchored is true when the page found a position: fixed element among
	// the run's DOM ancestors, so the run holds its screen position while the page
	// scrolls under it. Only the page can answer this, because it is a DOM
	// relationship rather than a property of the run's rectangle. The engine's
	// compose-time scroll shift is the only reader; the overlay fold ignores it, so
	// it stays out of the harness .runs golden format.
	ViewportAnchored bool
	// Href is the resolved absolute URL of the nearest ancestor anchor with an
	// href, carried through the decode untouched. The block layer sanitises it
	// before any terminal write, so this field is raw page data. Empty means the
	// run sits in no link.
	Href string
	// LinkID is the page's stable id for the run's anchor element, derived from
	// DOM identity (the layout generation plus a per-anchor counter), so partial
	// repaints keep one link across the runs of one anchor. Empty means no link.
	LinkID string
}

// IngestStats is the session ingest summary the viewer reads at quit. With
// NYALA_FPS_TIMING set, it supplies the detailed screencast frame, rate, decode,
// and acknowledgement statistics. Decode failures remain available without the
// switch so the default path can warn once. The engine computes timing data from
// the true per-frame arrival times
// (recorded before the live queue drops any) and the per-frame worker decode
// times, so under the decoupled receiver/worker model the gap-based extremes are
// meaningful. The viewer reads it over the ingestReporter seam without importing the
// engine, so it lives in the render seam. When the switch is off, every field
// except DecodeDrops and DecodeLatestError is zero.
type IngestStats struct {
	// Frames is the count of delivered screencast frames over the session.
	Frames int
	// MeanFPS is the mean ingest rate over the first-to-last-frame span.
	MeanFPS float64
	// MinFPS is the slowest instantaneous rate, 1 over the largest inter-arrival gap.
	MinFPS float64
	// MaxFPS is the fastest instantaneous rate, 1 over the smallest inter-arrival gap.
	MaxFPS float64
	// MedianFPS is the median instantaneous rate, the median inter-arrival gap inverted.
	MedianFPS float64
	// WorstGapMS is the largest inter-arrival gap in milliseconds, the worst ingest stall.
	WorstGapMS float64
	// DecodeMeanMS is the mean worker decode wall time per frame in milliseconds.
	DecodeMeanMS float64
	// DecodeMaxMS is the slowest single worker decode in milliseconds.
	DecodeMaxMS float64
	// DecodeDrops is the count of frames dropped after a decode failure.
	DecodeDrops uint64
	// DecodeLatestError is the most recently recorded decode failure's text, or
	// empty when none failed.
	DecodeLatestError string
	// AckRTTMeanMS is the mean screencast acknowledgement command round trip in
	// milliseconds, measured on the ack pump.
	AckRTTMeanMS float64
	// AckRTTMaxMS is the slowest single acknowledgement round trip in milliseconds.
	AckRTTMaxMS float64
}

// ScreencastMeta is neutral screencast frame metadata: the scroll offset, page
// scale, and device size of the frame, with no image bytes. It mirrors the
// fields of the CDP page.ScreencastFrameMetadata
// without importing the chromedp type, so the render seam stays free of any
// chromedp dependency. The engine attaches it to decoded frames so diagnostics
// can check scroll synchronisation.
type ScreencastMeta struct {
	// OffsetTop is the top offset in device-independent pixels.
	OffsetTop float64
	// PageScaleFactor is the page zoom scale factor.
	PageScaleFactor float64
	// DeviceWidth is the device screen width in device-independent pixels.
	DeviceWidth float64
	// DeviceHeight is the device screen height in device-independent pixels.
	DeviceHeight float64
	// ScrollOffsetX is the horizontal scroll offset in CSS pixels.
	ScrollOffsetX float64
	// ScrollOffsetY is the vertical scroll offset in CSS pixels.
	ScrollOffsetY float64
	// Timestamp is the frame timestamp.
	Timestamp float64
}

// FrameDiagnostics holds data requested by diagnostics but unused by normal
// rendering. Frame.Diagnostics stays nil on the production path.
type FrameDiagnostics struct {
	// Meta is the CDP screencast metadata paired with the frame.
	Meta ScreencastMeta
	// CalibrationSerial counts completed diagnostic font-calibration attempts.
	CalibrationSerial int64
	// CalibrationSucceeded reports whether the latest attempt measured and
	// applied a corrected font size.
	CalibrationSucceeded bool
	// CalibratedFontSize is the corrected CSS-pixel font size, or the seed size
	// when the latest calibration attempt failed.
	CalibratedFontSize float64
}

// Frame is one viewport image plus its text overlay. Img keeps the decoder's
// native image layout, so a JPEG can cross the engine/render seam as YCbCr and a
// PNG can keep the layout its decoder produced. EncodedPNG holds an owned CDP
// base64 PNG or JPEG payload on a direct-payload live path (Kitty or iTerm2);
// those paths leave Img nil and send the payload unchanged. Other paths leave
// EncodedPNG empty.
type Frame struct {
	Img         image.Image       // decoder-native viewport pixels, nil for direct-payload frames
	EncodedPNG  string            // owned base64 PNG or JPEG payload for direct live transmission
	Text        []GlyphRun        // text overlay runs, empty when the page has none
	Diagnostics *FrameDiagnostics // diagnostic data, nil on the production path

	// Release returns the frame's pooled pixel plane to the engine's plane
	// pool. The engine sets it only on kitty-shm decoded frames, where Img is
	// a pooled RGBA plane; it is nil on every other path. The frame's final
	// owner calls it exactly once, when the frame is dropped or its pixels
	// have been consumed (painted or copied out). A nil Release needs no
	// call, so consumers guard with a nil check and existing paths are
	// unaffected.
	Release func()

	// AfterFCP reports that this frame arrived after the main frame's first
	// contentful paint lifecycle event. The viewer uses it as the backend-neutral
	// FPS warm-up gate, including for text-free pages and direct-payload frames.
	AfterFCP bool
}

// HasImage reports whether the frame carries decoded pixels or a direct encoded
// payload. The latter is a usable live frame even though Img is nil.
func (f Frame) HasImage() bool {
	return f.Img != nil || f.EncodedPNG != ""
}

// Renderer emits a Frame to a writer. Each backend renders the same Frame in a
// different terminal representation.
type Renderer interface {
	Render(f Frame, w io.Writer) error // emit one frame
	Name() string
}

// Load states the engine reports, numbered to match the OSC 9;4 state field
// the viewer writes, so the snapshot passes through without translation.
const (
	// LoadClear reports no load activity: the page finished loading or no
	// session is live.
	LoadClear = iota
	// LoadPercentage reports determinate progress; LoadState.Percent carries
	// the value.
	LoadPercentage
	// LoadError reports a navigation failure. The next main-frame commit or a
	// session teardown replaces it, so the state never sticks.
	LoadError
	// LoadIndeterminate reports a committed navigation with no measurable
	// progress yet.
	LoadIndeterminate
)

// LoadState is the page-load progress snapshot the viewer renders, for
// example as OSC 9;4 terminal progress. Percent is meaningful only in the
// LoadPercentage state.
type LoadState struct {
	// State is the current load state: LoadClear, LoadPercentage, LoadError,
	// or LoadIndeterminate.
	State int
	// Percent is the determinate progress value, 0 to 100, valid only when
	// State is LoadPercentage.
	Percent int
}
