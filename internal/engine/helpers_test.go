package engine

import (
	"image"
	"image/draw"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
)

type backend = render.Backend

const (
	backendBlock  = render.BackendBlock
	backendSixel  = render.BackendSixel
	backendKitty  = render.BackendKitty
	backendITerm2 = render.BackendITerm2
)

// TabInfo describes one browser tab owned by a ChromiumEngine.
type TabInfo struct {
	// ID is the CDP target identifier for this tab.
	ID string
	// Title is the last recorded page title, empty when unset.
	Title string
	// URL is the last committed main-frame URL, falling back to the tab's launch URL.
	URL string
}

// TabState is a snapshot of the tabs owned by a ChromiumEngine and which one is active.
type TabState struct {
	// Active is the zero-based index of the active tab, or -1 when no tabs exist.
	Active int
	// Count is the number of owned tabs.
	Count int
	// Tabs lists the owned tabs in stable display order.
	Tabs []TabInfo
}

// TabState returns a snapshot of the tabs owned by the engine and which tab is
// active. It takes only the state lock and never waits on Chromium.
func (e *ChromiumEngine) TabState() TabState {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.tabs) == 0 {
		return TabState{Active: -1}
	}
	state := TabState{
		Active: -1,
		Count:  len(e.tabs),
		Tabs:   make([]TabInfo, len(e.tabs)),
	}
	for i, tab := range e.tabs {
		u := tab.currentURL
		if u == "" {
			u = tab.launchURL
		}
		state.Tabs[i] = TabInfo{
			ID:    string(tab.id),
			Title: tab.currentTitle,
			URL:   u,
		}
		if tab.id == e.activeTabID {
			state.Active = i
		}
	}
	return state
}

// SetCellPx records the resolved terminal cell pixel size for tests.
func (e *ChromiumEngine) SetCellPx(w, h int) {
	e.mu.Lock()
	e.cellW, e.cellH = w, h
	e.mu.Unlock()
}

// Resize updates the terminal grid in cells and restarts an active stream for tests.
func (e *ChromiumEngine) Resize(cols, rows int) {
	e.screencastCtl.Lock()
	defer e.screencastCtl.Unlock()
	e.mu.Lock()
	e.cols, e.rows = cols, rows
	streaming := e.screencastStartedLocked()
	e.mu.Unlock()
	if streaming {
		_ = e.restartStreamLocked()
	}
}

// SetBackend switches the active backend and restarts an active stream for tests.
func (e *ChromiumEngine) SetBackend(backend render.Backend) {
	e.screencastCtl.Lock()
	defer e.screencastCtl.Unlock()
	e.mu.Lock()
	e.backend = backend
	streaming := e.screencastStartedLocked()
	e.mu.Unlock()
	if streaming {
		_ = e.restartStreamLocked()
	}
}

func recvFrame(t *testing.T, frames <-chan render.Frame) render.Frame {
	t.Helper()
	select {
	case frame := <-frames:
		return frame
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for frame")
		return render.Frame{}
	}
}

// imageToRGBA returns an RGBA image without copying an existing RGBA source.
func imageToRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba
}

// initialScreencastFormat reads the active backend under the engine lock.
func (e *ChromiumEngine) initialScreencastFormat() screencastFmt {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.initialScreencastFormatLocked()
}

// buildStylesheetScript builds the production stylesheet with text paint hidden.
func buildStylesheetScript(fontBytes []byte, cellW, cellH float64) string {
	return buildStylesheetScriptWithPaint(fontBytes, cellW, cellH, false)
}
