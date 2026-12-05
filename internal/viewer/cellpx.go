package viewer

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// cellPx is a terminal cell's pixel size: the width and height of one character
// cell. The two values always travel together (resolve, validate, scale), so the
// pair carries one type rather than a loose (pxX, pxY) int pair through the
// resolution chain.
type cellPx struct {
	W int // cell width in pixels
	H int // cell height in pixels
}

// deriveCellPixels turns a winsize report into a per-cell pixel size. It is the
// pure core of winsizeCellPixels, split out so the zero-guard and the sanity
// bound are testable without a live ioctl. It returns ok=false when any field
// is zero, so a bogus report (for example a 32000x0 winsize, Ypixel 0) falls
// through, and ok=false when the derived cell px is outside the sane window.
//
// Each axis rounds to the nearest integer cell rather than flooring. A terminal
// with fractional device-pixel cells (Ghostty, WezTerm, most visibly after a
// zoom) reports an xpixel that is no exact multiple of cols, and flooring lost
// up to one pixel per column of surface, a visible shrink of the rendered image
// inside the window. Rounding bounds the error to half a pixel per cell in
// either direction, so cols*cellW (or rows*cellH) can overshoot the reported
// pixel size by under half the grid dimension. The overshoot is safe: every
// live Sixel frame travels inside DECSDM fixed placement
// (beginSixelDisplayMode), which clips at the screen edge instead of scrolling
// the viewport, and Kitty scales its placement to the cell area.
func deriveCellPixels(xpixel, ypixel, col, row int) (cellPx, bool) {
	if xpixel == 0 || ypixel == 0 || col == 0 || row == 0 {
		return cellPx{}, false
	}
	c := cellPx{
		W: int(math.Round(float64(xpixel) / float64(col))),
		H: int(math.Round(float64(ypixel) / float64(row))),
	}
	if !c.inBounds() {
		return cellPx{}, false
	}
	return c, true
}

// resizeCellPx is the pure resize-time cell-pair decision: it returns the pair
// the viewer and engine should use after a terminal resize and whether it
// changed. A forced NYALA_CELL_PX pair never moves, a failed winsize
// derivation keeps the current pair (fail closed, the same policy as startup),
// and an unchanged derivation reports no change. winsizeCellPixels reads
// the terminal size.
func resizeCellPx(forced bool, current, derived cellPx, derivedOK bool) (cellPx, bool) {
	if forced || !derivedOK || derived == current {
		return current, false
	}
	return derived, true
}

// uniform backing-pixel scale bounds and tolerances used by reconcileCellPixels.
const (
	cellPxAgreeRelTol  = 0.20
	minUniformScale    = 1.4
	maxUniformScale    = 3.2
	maxUniformAxisDiff = 0.20
)

// reconcileCellPixels resolves startup cell geometry from TIOCGWINSZ and the
// handshake cell-size replies (OSC 1337 ReportCellSize and CSI 16t/14t) so a
// pixel-versus-point unit mismatch on macOS Retina displays cannot size the
// viewport at half or double the backing grid. winScale maps subsequent
// resize-time winsize pairs onto the same backing-pixel unit: 1 leaves winsize
// unscaled, a positive scale multiplies winsize axes, and -1 disables winsize
// updates after a non-uniform contradiction.
func reconcileCellPixels(winPx cellPx, winOK bool, report reportCellSize, reportOK bool, csiPx cellPx, csiOK bool) (px cellPx, winScale float64, ok bool) {
	winOK = winOK && winPx.inBounds()
	csiOK = csiOK && csiPx.inBounds()

	if reportOK && report.Scale > 0 {
		phys := cellPx{
			W: int(math.Round(report.W * report.Scale)),
			H: int(math.Round(report.H * report.Scale)),
		}
		pt := cellPx{
			W: int(math.Round(report.W)),
			H: int(math.Round(report.H)),
		}
		if phys.inBounds() {
			if !winOK {
				return phys, 1, true
			}
			if cellPxMatchesRounded(winPx, phys) {
				return winPx, 1, true
			}
			if cellPxMatchesRounded(winPx, pt) {
				return phys, report.Scale, true
			}
			return phys, -1, true
		}
	}

	var reportPx cellPx
	var reportPxOK bool
	if reportOK && report.Scale == 0 {
		reportPx = cellPx{
			W: int(math.Round(report.W)),
			H: int(math.Round(report.H)),
		}
		reportPxOK = reportPx.inBounds()
	}

	var probePx cellPx
	var probeOK bool
	switch {
	case reportPxOK && csiOK:
		if _, uniform := uniformScaleFactor(csiPx, reportPx); uniform {
			probePx = csiPx
		} else {
			probePx = reportPx
		}
		probeOK = true
	case reportPxOK:
		probePx = reportPx
		probeOK = true
	case csiOK:
		probePx = csiPx
		probeOK = true
	}

	switch {
	case !winOK && !probeOK:
		return cellPx{}, 0, false
	case !winOK:
		return probePx, 1, true
	case !probeOK:
		return winPx, 1, true
	}

	if cellPxAgree(winPx, probePx) {
		return winPx, 1, true
	}
	if _, uniform := uniformScaleFactor(winPx, probePx); uniform {
		return winPx, 1, true
	}
	if scale, uniform := uniformScaleFactor(probePx, winPx); uniform {
		return probePx, scale, true
	}
	return probePx, -1, true
}

