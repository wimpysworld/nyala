package viewer

import (
	"bytes"
	"image"
	"testing"

	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/render/block"
)

// TestResolveScheme asserts the interactive --blocks resolution: quadrant maps
// straight through, auto and sextant render sextant on a supported terminal
// and degrade to quadrant on an unsupported one.
func TestResolveScheme(t *testing.T) {
	supportedEnv := []string{"TERM=xterm-kitty"}
	unsupportedEnv := []string{"TERM=xterm-256color"}
	cases := []struct {
		name   string
		blocks string
		env    []string
		scheme block.Scheme
	}{
		{"quadrant", "quadrant", supportedEnv, block.SchemeQuadrant},
		{"auto supported", "auto", supportedEnv, block.SchemeSextant},
		{"auto unsupported", "auto", unsupportedEnv, block.SchemeQuadrant},
		{"sextant supported", "sextant", supportedEnv, block.SchemeSextant},
		{"sextant unsupported", "sextant", unsupportedEnv, block.SchemeQuadrant},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveScheme(c.blocks, c.env); got != c.scheme {
				t.Errorf("resolveScheme(%q, env) = %d, want %d", c.blocks, got, c.scheme)
			}
		})
	}
}

// frameWith builds a frame whose bitmap width tags its identity, so a test can
// assert which queued frame survived the drain.
func frameWith(id int) render.Frame {
	return render.Frame{Img: image.NewRGBA(image.Rect(0, 0, id, 1))}
}

func TestDrainFramesKeepsNewest(t *testing.T) {
	frames := make(chan render.Frame, 4)
	frames <- frameWith(2)
	frames <- frameWith(3)
	frames <- frameWith(4)

	got, drained, ok := drainFrames(frames, frameWith(1))
	if !ok {
		t.Fatal("drainFrames reported close on an open channel")
	}
	if w := got.Img.Bounds().Dx(); w != 4 {
		t.Fatalf("kept frame id = %d, want 4 (newest)", w)
	}
	if drained != 3 {
		t.Fatalf("drained count = %d, want 3 (coalesced frames feed the badge total)", drained)
	}
	if len(frames) != 0 {
		t.Fatalf("frames left queued = %d, want 0", len(frames))
	}
}

func TestDrainFramesNoQueueReturnsReceived(t *testing.T) {
	frames := make(chan render.Frame, 1)

	got, drained, ok := drainFrames(frames, frameWith(7))
	if !ok {
		t.Fatal("drainFrames reported close on an open channel")
	}
	if w := got.Img.Bounds().Dx(); w != 7 {
		t.Fatalf("kept frame id = %d, want 7 (received)", w)
	}
	if drained != 0 {
		t.Fatalf("drained count = %d, want 0 (nothing queued)", drained)
	}
}

func TestDrainFramesClosedMidDrainStops(t *testing.T) {
	frames := make(chan render.Frame, 2)
	frames <- frameWith(5)
	close(frames)

	got, _, ok := drainFrames(frames, frameWith(1))
	if ok {
		t.Fatal("drainFrames did not report close")
	}
	// The newest seen before close is returned; the caller stops the loop on !ok.
	if w := got.Img.Bounds().Dx(); w != 5 {
		t.Fatalf("returned frame id = %d, want 5 (last before close)", w)
	}
}

// TestHandleTabChangeResetsMenuSelectionOnCommandListChange reproduces the
// menu retargeting bug where losing an inactive tab while Close Tab is
// selected leaves menuSel pointing at Quit in the one-tab menu.
func TestHandleTabChangeResetsMenuSelectionOnCommandListChange(t *testing.T) {
	eng := &tabTestEngine{
		state: TabState{
			Active: 0,
			Count:  2,
			Tabs: []TabInfo{
				{ID: "t1"},
				{ID: "t2"},
			},
		},
	}
	st := NewState(80, 24)
	s := &streamSession{
		eng:             eng,
		st:              &st,
		tty:             &bytes.Buffer{},
		lastActiveTabID: "t1",
		lastTabCount:    2,
	}

	s.enterMenu()
	// Select Close Tab (index 4 in the multi-tab menu, same index as Quit in the one-tab menu).
	s.menuSel = 4
	eng.state = TabState{Active: 0, Count: 1, Tabs: []TabInfo{{ID: "t1"}}}
	s.handleTabChange(true)
	if s.menuSel != 0 {
		t.Fatalf("menuSel after 2->1 tab change = %d, want 0", s.menuSel)
	}
	if s.handleKey(keyEvent{b: keyEnter}) {
		t.Fatal("Enter after 2->1 inactive tab close quit the session")
	}

	// Opening an inactive tab from 1->2 also changes the command list and resets menuSel.
	s.enterMenu()
	s.menuSel = 3 // About in the one-tab menu, Next Tab in the multi-tab menu.
	eng.state = TabState{Active: 0, Count: 2, Tabs: []TabInfo{{ID: "t1"}, {ID: "t2"}}}
	s.handleTabChange(true)
	if s.menuSel != 0 {
		t.Fatalf("menuSel after 1->2 tab change = %d, want 0", s.menuSel)
	}

	// Changing between multi-tab counts (2->3) leaves the menu commands and selection intact.
	s.menuSel = 4
	eng.state = TabState{Active: 0, Count: 3, Tabs: []TabInfo{{ID: "t1"}, {ID: "t2"}, {ID: "t3"}}}
	s.handleTabChange(true)
	if s.menuSel != 4 {
		t.Fatalf("menuSel after 2->3 tab change = %d, want 4", s.menuSel)
	}
}

// TestWaitForNavigateIgnoresUnrecognisedAPC reproduces the startup abort where
// a non-OK Kitty APC reply with an unknown or missing image id arrives before
// Navigate finishes.
func TestWaitForNavigateIgnoresUnrecognisedAPC(t *testing.T) {
	st := NewState(6, 3)
	st.tmuxKittyProbePending = true
	s := &streamSession{st: &st, tty: &bytes.Buffer{}}

	keys := make(chan keyEvent)
	navigated := make(chan error, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- s.waitForNavigate(nil, keys, navigated)
	}()
	for _, ev := range []keyEvent{
		{apc: "i=99;EBADF:unrelated"},
		{apc: "EINVAL:missing id"},
		{},
	} {
		select {
		case keys <- ev:
		case err := <-errCh:
			t.Fatalf("waitForNavigate aborted on unrecognised APC: %v", err)
		}
	}
	navigated <- nil
	if err := <-errCh; err != nil {
		t.Fatalf("waitForNavigate: %v", err)
	}
	if !st.tmuxKittyProbePending {
		t.Fatal("unrecognised APC cleared tmuxKittyProbePending")
	}
}
