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
