package engine

import (
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
)

// TestTitleFromTargetInfo verifies the pure decision the target-info listener
// applies: record for the engine's own target when the title differs, and skip
// a nil info, another target, or an unchanged title.
func TestTitleFromTargetInfo(t *testing.T) {
	own := target.ID("OWN")
	cases := []struct {
		name    string
		info    *target.Info
		current string
		want    string
		ok      bool
	}{
		{name: "nil info", info: nil, ok: false},
		{name: "other target", info: &target.Info{TargetID: "OTHER", Title: "New"}, ok: false},
		{name: "changed title", info: &target.Info{TargetID: own, Title: "New"}, current: "Old", want: "New", ok: true},
		{name: "unchanged title", info: &target.Info{TargetID: own, Title: "Same"}, current: "Same", ok: false},
		{name: "cleared title", info: &target.Info{TargetID: own, Title: ""}, current: "Old", want: "", ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := titleFromTargetInfo(tc.info, own, tc.current)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("titleFromTargetInfo = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestRecordTitleForContext verifies the stale-read guard: a title read that
// carries the live session's context id records, while a read from a torn-down
// session or a superseded isolated world is discarded.
func TestRecordTitleForContext(t *testing.T) {
	e := &ChromiumEngine{}
	e.sessionActive = true
	e.layoutShiftCtxID = runtime.ExecutionContextID(7)

	e.recordTitleForContext(7, "Live")
	if got := e.CurrentTitle(); got != "Live" {
		t.Fatalf("title after current-token record = %q, want %q", got, "Live")
	}

	// A read from a superseded world must not record.
	e.recordTitleForContext(3, "Stale World")
	if got := e.CurrentTitle(); got != "Live" {
		t.Fatalf("title after stale-world record = %q, want %q", got, "Live")
	}

	// A read that completes after teardown must not record, even when a rebuilt
	// session reuses the same context id.
	e.sessionActive = false
	e.layoutShiftCtxID = 0
	e.recordTitleForContext(7, "Dead Session")
	if got := e.CurrentTitle(); got != "Live" {
		t.Fatalf("title after dead-session record = %q, want %q", got, "Live")
	}

	// A rebuilt session with a fresh world records again.
	e.sessionActive = true
	e.layoutShiftCtxID = runtime.ExecutionContextID(9)
	e.recordTitleForContext(9, "Rebuilt")
	if got := e.CurrentTitle(); got != "Rebuilt" {
		t.Fatalf("title after rebuilt record = %q, want %q", got, "Rebuilt")
	}
}
