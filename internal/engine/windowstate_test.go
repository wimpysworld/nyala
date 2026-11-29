package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/browser"
)

func errWindowNotNormal() error {
	return &cdproto.Error{
		Code:    -32000,
		Message: "Restore window to normal state before setting content size",
	}
}

func TestSetContentsSizeNormalFastPath(t *testing.T) {
	var sizeCalls, getCalls, setBoundsCalls int
	ops := windowSizingOps{
		setContentsSize: func(_ context.Context, id browser.WindowID, w, h int64) error {
			sizeCalls++
			if id != 7 || w != 1280 || h != 720 {
				t.Fatalf("unexpected sizing args: id=%d w=%d h=%d", id, w, h)
			}
			return nil
		},
		getWindowBounds: func(_ context.Context, _ browser.WindowID) (*browser.Bounds, error) {
			getCalls++
			return &browser.Bounds{WindowState: browser.WindowStateNormal}, nil
		},
		setWindowBounds: func(_ context.Context, _ browser.WindowID, _ *browser.Bounds) error {
			setBoundsCalls++
			return nil
		},
		restoreTimeout: 50 * time.Millisecond,
		pollInterval:   time.Millisecond,
	}

	if err := setContentsSizeWithRestore(context.Background(), 7, 1280, 720, ops); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sizeCalls != 1 || getCalls != 0 || setBoundsCalls != 0 {
		t.Fatalf("unexpected call counts: size=%d get=%d setBounds=%d", sizeCalls, getCalls, setBoundsCalls)
	}
}

func TestSetContentsSizeRestoresNonNormalStates(t *testing.T) {
	states := []browser.WindowState{
		browser.WindowStateMaximized,
		browser.WindowStateFullscreen,
		browser.WindowStateMinimized,
	}
	for _, initial := range states {
		t.Run(string(initial), func(t *testing.T) {
			current := initial
			var sizeCalls, getCalls, setBoundsCalls int
			pollsAfterRestore := 0

			ops := windowSizingOps{
				setContentsSize: func(_ context.Context, id browser.WindowID, w, h int64) error {
					sizeCalls++
					if id != 42 || w != 1024 || h != 768 {
						t.Fatalf("unexpected sizing args: id=%d w=%d h=%d", id, w, h)
					}
					if current != browser.WindowStateNormal {
						return errWindowNotNormal()
					}
					return nil
				},
				getWindowBounds: func(_ context.Context, id browser.WindowID) (*browser.Bounds, error) {
					getCalls++
					if id != 42 {
						t.Fatalf("unexpected window id: %d", id)
					}
					if setBoundsCalls > 0 {
						pollsAfterRestore++
						if pollsAfterRestore >= 2 {
							current = browser.WindowStateNormal
						}
					}
					return &browser.Bounds{WindowState: current}, nil
				},
				setWindowBounds: func(_ context.Context, id browser.WindowID, b *browser.Bounds) error {
					setBoundsCalls++
					if id != 42 {
						t.Fatalf("unexpected window id: %d", id)
					}
					if b == nil || b.WindowState != browser.WindowStateNormal {
						t.Fatalf("expected normal window state, got %+v", b)
					}
					if b.Left != 0 || b.Top != 0 || b.Width != 0 || b.Height != 0 {
						t.Fatalf("restore bounds must omit geometry fields, got %+v", b)
					}
					return nil
				},
				restoreTimeout: 200 * time.Millisecond,
				pollInterval:   time.Millisecond,
			}

			if err := setContentsSizeWithRestore(context.Background(), 42, 1024, 768, ops); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if sizeCalls != 2 {
				t.Fatalf("expected 2 setContentsSize calls, got %d", sizeCalls)
			}
			if setBoundsCalls != 1 {
				t.Fatalf("expected 1 setWindowBounds call, got %d", setBoundsCalls)
			}
			if getCalls < 2 {
				t.Fatalf("expected getWindowBounds before and after restore, got %d", getCalls)
			}
		})
	}
}

func TestSetContentsSizePreservesOriginalError(t *testing.T) {
	origErr := errors.New("original sizing failure")
	cases := []struct {
		name      string
		bounds    *browser.Bounds
		boundsErr error
	}{
		{name: "bounds_error", boundsErr: errors.New("bounds unavailable")},
		{name: "nil_bounds", bounds: nil},
		{name: "empty_state", bounds: &browser.Bounds{}},
		{name: "already_normal", bounds: &browser.Bounds{WindowState: browser.WindowStateNormal}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sizeCalls, setBoundsCalls int
			ops := windowSizingOps{
				setContentsSize: func(_ context.Context, _ browser.WindowID, _, _ int64) error {
					sizeCalls++
					return origErr
				},
				getWindowBounds: func(_ context.Context, _ browser.WindowID) (*browser.Bounds, error) {
					return tc.bounds, tc.boundsErr
				},
				setWindowBounds: func(_ context.Context, _ browser.WindowID, _ *browser.Bounds) error {
					setBoundsCalls++
					return nil
				},
				restoreTimeout: 50 * time.Millisecond,
				pollInterval:   time.Millisecond,
			}

			err := setContentsSizeWithRestore(context.Background(), 9, 800, 600, ops)
			if !errors.Is(err, origErr) {
				t.Fatalf("expected original error %v, got %v", origErr, err)
			}
			if sizeCalls != 1 || setBoundsCalls != 0 {
				t.Fatalf("expected 1 size call and 0 restore calls, got size=%d restore=%d", sizeCalls, setBoundsCalls)
			}
		})
	}
}