// scaleWinsizeCellPx scales a resize-time winsize cell pair using the startup
// winScale resolved by reconcileCellPixels. Zero or 1 passes derived through
// unchanged, a negative value rejects winsize updates after an irreconcilable
// startup mismatch, and any other positive value multiplies both axes, rounds
// to nearest integer, and enforces cellPx.inBounds.
func scaleWinsizeCellPx(derived cellPx, derivedOK bool, winScale float64) (cellPx, bool) {
	if !derivedOK || winScale < 0 {
		return cellPx{}, false
	}
	if winScale == 0 || winScale == 1 {
		return derived, true
	}
	if math.IsNaN(winScale) || math.IsInf(winScale, 0) {
		return cellPx{}, false
	}
	scaled := cellPx{
		W: int(math.Round(float64(derived.W) * winScale)),
		H: int(math.Round(float64(derived.H) * winScale)),
	}
	if !scaled.inBounds() {
		return cellPx{}, false
	}
	return scaled, true
}

// cellPxMatchesRounded reports whether two cell pairs agree within 1 pixel per
// axis, matching integer rounding differences between TIOCGWINSZ and floating
// OSC 1337 ReportCellSize dimensions without blurring a display scale factor.
func cellPxMatchesRounded(a, b cellPx) bool {
	return absInt(a.W-b.W) <= 1 && absInt(a.H-b.H) <= 1
}

// cellPxAgree reports whether two cell pairs agree within +-20% or +-1 pixel
// on each axis, preserving fractional-cell rounding differences across Linux
// terminals without false-triggering a scale mismatch.
func cellPxAgree(a, b cellPx) bool {
	return axisWithinTolerance(a.W, b.W) && axisWithinTolerance(a.H, b.H)
}

func axisWithinTolerance(a, b int) bool {
	diff := absInt(a - b)
	if diff <= 1 {
		return true
	}
	return float64(diff) <= cellPxAgreeRelTol*float64(max(a, b))
}

// uniformScaleFactor reports whether big is a uniform backing-pixel multiple
// of small with both axis ratios in [minUniformScale, maxUniformScale] and
// consistent within maxUniformAxisDiff, returning the mean ratio.
func uniformScaleFactor(big, small cellPx) (float64, bool) {
	if small.W <= 0 || small.H <= 0 || big.W <= 0 || big.H <= 0 {
		return 0, false
	}
	rw := float64(big.W) / float64(small.W)
	rh := float64(big.H) / float64(small.H)
	if rw < minUniformScale || rw > maxUniformScale || rh < minUniformScale || rh > maxUniformScale {
		return 0, false
	}
	avg := (rw + rh) / 2
	if math.Abs(rw-rh) > maxUniformAxisDiff*avg {
		return 0, false
	}
	return avg, true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// inBounds reports whether a derived cell pixel size sits inside the winsize
// sanity window: 4..32 wide and 8..64 tall. A size outside it is a bogus winsize
// report, so the caller falls through to the handshake or the 8x16 default.
func (c cellPx) inBounds() bool {
	return c.W >= winsizeMinCellW && c.W <= winsizeMaxCellW &&
		c.H >= winsizeMinCellH && c.H <= winsizeMaxCellH
}

// winsize cell-px sanity bounds. A derived cell width or height outside this
// window is treated as a bogus winsize report and rejected to the safe default.
const (
	winsizeMinCellW = 4
	winsizeMaxCellW = 32
	winsizeMinCellH = 8
	winsizeMaxCellH = 64
)

// cellPxEnv is the environment variable name for the cell-pixel-size override.
const cellPxEnv = "NYALA_CELL_PX"

// parseCellPxOverride parses a NYALA_CELL_PX override value of the form "WxH"
// (two positive integers, for example "16x33"). It is a diagnostic and harness
// knob: it lets a headless run behind a synthetic pty, where no winsize pixel
// report exists, pin the cell pixel size and reproduce a real terminal's device
// quantisation. When set (set=true) it takes precedence over the ioctl-derived
// and handshake-probed cell; production without the variable never calls this.
// It returns ok=false when unset. A set value that is empty, not "WxH", or holds
// a non-integer, zero, or negative width or height returns an error naming
// NYALA_CELL_PX, so a bad override fails loudly rather than falling back.
func parseCellPxOverride(value string, set bool) (cellPx, bool, error) {
	if !set {
		return cellPx{}, false, nil
	}
	w, h, found := strings.Cut(value, "x")
	if !found {
		return cellPx{}, false, fmt.Errorf("%s=%q: want WxH, two positive integers", cellPxEnv, value)
	}
	pxW, errW := strconv.Atoi(w)
	pxH, errH := strconv.Atoi(h)
	if errW != nil || errH != nil || pxW <= 0 || pxH <= 0 {
		return cellPx{}, false, fmt.Errorf("%s=%q: want WxH, two positive integers", cellPxEnv, value)
	}
	return cellPx{W: pxW, H: pxH}, true, nil
}
