package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
)

// TestHoverReadsCursor pins the pure decision of which mouse dispatches read
// the computed cursor: only a hover move, a move carrying MouseButtonNone.
// A press, release, wheel, or drag must never evaluate in the page.
func TestHoverReadsCursor(t *testing.T) {
	tests := []struct {
		name   string
		action MouseAction
		button MouseButton
		want   bool
	}{
		{"hover move", MouseActionMove, MouseButtonNone, true},
		{"left drag", MouseActionMove, MouseButtonLeft, false},
		{"middle drag", MouseActionMove, MouseButtonMiddle, false},
		{"right drag", MouseActionMove, MouseButtonRight, false},
		{"press", MouseActionPress, MouseButtonLeft, false},
		{"release", MouseActionRelease, MouseButtonLeft, false},
		{"wheel", MouseActionWheel, MouseButtonNone, false},
	}
	for _, tt := range tests {
		if got := hoverReadsCursor(tt.action, tt.button); got != tt.want {
			t.Errorf("hoverReadsCursor(%s) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestCursorCtxSource pins the pure context choice of the hover cursor read:
// the held layout-shift context wins, the cached fallback comes next, and a
// zero pair asks for a fresh isolated world.
func TestCursorCtxSource(t *testing.T) {
	tests := []struct {
		name         string
		held, cached runtime.ExecutionContextID
		want         runtime.ExecutionContextID
		wantCreate   bool
	}{
		{"held wins over cached", 7, 3, 7, false},
		{"held alone", 7, 0, 7, false},
		{"cached fallback", 0, 3, 3, false},
		{"neither, create", 0, 0, 0, true},
	}
	for _, tt := range tests {
		got, create := cursorCtxSource(tt.held, tt.cached)
		if got != tt.want || create != tt.wantCreate {
			t.Errorf("cursorCtxSource(%s) = (%d, %v), want (%d, %v)",
				tt.name, got, create, tt.want, tt.wantCreate)
		}
	}
}

// TestIsContextLostErr pins the invalidation predicate: only Chromium's
// "Cannot find context" evaluate error names a destroyed world.
func TestIsContextLostErr(t *testing.T) {
	if !isContextLostErr(errors.New("Cannot find context with specified id (-32000)")) {
		t.Error("context-lost error not recognised")
	}
	if isContextLostErr(errors.New("some other evaluate failure")) {
		t.Error("unrelated error treated as context lost")
	}
	if isContextLostErr(nil) {
		t.Error("nil error treated as context lost")
	}
}

// TestClearCursorCtx verifies cached cursor context invalidation for nil,
// active, and background tabs: a matching clear drops the context so the next
// hover recreates the world, a stale clear never clobbers a newer id, and a
// background tab clear leaves the active tab's context untouched.
func TestClearCursorCtx(t *testing.T) {
	e := New("")
	e.mu.Lock()
	e.cursorCtxID = 5
	e.mu.Unlock()
	e.clearCursorCtxForTab(nil, 5)
	e.mu.Lock()
	got := e.cursorCtxID
	e.mu.Unlock()
	if got != 0 {
		t.Errorf("cursorCtxID after matching clear = %d, want 0", got)
	}
	e.mu.Lock()
	e.cursorCtxID = 9
	e.mu.Unlock()
	e.clearCursorCtxForTab(nil, 5)
	e.mu.Lock()
	got = e.cursorCtxID
	e.mu.Unlock()
	if got != 9 {
		t.Errorf("cursorCtxID after stale clear = %d, want 9", got)
	}

	tabA := newTabEntry(t.Context(), "A", "", nil, false, "")
	tabA.cursorCtxID = 5
	tabB := newTabEntry(t.Context(), "B", "", nil, false, "")
	tabB.cursorCtxID = 5
	e.mu.Lock()
	e.tabs = []*tabEntry{tabA, tabB}
	e.tabByID = map[target.ID]*tabEntry{"A": tabA, "B": tabB}
	e.loadActiveTabLocked(tabA)
	e.mu.Unlock()

	e.clearCursorCtxForTab(tabB, 5)
	e.mu.Lock()
	gotActive, gotTabA, gotTabB := e.cursorCtxID, tabA.cursorCtxID, tabB.cursorCtxID
	e.mu.Unlock()
	if gotTabB != 0 || gotActive != 5 || gotTabA != 5 {
		t.Errorf("after background tab clear = (active=%d, tabA=%d, tabB=%d), want (5, 5, 0)", gotActive, gotTabA, gotTabB)
	}

	e.clearCursorCtxForTab(tabA, 3)
	e.mu.Lock()
	gotActive, gotTabA = e.cursorCtxID, tabA.cursorCtxID
	e.mu.Unlock()
	if gotActive != 5 || gotTabA != 5 {
		t.Errorf("after stale active tab clear = (active=%d, tabA=%d), want (5, 5)", gotActive, gotTabA)
	}

	e.clearCursorCtxForTab(tabA, 5)
	e.mu.Lock()
	gotActive, gotTabA = e.cursorCtxID, tabA.cursorCtxID
	e.mu.Unlock()
	if gotActive != 0 || gotTabA != 0 {
		t.Errorf("after matching active tab clear = (active=%d, tabA=%d), want (0, 0)", gotActive, gotTabA)
	}
}

// TestPointerCursorExpr pins the shape of the in-page read: it hits
// elementFromPoint at the dispatch position, reads only the cursor property,
// and guards a null element so getComputedStyle never throws.
func TestPointerCursorExpr(t *testing.T) {
	expr := pointerCursorExpr(84.5, 297)
	if !strings.Contains(expr, ".cursor") {
		t.Errorf("expression %q does not read .cursor", expr)
	}
	if !strings.Contains(expr, "elementFromPoint(84.5, 297)") {
		t.Errorf("expression %q does not call elementFromPoint at the point", expr)
	}
	if !strings.Contains(expr, "el ? getComputedStyle(el)") {
		t.Errorf("expression %q does not guard a null element", expr)
	}
	if strings.Contains(expr, "getComputedStyle(document.elementFromPoint") {
		t.Errorf("expression %q passes elementFromPoint straight to getComputedStyle, so a null element would throw", expr)
	}
}
