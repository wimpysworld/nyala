package metrics

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFixtureGatesPartialOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.json")
	raw := []byte(`{"placement_gate":{"mean":0.25,"collisions":2},"paint_displace_gate":{"max_abs_v":1.5},"scroll_dance_gate":{"danced":3}}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFixtureGates(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Placement.Mean != 0.25 || got.Placement.Max != 1 || got.Placement.Collisions != 2 {
		t.Fatalf("placement gates = %+v", got.Placement)
	}
	if got.Paint.MeanH != 0.5 || got.Paint.MaxV != 1.5 {
		t.Fatalf("paint gates = %+v", got.Paint)
	}
	if got.Scroll.Danced != 3 || got.Scroll.Replacements != 0 {
		t.Fatalf("scroll gates = %+v", got.Scroll)
	}
}

func TestLoadFixtureGatesAllOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.json")
	raw := []byte(`{
		"placement_gate": {"mean": 0.25, "max": 1.75, "drifted": 3, "collisions": 2, "offgrid": 4},
		"paint_displace_gate": {"mean_abs_h": 0.75, "max_abs_h": 1.25, "mean_abs_v": 0.85, "max_abs_v": 1.5},
		"scroll_dance_gate": {"danced": 5, "replacements": 6}
	}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFixtureGates(path)
	if err != nil {
		t.Fatal(err)
	}
	want := FixtureGates{
		Placement: PlacementGate{Mean: 0.25, Max: 1.75, Drifted: 3, Collisions: 2, OffGrid: 4},
		Paint:     PaintGate{MeanH: 0.75, MaxH: 1.25, MeanV: 0.85, MaxV: 1.5},
		Scroll:    ScrollGate{Danced: 5, Replacements: 6},
	}
	if got != want {
		t.Fatalf("gates = %+v, want %+v", got, want)
	}
}

func TestFixtureGateBoundarySemantics(t *testing.T) {
	if CheckPlacementGate(PlacementStats{MeanAbsRightEdgeErr: 0.5}, DefaultFixtureGates().Placement) == nil {
		t.Fatal("placement equality must breach")
	}
	if CheckPaintGate(PaintDisplaceStats{MaxAbsV: 1}, DefaultFixtureGates().Paint) == nil {
		t.Fatal("paint equality must breach")
	}
	if CheckScrollGate(ScrollDanceStats{Runs: 1, Placements: 1}, DefaultFixtureGates().Scroll) != nil {
		t.Fatal("one initial placement is not a re-placement")
	}
}

// TestLoadCommittedFixtureGates checks LoadFixtureGates parses every committed
// corpus fixture cleanly.
func TestLoadCommittedFixtureGates(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "testdata", "corpus", "layout-*", "fixture.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("discover fixtures: %v", err)
	}
	for _, path := range paths {
		if _, err := LoadFixtureGates(path); err != nil {
			t.Errorf("LoadFixtureGates(%s): %v", filepath.Base(filepath.Dir(path)), err)
		}
	}
}
