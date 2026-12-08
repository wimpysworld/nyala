package engine

import (
	"testing"

	"github.com/chromedp/cdproto/page"
)

// TestInitialScreencastFormatBackendMatrix pins the format policy per backend
// and kitty-shm decode mode: Block, Sixel, and iTerm2 run JPEG q90 regardless
// of a stale kittyDecode flag, while Kitty runs JPEG q90 in shm mode and PNG
// in direct mode.
func TestInitialScreencastFormatBackendMatrix(t *testing.T) {
	cases := []struct {
		name        string
		backend     backend
		kittyDecode bool
		wantFormat  page.ScreencastFormat
		wantQual    int
	}{
		{"block", backendBlock, false, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"block shm flag", backendBlock, true, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"kitty direct", backendKitty, false, page.ScreencastFormatPng, 0},
		{"kitty shm", backendKitty, true, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"sixel", backendSixel, false, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"sixel stale shm flag", backendSixel, true, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"iterm2 jpeg", backendITerm2, false, page.ScreencastFormatJpeg, blockScreencastQuality},
		{"iterm2 stale kitty shm flag", backendITerm2, true, page.ScreencastFormatJpeg, blockScreencastQuality},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &ChromiumEngine{backend: tc.backend, kittyDecode: tc.kittyDecode}
			got := e.initialScreencastFormat()
			if got.format != tc.wantFormat || got.quality != tc.wantQual {
				t.Fatalf("format = {%s %d}, want {%s %d}", got.format, got.quality, tc.wantFormat, tc.wantQual)
			}
		})
	}
}
