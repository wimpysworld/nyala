package render

import "testing"

func TestBlockCaptureSize(t *testing.T) {
	cases := []struct {
		name         string
		scheme       BlockScheme
		cols, rows   int
		wantW, wantH int
	}{
		{"quadrant 80x24", BlockQuadrant, 80, 24, 160, 96},
		{"quadrant 1x1", BlockQuadrant, 1, 1, 2, 4},
		{"sextant 80x24", BlockSextant, 80, 24, 160, 72},
		{"sextant 1x1", BlockSextant, 1, 1, 2, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotW, gotH := BlockCaptureSize(c.scheme, c.cols, c.rows)
			if gotW != c.wantW || gotH != c.wantH {
				t.Errorf("BlockCaptureSize(%v, %d, %d) = (%d, %d), want (%d, %d)",
					c.scheme, c.cols, c.rows, gotW, gotH, c.wantW, c.wantH)
			}
		})
	}
}
