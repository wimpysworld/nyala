package viewer

import (
	"reflect"
	"strings"
	"testing"
)

func TestPaletteSessionMetricsSummaryStatisticsAndRates(t *testing.T) {
	var metrics paletteSessionMetrics
	for i := 10; i > 0; i-- {
		metrics.record(true, paletteFrameObservation{
			paletteChecks:        1,
			paletteReuseFailures: 1,
			paletteUpdates:       1,
			paletteOSCBytes:      20,
			paletteCheckMS:       float64(i),
			paletteFitMS:         float64(i * 10),
			paletteOSCMS:         float64(i) / 10,
		}, 100)
	}

	got := metrics.summaryFragment(2)
	for _, want := range []string{
		"palette_updates_per_s=5.0",
		"palette_osc_bytes_per_s=100.0",
		"out_bytes_per_s=500.0",
		"palette_check_mean_ms=5.500 palette_check_p90_ms=9.000 palette_check_max_ms=10.000",
		"palette_fit_mean_ms=55.000 palette_fit_p90_ms=90.000 palette_fit_max_ms=100.000",
		"palette_osc_mean_ms=0.550 palette_osc_p90_ms=0.900 palette_osc_max_ms=1.000",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary %q does not contain %q", got, want)
		}
	}
	if want := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}; !reflect.DeepEqual(metrics.paletteCheckMS, want) {
		t.Fatalf("summary did not sort check samples: got %v, want %v", metrics.paletteCheckMS, want)
	}
}

func completePaletteObservation() paletteFrameObservation {
	return paletteFrameObservation{
		paletteChecks:            1,
		paletteReuseFailures:     1,
		paletteLengthEqualRefits: 1,
		paletteEqualRefits:       1,
		paletteLUTEqualRefits:    1,
		paletteNoOpRefits:        1,
		paletteChangedEntries:    2,
		paletteUpdates:           1,
		paletteOSCEntries:        16,
		paletteOSCSequences:      3,
		paletteOSCBytes:          384,
		paletteFullRepaints:      1,
		paletteCheckMS:           0.2,
		paletteFitMS:             4,
		paletteOSCMS:             0.3,
	}
}