func TestSetContentsSizeSetWindowBoundsError(t *testing.T) {
	restoreErr := errors.New("wm denied restore")
	var sizeCalls int
	ops := windowSizingOps{
		setContentsSize: func(_ context.Context, _ browser.WindowID, _, _ int64) error {
			sizeCalls++
			return errWindowNotNormal()
		},
		getWindowBounds: func(_ context.Context, _ browser.WindowID) (*browser.Bounds, error) {
			return &browser.Bounds{WindowState: browser.WindowStateMaximized}, nil
		},
		setWindowBounds: func(_ context.Context, _ browser.WindowID, _ *browser.Bounds) error {
			return restoreErr
		},
		restoreTimeout: 50 * time.Millisecond,
		pollInterval:   time.Millisecond,
	}

	err := setContentsSizeWithRestore(context.Background(), 11, 800, 600, ops)
	if !errors.Is(err, restoreErr) {
		t.Fatalf("expected wrapped restore error %v, got %v", restoreErr, err)
	}
	if sizeCalls != 1 {
		t.Fatalf("expected no retry when restore fails, got %d calls", sizeCalls)
	}
}

func TestSetContentsSizeTimeoutRetriesOnce(t *testing.T) {
	var sizeCalls, setBoundsCalls int
	retryErr := errWindowNotNormal()
	ops := windowSizingOps{
		setContentsSize: func(_ context.Context, _ browser.WindowID, _, _ int64) error {
			sizeCalls++
			return retryErr
		},
		getWindowBounds: func(_ context.Context, _ browser.WindowID) (*browser.Bounds, error) {
			return &browser.Bounds{WindowState: browser.WindowStateMaximized}, nil
		},
		setWindowBounds: func(_ context.Context, _ browser.WindowID, _ *browser.Bounds) error {
			setBoundsCalls++
			return nil
		},
		restoreTimeout: 10 * time.Millisecond,
		pollInterval:   2 * time.Millisecond,
	}

	err := setContentsSizeWithRestore(context.Background(), 15, 800, 600, ops)
	if !errors.Is(err, retryErr) {
		t.Fatalf("expected retry error %v, got %v", retryErr, err)
	}
	if sizeCalls != 2 || setBoundsCalls != 1 {
		t.Fatalf("expected 2 size calls and 1 restore call, got size=%d restore=%d", sizeCalls, setBoundsCalls)
	}
}

func TestSetContentsSizeContextCancelStopsWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var sizeCalls int
	ops := windowSizingOps{
		setContentsSize: func(_ context.Context, _ browser.WindowID, _, _ int64) error {
			sizeCalls++
			return errWindowNotNormal()
		},
		getWindowBounds: func(_ context.Context, _ browser.WindowID) (*browser.Bounds, error) {
			return &browser.Bounds{WindowState: browser.WindowStateFullscreen}, nil
		},
		setWindowBounds: func(_ context.Context, _ browser.WindowID, _ *browser.Bounds) error {
			cancel()
			return nil
		},
		restoreTimeout: time.Second,
		pollInterval:   5 * time.Millisecond,
	}

	err := setContentsSizeWithRestore(ctx, 19, 800, 600, ops)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if sizeCalls != 1 {
		t.Fatalf("expected no retry after cancellation, got %d calls", sizeCalls)
	}
}

func TestResizeRecoversFromMaximisedWindowWithoutRebuild(t *testing.T) {
	e, ctx := newStreamControlTestEngine(t)

	state := browser.WindowStateMaximized
	var sizeCalls, restoreCalls, startCalls int
	e.windowID = 23
	e.stopScreencastOp = func(context.Context) error { return nil }
	e.startScreencastOp = func(context.Context, int, int, screencastFmt) error {
		startCalls++
		return nil
	}
	e.applySizingOp = func(callCtx context.Context, windowID browser.WindowID, surfW, surfH int, z float64) error {
		cssW, cssH, _, _ := paintedSurface(surfW, surfH, z)
		return setContentsSizeWithRestore(callCtx, windowID, int64(cssW), int64(cssH), windowSizingOps{
			setContentsSize: func(_ context.Context, _ browser.WindowID, _, _ int64) error {
				sizeCalls++
				if state != browser.WindowStateNormal {
					return errWindowNotNormal()
				}
				return nil
			},
			getWindowBounds: func(_ context.Context, _ browser.WindowID) (*browser.Bounds, error) {
				return &browser.Bounds{WindowState: state}, nil
			},
			setWindowBounds: func(_ context.Context, _ browser.WindowID, b *browser.Bounds) error {
				restoreCalls++
				state = b.WindowState
				return nil
			},
			restoreTimeout: 50 * time.Millisecond,
			pollInterval:   time.Millisecond,
		})
	}

	e.Resize(120, 40)

	if ctx.Err() != nil {
		t.Fatalf("resize should recover without cancelling session: %v", ctx.Err())
	}
	if restoreCalls != 1 || sizeCalls != 2 || startCalls != 1 {
		t.Fatalf("unexpected counts: restore=%d size=%d start=%d", restoreCalls, sizeCalls, startCalls)
	}
}
