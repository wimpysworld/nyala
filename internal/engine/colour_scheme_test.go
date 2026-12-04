package engine

import (
	"context"
	"slices"
	"testing"

	"github.com/chromedp/cdproto/emulation"
)

// TestColourSchemeMediaParams verifies Emulation.setEmulatedMedia parameter
// construction for valid DEC 2031 schemes and ensures empty or invalid values
// emit no override so Chromium keeps its default.
func TestColourSchemeMediaParams(t *testing.T) {
	t.Parallel()
	for _, scheme := range []string{"dark", "light"} {
		params := colourSchemeMediaParams(scheme)
		if params == nil {
			t.Fatalf("colourSchemeMediaParams(%q) = nil, want prefers-color-scheme override", scheme)
		}
		if len(params.Features) != 1 || params.Features[0].Name != "prefers-color-scheme" || params.Features[0].Value != scheme {
			t.Fatalf("colourSchemeMediaParams(%q).Features = %#v, want [{prefers-color-scheme %s}]", scheme, params.Features, scheme)
		}
	}
	for _, bad := range []string{"", "auto", "DARK", "1"} {
		if params := colourSchemeMediaParams(bad); params != nil {
			t.Fatalf("colourSchemeMediaParams(%q) = %#v, want nil", bad, params)
		}
	}
}

// TestColourSchemeStartupAndRecoverySync verifies that unset schemes issue no
// CDP override, startup applies the recorded scheme before sessionActive flips,
// a mid-startup live switch is applied in order rather than dropped, and
// teardownSession preserves the scheme for crash recovery.
func TestColourSchemeStartupAndRecoverySync(t *testing.T) {
	t.Parallel()

	t.Run("unset issues no CDP call", func(t *testing.T) {
		calls := 0
		e := New("")
		e.emulateMediaOp = func(context.Context, *emulation.SetEmulatedMediaParams) error {
			calls++
			return nil
		}
		if err := e.activateSession(context.Background(), nil); err != nil {
			t.Fatalf("activateSession: %v", err)
		}
		if calls != 0 {
			t.Fatalf("emulateMediaOp called %d times when scheme unset, want 0", calls)
		}
	})

	t.Run("startup, mid-startup switch, and post-teardown recovery", func(t *testing.T) {
		var applied []string
		e := New("")
		e.SetColourScheme("dark")

		firstCall := true
		e.emulateMediaOp = func(_ context.Context, params *emulation.SetEmulatedMediaParams) error {
			if e.sessionActive {
				t.Error("activateSession called emulateMediaOp after sessionActive became true")
			}
			val := params.Features[0].Value
			applied = append(applied, val)
			if firstCall {
				firstCall = false
				// Simulate a live DEC 2031 toggle arriving while startup is
				// still applying the initial preference.
				e.SetColourScheme("light")
			}
			return nil
		}

		if err := e.activateSession(context.Background(), func() {
			e.ctx = context.Background()
			e.reSnap = make(chan struct{}, 1)
		}); err != nil {
			t.Fatalf("initial activateSession: %v", err)
		}
		if want := []string{"dark", "light"}; !slices.Equal(applied, want) {
			t.Fatalf("startup applied = %v, want %v", applied, want)
		}

		// Crash teardown must retain the latest scheme for the rebuilt session.
		e.teardownSession()
		applied = applied[:0]
		if err := e.activateSession(context.Background(), func() {
			e.ctx = context.Background()
			e.reSnap = make(chan struct{}, 1)
		}); err != nil {
			t.Fatalf("recovery activateSession: %v", err)
		}
		if want := []string{"light"}; !slices.Equal(applied, want) {
			t.Fatalf("recovery applied = %v, want %v", applied, want)
		}
	})
}

// TestSetColourSchemeLiveDispatchPokesReSnap verifies a live scheme switch
// dispatches Emulation.setEmulatedMedia with a bounded context and pokes
// reSnap so the Block text overlay refreshes glyph foreground colours, while
// empty or invalid inputs issue no CDP call and do not poke reSnap.
func TestSetColourSchemeLiveDispatchPokesReSnap(t *testing.T) {
	t.Parallel()
	reSnap := make(chan struct{}, 1)
	var applied []string
	var sawDeadline bool
	e := New("")
	e.ctx = context.Background()
	e.sessionActive = true
	e.reSnap = reSnap
	e.emulateMediaOp = func(ctx context.Context, params *emulation.SetEmulatedMediaParams) error {
		_, sawDeadline = ctx.Deadline()
		applied = append(applied, params.Features[0].Value)
		return nil
	}

	e.SetColourScheme("")
	e.SetColourScheme("invalid")
	if len(applied) != 0 {
		t.Fatalf("invalid schemes dispatched %v, want none", applied)
	}
	select {
	case <-reSnap:
		t.Fatal("invalid schemes poked reSnap")
	default:
	}

	e.SetColourScheme("dark")
	if want := []string{"dark"}; !slices.Equal(applied, want) {
		t.Fatalf("live applied = %v, want %v", applied, want)
	}
	if !sawDeadline {
		t.Fatal("live emulateMediaOp ran without inputDispatchTimeout deadline")
	}
	select {
	case <-reSnap:
	default:
		t.Fatal("live SetColourScheme did not poke reSnap")
	}
}
