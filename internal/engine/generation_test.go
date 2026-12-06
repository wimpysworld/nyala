package engine

import (
	"image"
	"testing"

	"github.com/chromedp/cdproto/page"

	"github.com/wimpysworld/nyala/internal/render"
)

// TestComposeFramePairsPublishedGeneration proves composeFrame composes a
// published run set, then draws bitmap-only once the set drops to nil (the
// error hold expiring), so holdDecision's staleness bound keeps its authority.
func TestComposeFramePairsPublishedGeneration(t *testing.T) {
	e := &ChromiumEngine{backend: backendBlock, cols: 120, rows: 40, cellW: 8, cellH: 16}
	ts := &textSync{}
	want := []render.GlyphRun{{Col: 0, Row: 0, Text: "hi", X: 0, Y: 0}}
	ts.store(want, nil, 0)

	img := image.NewRGBA(image.Rect(0, 0, 8, 16))
	meta := &page.ScreencastFrameMetadata{ScrollOffsetY: 0}
	first := e.composeFrame(pendingFrame{img: img, meta: meta}, ts)
	if len(first.Text) != 1 || first.Text[0].Text != "hi" {
		t.Fatalf("published compose = %v, want the published run", first.Text)
	}

	// The error hold expired to nil: the compose draws the bitmap alone, so the
	// staleness bound wins.
	ts.store(nil, nil, 0)
	second := e.composeFrame(pendingFrame{img: img, meta: meta}, ts)
	if len(second.Text) != 0 {
		t.Fatalf("nil-run-set compose = %v, want bitmap-only", second.Text)
	}
}

// TestComposeFrameShiftsOnScrollMismatch proves the scroll path shifts the
// overlay onto the bitmap's scroll rather than holding it, so the crisp text
// tracks the moving page. The cell is 16 CSS px tall, so a bitmap scrolled 160
// CSS px past the snapshot moves every run up ten rows: a run at row 15 lands at row
// 5 and a run at row 0 scrolls off the top and is dropped.
func TestComposeFrameShiftsOnScrollMismatch(t *testing.T) {
	e := &ChromiumEngine{backend: backendBlock, cols: 120, rows: 40, cellW: 8, cellH: 16}
	ts := &textSync{}
	runs := []render.GlyphRun{
		{Col: 0, Row: 15, Text: "keep", X: 0, Y: 15 * 16},
		{Col: 0, Row: 0, Text: "gone", X: 0, Y: 0},
	}
	ts.store(runs, nil, 0)

	meta := &page.ScreencastFrameMetadata{ScrollOffsetY: 160}
	frame := e.composeFrame(pendingFrame{img: image.NewRGBA(image.Rect(0, 0, 8, 16)), meta: meta}, ts)
	if len(frame.Text) != 1 {
		t.Fatalf("scroll-mismatch compose folded %d runs, want 1 (the off-top run dropped)", len(frame.Text))
	}
	if frame.Text[0].Text != "keep" || frame.Text[0].Row != 5 {
		t.Fatalf("shifted run = %q at row %d, want \"keep\" at row 5 (15 - 10)", frame.Text[0].Text, frame.Text[0].Row)
	}
}
