//go:build diagnostics

// The scene-fitted greyscale A/B diagnostics.
//
// The question this file answers is the greyscale sibling of the one
// adaptive_palette_diagnostics_test.go answers: does ColourXTermGrey with an
// answered OSC 4 palette query (the scene-fitted luma ramp in registers
// 16..255) draw a frame closer to the truecolour reference than the same mode
// with an unanswered query (the fixed xterm ramp, registers 232..255), on real
// page content and on gradients? The verdict is set through
// State.SetPaletteQueryOK. Both techniques compose the same grid, so the
// composed grid is the shared truecolour reference and the two techniques
// differ only in the register each cell colour lands on.
//
// The terminal-visible grid is modelled with production functions only:
// block.XTermGrey and block.XTerm256RGBA for the fixed ramp, and
// block.PaletteIndex over palette.BuildLumaLUT rebuilt from the ramp parsed
// back out of the emitted OSC 4 bytes for the fitted ramp. The fixed leg checks
// that model against blockinterop.Decode, where canonical registers apply, so
// the modelling step is proven on the mode that can be decoded.
//
// Channel order is RGBA throughout.
package harness

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/wimpysworld/nyala/internal/palette"
	"github.com/wimpysworld/nyala/internal/render/block"
	"github.com/wimpysworld/nyala/internal/viewer"
)

// greyModeSpec configures the shared adaptive-diagnostics helpers for the
// ColourXTermGrey A/B comparison (fixed xterm grey ramp vs scene-fitted luma
// ramp).
var greyModeSpec = adaptiveModeSpec{
	colour:      viewer.ColourXTermGrey,
	baseLabel:   "grey",
	fittedLabel: "grey-palette",
	staticIndex: block.XTermGrey,
	buildLUT:    buildGreyLumaLUT,
}

// greyFixtures lists the greyscale A/B inputs. The greyscale page is the case
// the fixed ramp already sits on, the podcast page is real mixed content, the
// narrow blue band is a low-luma scene with chroma the luma path discards, and
// the dark gradient is the synthetic case the fixed ramp handles worst: its
// luma 2..62 spans about six of the fixed ramp's 24 steps.
var greyFixtures = []adaptiveFixture{
	{Name: "testpage-01-grayscale", PNG: "testpage-01-grayscale.png"},
	{Name: "linuxmatters", PNG: "linuxmatters.png"},
	{Name: "gradient-narrow-blue", Synth: narrowBlueGradient},
	{Name: "gradient-dark", Synth: greyDarkGradient},
}

// greyDeltaEFixtures names the fixtures the fitted ramp must beat the fixed
// ramp on mean CIEDE2000 as well as SSIM. The luma path discards chroma, so a
// chromatic scene measures a dE dominated by the missing hue in both modes and
// the rule would not separate them; the two neutral scenes are where the ramp
// fit is the whole difference.
var greyDeltaEFixtures = map[string]bool{
	"testpage-01-grayscale": true,
	"gradient-dark":         true,
}

// TestAdaptiveGreyDiagnostics scores ColourXTermGrey with the palette query
// answered (scene-fitted luma ramp) against ColourXTermGrey with the query
// unanswered (fixed xterm ramp) on two page rasters and two synthetic
// gradients, natively and at viewing distance, and writes the whole measurement
// set to gitignored testdata/diagnostics/adaptive-grey/scores.json.
//
// The floors below are per-mode absolute floors plus the relative rules: the
// fitted ramp must score at least the fixed ramp's SSIM on every fixture,
// natively and at viewing distance, and at most the fixed ramp's mean dE on the
// neutral fixtures. The relative rules are the point of the phase; the absolute
// floors stop either mode degrading silently.
func TestAdaptiveGreyDiagnostics(t *testing.T) {
	rasteriser := newRasteriser(t)
	records := make(map[string][]adaptiveScore, len(greyFixtures))

	for _, fx := range greyFixtures {
		t.Run(fx.Name, func(t *testing.T) {
			frame := adaptiveFrame(t, fx)
			reference := composeReference(t, frame)
			raster := rasteriser.Rasterise(reference)

			fixed := scoreAdaptiveMode(t, rasteriser, greyModeSpec, frame, reference, raster, false)
			fitted := scoreAdaptiveMode(t, rasteriser, greyModeSpec, frame, reference, raster, true)
			records[fx.Name] = []adaptiveScore{fixed, fitted}

			for _, s := range []adaptiveScore{fixed, fitted} {
				t.Logf("mode=%s ssim_native=%.9f ssim_distant=%.9f de_mean=%.9f de_p95=%.9f payload_bytes=%d registers=%d",
					s.Mode, s.SSIMNative, s.SSIMDistant, s.DeltaEMean, s.DeltaEP95, s.PayloadBytes, s.Registers)
			}

			// The ramp holds one entry per occupied luma level up to the budget,
			// so a sparse scene writes fewer than 240 registers and the check is
			// a range, not an equality.
			if fitted.Registers <= 0 || fitted.Registers > palette.BudgetColours {
				t.Fatalf("fitted ramp wrote %d registers, want 1..%d", fitted.Registers, palette.BudgetColours)
			}
			if fixed.Registers != 0 {
				t.Fatalf("fixed ramp wrote %d palette registers, want none", fixed.Registers)
			}
			assertGreyWins(t, fx.Name, fixed, fitted)
			assertAdaptiveFloors(t, greyFloorTable, "fixed ramp", "fitted ramp", fx.Name, fixed, fitted)
		})
	}

	writeAdaptiveEvidence(t, "adaptive-grey", "adaptive grey", records)
}

