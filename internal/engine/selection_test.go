package engine

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/target"
)

// TestBuildSelectionScriptSubstitutesCap pins the one substitution the selection
// script takes: the read cap replaces its placeholder, so the page refuses an
// oversized selection instead of shipping it over the wire.
func TestBuildSelectionScriptSubstitutesCap(t *testing.T) {
	got := buildSelectionScript()

	if strings.Contains(got, selectionMaxPlaceholder) {
		t.Fatal("the selection script kept its cap placeholder")
	}
	if !strings.Contains(got, strconv.Itoa(selectionMaxBytes)) {
		t.Fatalf("the selection script does not carry the %d-byte cap", selectionMaxBytes)
	}
}

// TestSelectionScriptNeverReadsClipboard pins the security boundary on
// selection.js: it intercepts page copy payloads without ever calling a
// clipboard-read API or writing back into the document.
func TestSelectionScriptNeverReadsClipboard(t *testing.T) {
	for _, banned := range []string{"readText", "clipboard.read(", "execCommand", "document.write"} {
		if strings.Contains(selectionSource, banned) {
			t.Fatalf("the selection script references %q, which a selection copy must never touch", banned)
		}
	}
	if !strings.Contains(selectionSource, "getSelection()") {
		t.Fatal("the selection script does not carry the DOM selection fallback")
	}
}

// TestDescendantIframeTargetsScopesToActiveTab verifies that OOPIF target
// discovery only returns iframe targets whose ParentID chain reaches the active
// tab, preventing cross-tab or cross-instance target leakage.
func TestDescendantIframeTargetsScopesToActiveTab(t *testing.T) {
	const (
		activeTab  = target.ID("tab-active")
		siblingTab = target.ID("tab-sibling")
		otherInst  = target.ID("tab-other-instance")
	)

	infos := []*target.Info{
		{TargetID: activeTab, Type: "page"},
		{TargetID: siblingTab, Type: "page"},
		{TargetID: otherInst, Type: "page"},
		// Direct OOPIF child of the active tab.
		{TargetID: "iframe-direct", Type: "iframe", ParentID: activeTab},
		// Nested OOPIF grandchild of the active tab.
		{TargetID: "iframe-nested", Type: "iframe", ParentID: "iframe-direct"},
		// Sibling tab OOPIF and another Nyala instance's OOPIF: must be excluded.
		{TargetID: "iframe-sibling", Type: "iframe", ParentID: siblingTab},
		{TargetID: "iframe-other", Type: "iframe", ParentID: otherInst},
		// Non-iframe targets under the active tab: must be excluded.
		{TargetID: "worker-active", Type: "worker", ParentID: activeTab},
		{TargetID: "page-child", Type: "page", ParentID: activeTab},
		// OpenerID link without ParentID: must be excluded.
		{TargetID: "iframe-opener-only", Type: "iframe", OpenerID: activeTab},
		// Cycle in ParentID chain: must terminate without matching.
		{TargetID: "iframe-cyc-a", Type: "iframe", ParentID: "iframe-cyc-b"},
		{TargetID: "iframe-cyc-b", Type: "iframe", ParentID: "iframe-cyc-a"},
	}

	// Chain exceeding selectionMaxFrameDepth (depth 9 from activeTab): excluded.
	prev := target.ID("iframe-direct")
	for i := 2; i <= selectionMaxFrameDepth; i++ {
		id := target.ID("iframe-depth-" + strconv.Itoa(i))
		infos = append(infos, &target.Info{TargetID: id, Type: "iframe", ParentID: prev})
		prev = id
	}
	infos = append(infos, &target.Info{TargetID: "iframe-too-deep", Type: "iframe", ParentID: prev})

	got := descendantIframeTargets(infos, activeTab)
	want := []target.ID{
		"iframe-direct",
		"iframe-nested",
		"iframe-depth-2",
		"iframe-depth-3",
		"iframe-depth-4",
		"iframe-depth-5",
		"iframe-depth-6",
		"iframe-depth-7",
		"iframe-depth-8",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("descendantIframeTargets = %v, want %v", got, want)
	}

	if empty := descendantIframeTargets(infos, ""); len(empty) != 0 {
		t.Fatalf("descendantIframeTargets with empty active tab = %v, want empty", empty)
	}
}
