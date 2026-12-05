package engine

import (
	"testing"

	"github.com/chromedp/cdproto/page"

	"github.com/wimpysworld/nyala/internal/render"
)

// TestInitialScreencastFormatBackendMatrix pins the format policy per backend,
// kitty-shm decode mode, and iTerm2 capture format override: Block and Sixel
// run JPEG q90 regardless of overrides, Kitty runs JPEG q90 in shm mode and
// PNG in direct mode, and iTerm2 runs JPEG q90 by default (unaffected by a
// stale kittyDecode flag) or PNG when SetITerm2CaptureFormat(CapturePNG) is set.
func TestInitialScreencastFormatBackendMatrix(t *testing.T) {
	cases := []struct {
		name         string
		backend      backend
		kittyDecode  bool
		iterm2Format render.CaptureFormat
		wantFormat   page.ScreencastFormat
		wantQual     int
	}{
		{"block", backendBlock, false, render.CaptureJPEG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"block shm flag", backendBlock, true, render.CapturePNG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"kitty direct", backendKitty, false, render.CaptureJPEG, page.ScreencastFormatPng, 0},
		{"kitty shm", backendKitty, true, render.CapturePNG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"sixel", backendSixel, false, render.CaptureJPEG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"sixel stale overrides", backendSixel, true, render.CapturePNG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"iterm2 default jpeg", backendITerm2, false, render.CaptureJPEG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"iterm2 stale kitty shm flag", backendITerm2, true, render.CaptureJPEG, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"iterm2 unknown format normalises to jpeg", backendITerm2, false, render.CaptureFormat(99), page.ScreencastFormatJpeg, blockScreencastQuality},
		{"iterm2 png fallback", backendITerm2, false, render.CapturePNG, page.ScreencastFormatPng, 0},
		{"iterm2 png fallback with stale kitty shm flag", backendITerm2, true, render.CapturePNG, page.ScreencastFormatPng, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &ChromiumEngine{backend: tc.backend, kittyDecode: tc.kittyDecode}
			e.SetITerm2CaptureFormat(tc.iterm2Format)
			got := e.initialScreencastFormat()
			if got.format != tc.wantFormat || got.quality != tc.wantQual {
				t.Fatalf("format = {%s %d}, want {%s %d}", got.format, got.quality, tc.wantFormat, tc.wantQual)
			}
		})
	}
}

// TestBackendCycleFormatSelection proves every backend switch re-picks the fixed
// policy, including both directions between Kitty PNG and the JPEG backends.
func TestBackendCycleFormatSelection(t *testing.T) {
	e := &ChromiumEngine{backend: backendSixel}
	for _, tc := range []struct {
		backend backend
		format  page.ScreencastFormat
		quality int
	}{
		{backendKitty, page.ScreencastFormatPng, 0},
		{backendBlock, page.ScreencastFormatJpeg, blockScreencastQuality},
		{backendSixel, page.ScreencastFormatJpeg, blockScreencastQuality},
		{backendBlock, page.ScreencastFormatJpeg, blockScreencastQuality},
		{backendKitty, page.ScreencastFormatPng, 0},
		{backendSixel, page.ScreencastFormatJpeg, blockScreencastQuality},
	} {
		e.backend = tc.backend
		got := e.initialScreencastFormat()
		if got.format != tc.format || got.quality != tc.quality {
			t.Fatalf("backend %s format = {%s %d}, want {%s %d}", tc.backend, got.format, got.quality, tc.format, tc.quality)
		}
		e.screencastFmt = got
	}
}

// TestSixelFormatDoesNotDependOnWorkerCount proves every supported live decode-pool
// size keeps the Sixel wire format at JPEG q90.
func TestSixelFormatDoesNotDependOnWorkerCount(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"1", 1}, {"4", 4}, {"8", 8}} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(decodeWorkersEnv, tc.value)
			if got := decodeWorkerCount(); got != tc.want {
				t.Fatalf("decode workers = %d, want %d", got, tc.want)
			}
			e := &ChromiumEngine{backend: backendSixel}
			if got := e.initialScreencastFormat(); got.format != page.ScreencastFormatJpeg || got.quality != blockScreencastQuality {
				t.Fatalf("Sixel format = {%s %d}, want JPEG q%d", got.format, got.quality, blockScreencastQuality)
			}
		})
	}
}