// greyFloorTable records one floor set per fixture. Every row's comment
// carries the amd64 measurement the floors come from, in this order: the
// fitted native SSIM, the fitted viewing-distance SSIM, the fitted mean dE,
// then the fixed native SSIM and the fixed mean dE. The SSIM floors sit about
// 0.01 below the measurement and the dE ceilings about 25% above it, so the
// gate rejects a real regression and tolerates metric drift.
var greyFloorTable = map[string]adaptiveFloors{
	// fitted 0.994671991 / 0.995332034 / 0.562, fixed 0.972685247 / 2.393.
	"testpage-01-grayscale": {BaseSSIM: 0.96, FittedSSIM: 0.98, FittedSSIMDistant: 0.98, FittedDeltaE: 0.75},
	// fitted 0.994250809 / 0.996825422 / 2.628, fixed 0.984175238 / 2.945.
	"linuxmatters": {BaseSSIM: 0.97, FittedSSIM: 0.98, FittedSSIMDistant: 0.98, FittedDeltaE: 3.30},
	// fitted 0.995870087 / 0.987586726 / 22.509, fixed 0.990556990 / 22.540. The
	// dE is the discarded blue chroma, equal in both modes; SSIM is the rule here.
	"gradient-narrow-blue": {BaseSSIM: 0.98, FittedSSIM: 0.98, FittedSSIMDistant: 0.97, FittedDeltaE: 28.20},
	// fitted 0.981689249 / 0.972287925 / 0.518, fixed 0.966301880 / 0.669.
	"gradient-dark": {BaseSSIM: 0.95, FittedSSIM: 0.97, FittedSSIMDistant: 0.96, FittedDeltaE: 0.65},
}

// assertGreyWins applies the relative rules: on every fixture the fitted ramp
// must score at least the fixed ramp's SSIM, natively and at viewing distance,
// and on the neutral fixtures in greyDeltaEFixtures it must also score at most
// the fixed ramp's mean dE.
func assertGreyWins(t *testing.T, name string, fixed, fitted adaptiveScore) {
	t.Helper()
	if fitted.SSIMNative < fixed.SSIMNative-metricEpsilon {
		t.Fatalf("fitted native SSIM = %.9f, below the fixed ramp at %.9f", fitted.SSIMNative, fixed.SSIMNative)
	}
	if fitted.SSIMDistant < fixed.SSIMDistant-metricEpsilon {
		t.Fatalf("fitted viewing-distance SSIM = %.9f, below the fixed ramp at %.9f", fitted.SSIMDistant, fixed.SSIMDistant)
	}
	if greyDeltaEFixtures[name] && fitted.DeltaEMean > fixed.DeltaEMean+metricEpsilon {
		t.Fatalf("fitted mean dE = %.9f, above the fixed ramp at %.9f", fitted.DeltaEMean, fixed.DeltaEMean)
	}
}

// buildGreyLumaLUT validates that entries form a pure-grey ramp within the
// writable palette budget and builds the production luma LUT for them.
func buildGreyLumaLUT(t *testing.T, entries color.Palette, base int) []uint8 {
	t.Helper()
	if base < palette.BudgetBase || base+len(entries)-1 > 255 {
		t.Fatalf("fitted ramp covers registers %d..%d, want a run inside %d..255", base, base+len(entries)-1, palette.BudgetBase)
	}
	levels := make([]uint8, 0, len(entries))
	for i, entry := range entries {
		r, g, b, _ := entry.RGBA()
		if r != g || g != b {
			t.Fatalf("OSC 4 entry %d = %v, want a pure grey", i, entry)
		}
		levels = append(levels, uint8(r>>8)) //nolint:gosec // A 16-bit channel shifted to 8 bits.
	}
	return palette.BuildLumaLUT(nil, levels, base)
}

// greyDarkGradient builds a neutral synthetic fixture confined to the dark end
// of the range: luma rises 2..62 left to right, and the rise steepens top to
// bottom, so the scene holds every level in that band at unequal populations.
// The fixed ramp steps by 10, so it spends about six of its 24 entries on the
// whole scene, while the fitted ramp can spend one register per level.
func greyDarkGradient(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		slope := 0.5 + 0.5*float64(y)/float64(max(height-1, 1))
		for x := range width {
			v := 2 + 60*float64(x)/float64(max(width-1, 1))*slope
			g := uint8(math.Round(v)) //nolint:gosec // v lies in 2..62.
			img.SetRGBA(x, y, color.RGBA{R: g, G: g, B: g, A: 0xff})
		}
	}
	return img
}
