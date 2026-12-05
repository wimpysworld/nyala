package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"

	"github.com/wimpysworld/nyala/internal/render"
)

func TestTabTargetAdoptionFilter(t *testing.T) {
	t.Parallel()
	owned := map[target.ID]*tabEntry{
		"own-1": {id: "own-1"},
		"own-2": {id: "own-2"},
	}

	cases := []struct {
		name string
		info *target.Info
		want bool
	}{
		{
			name: "nil target info",
			info: nil,
			want: false,
		},
		{
			name: "popup opened by owned tab",
			info: &target.Info{TargetID: "pop-1", Type: "page", OpenerID: "own-1", CanAccessOpener: true},
			want: true,
		},
		{
			name: "blank link opened by owned tab without opener access",
			info: &target.Info{TargetID: "tab-3", Type: "page", OpenerID: "own-2", CanAccessOpener: false},
			want: true,
		},
		{
			name: "sibling instance top-level target has no opener",
			info: &target.Info{TargetID: "sib-1", Type: "page", OpenerID: ""},
			want: false,
		},
		{
			name: "popup opened by sibling instance target",
			info: &target.Info{TargetID: "sib-pop", Type: "page", OpenerID: "sib-1"},
			want: false,
		},
		{
			name: "already owned target is ignored",
			info: &target.Info{TargetID: "own-2", Type: "page", OpenerID: "own-1"},
			want: false,
		},
		{
			name: "non-page target is ignored",
			info: &target.Info{TargetID: "worker-1", Type: "service_worker", OpenerID: "own-1"},
			want: false,
		},
		{
			name: "iframe target is ignored",
			info: &target.Info{TargetID: "iframe-1", Type: "iframe", OpenerID: "own-1"},
			want: false,
		},
		{
			name: "prerender subtype is ignored",
			info: &target.Info{TargetID: "pre-1", Type: "page", Subtype: "prerender", OpenerID: "own-1"},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := shouldAdoptTarget(tc.info, owned); got != tc.want {
				t.Fatalf("shouldAdoptTarget(%+v) = %v, want %v", tc.info, got, tc.want)
			}
		})
	}
}

func TestTabFocusSelection(t *testing.T) {
	t.Parallel()
	tabA := &tabEntry{id: "A"}
	tabB := &tabEntry{id: "B"}
	tabC := &tabEntry{id: "C"}

	if got := nextFocusTabIndex([]*tabEntry{tabA, tabB, tabC}, 2, "A"); got != 0 {
		t.Fatalf("opener present: got index %d, want 0", got)
	}
	if got := nextFocusTabIndex([]*tabEntry{tabA, tabB}, 2, "gone"); got != 1 {
		t.Fatalf("rightmost closed without opener: got index %d, want 1", got)
	}
	if got := nextFocusTabIndex([]*tabEntry{tabA, tabC}, 1, "gone"); got != 1 {
		t.Fatalf("middle closed without opener: got index %d, want 1", got)
	}
	if got := nextFocusTabIndex(nil, 0, "A"); got != -1 {
		t.Fatalf("last tab closed: got index %d, want -1", got)
	}

	if got := wrappedTabIndex(0, 1, 3); got != 1 {
		t.Fatalf("wrappedTabIndex(0, 1, 3) = %d, want 1", got)
	}
	if got := wrappedTabIndex(2, 1, 3); got != 0 {
		t.Fatalf("wrappedTabIndex(2, 1, 3) = %d, want 0", got)
	}
	if got := wrappedTabIndex(0, -1, 3); got != 2 {
		t.Fatalf("wrappedTabIndex(0, -1, 3) = %d, want 2", got)
	}
	if got := wrappedTabIndex(0, -4, 3); got != 2 {
		t.Fatalf("wrappedTabIndex(0, -4, 3) = %d, want 2", got)
	}
}

func TestTabStopActiveStreamDrainsFramesAndResetsOverlay(t *testing.T) {
	t.Parallel()
	tabCtx, tabCancel := context.WithCancel(t.Context())
	defer tabCancel()
	streamCtx, streamCancel := context.WithCancel(tabCtx)

	tabA := newTabEntry(tabCtx, "A", "", nil, false, "https://a.example")
	tabB := newTabEntry(tabCtx, "B", "", nil, false, "https://b.example")

	acks := newAckQueue()
	ackPumpDone := make(chan struct{})
	textSyncDone := make(chan struct{})
	publisherDone := make(chan struct{})
	frames := make(chan render.Frame, 4)

	var releases atomic.Int32
	for range 2 {
		frames <- render.Frame{
			Text:    []render.GlyphRun{{Text: "stale-tab-A"}},
			Release: func() { releases.Add(1) },
		}
	}

	ts := &textSync{}
	ts.store([]render.GlyphRun{{Text: "stale-tab-A"}}, nil, 0, 1)

	var stops atomic.Int32
	e := New("")
	e.ctx = tabCtx
	e.streamCtx = streamCtx
	e.streamCancel = streamCancel
	e.rawQ = newRawFrameQueue(2)
	e.acks = acks
	e.ackPumpDone = ackPumpDone
	e.textSyncDone = textSyncDone
	e.framePublisherDone = publisherDone
	e.text = ts
	e.frames = frames
	e.screencastStarted = true
	e.tabs = []*tabEntry{tabA, tabB}
	e.tabByID = map[target.ID]*tabEntry{"A": tabA, "B": tabB}
	e.activeTabID = "A"
	e.stopScreencastOp = func(context.Context) error {
		stops.Add(1)
		return nil
	}

	// Inactive tab frames must be rejected while tab A is active.
	e.ingestTabScreencastFrame(tabB, &page.EventScreencastFrame{SessionID: 99, Data: "abc"})
	if _, ok := acks.pop(); ok {
		t.Fatal("inactive tab frame pushed an acknowledgement onto active tab's ack queue")
	}

	go func() {
		defer close(ackPumpDone)
		<-streamCtx.Done()
	}()
	go func() {
		defer close(textSyncDone)
		<-streamCtx.Done()
	}()
	go func() {
		defer close(publisherDone)
		<-streamCtx.Done()
	}()

	e.stopActiveStream(true)

	if stops.Load() != 1 {
		t.Fatalf("stopScreencast calls = %d, want 1", stops.Load())
	}
	if streamCtx.Err() == nil {
		t.Fatal("streamCtx was not cancelled")
	}
	if tabCtx.Err() != nil {
		t.Fatal("tabCtx was cancelled when stopping the active stream; background tab must stay alive")
	}
	if releases.Load() != 2 {
		t.Fatalf("drained frame Release calls = %d, want 2", releases.Load())
	}
	if len(frames) != 0 {
		t.Fatalf("frames channel still holds %d buffered frames after drain", len(frames))
	}
	e.mu.Lock()
	cleared := e.text == nil && e.rawQ == nil && e.acks == nil && !e.screencastStarted
	e.mu.Unlock()
	if !cleared {
		t.Fatal("active stream plumbing and text overlay were not cleared")
	}

	// Frames arriving after stopActiveStream must also be ignored.
	e.ingestTabScreencastFrame(tabA, &page.EventScreencastFrame{SessionID: 100, Data: "def"})
	if acks.push(101) {
		t.Fatal("stopped ack queue still accepted entries")
	}
}

func TestTabStateAndPerTabMetadataIsolation(t *testing.T) {
	t.Parallel()
	ctxA, cancelA := context.WithCancel(t.Context())
	defer cancelA()
	ctxB, cancelB := context.WithCancel(t.Context())
	defer cancelB()

	tabA := newTabEntry(ctxA, "A", "", nil, false, "https://a.example")
	tabA.currentURL = "https://a.example/page"
	tabA.currentTitle = "Tab A"
	tabA.find = FindState{Query: "alpha", Total: 3, Current: 1}
	tabA.pointerCursor = "pointer"
	tabA.loadState = render.LoadState{State: render.LoadPercentage, Percent: 50}

	tabB := newTabEntry(ctxB, "B", "A", nil, false, "https://b.example")
	tabB.currentURL = "https://b.example/popup"
	tabB.currentTitle = "Tab B"
	tabB.find = FindState{Query: "beta", Total: 1, Current: 1}
	tabB.pointerCursor = "text"

	e := New("")
	e.mu.Lock()
	e.sessionActive = true
	e.tabs = []*tabEntry{tabA, tabB}
	e.tabByID = map[target.ID]*tabEntry{"A": tabA, "B": tabB}
	e.loadActiveTabLocked(tabA)
	e.mu.Unlock()

	st := e.TabState()
	if st.Active != 0 || st.Count != 2 || len(st.Tabs) != 2 {
		t.Fatalf("TabState() = %+v, want Active=0 Count=2", st)
	}
	if st.Tabs[0].ID != "A" || st.Tabs[0].Title != "Tab A" || st.Tabs[1].URL != "https://b.example/popup" {
		t.Fatalf("TabState().Tabs = %+v, unexpected metadata", st.Tabs)
	}
	if got := e.FindState(); got != tabA.find {
		t.Fatalf("active FindState = %+v, want %+v", got, tabA.find)
	}

	// An async find result completing for background tab B must update tab B without
	// overwriting active tab A's FindState.
	e.applyFindResultForTab(tabB, findResult{Total: 7, Current: 2}, nil)
	if got := e.FindState(); got != tabA.find {
		t.Fatalf("tab A FindState polluted by tab B: got %+v, want %+v", got, tabA.find)
	}

	// Switching to tab B exposes tab B's updated state.
	e.mu.Lock()
	e.loadActiveTabLocked(tabB)
	e.mu.Unlock()
	e.notifyTabEvents()

	select {
	case <-e.TabEvents():
	case <-time.After(time.Second):
		t.Fatal("TabEvents did not fire after tab notification")
	}
	if got := e.CurrentURL(); got != "https://b.example/popup" {
		t.Fatalf("CurrentURL = %q, want tab B URL", got)
	}
	if got := e.CurrentTitle(); got != "Tab B" {
		t.Fatalf("CurrentTitle = %q, want tab B title", got)
	}
	if got := e.PointerCursor(); got != "text" {
		t.Fatalf("PointerCursor = %q, want text", got)
	}
	if got := e.FindState(); got.Query != "beta" || got.Total != 7 || got.Current != 2 {
		t.Fatalf("tab B FindState = %+v, want Query=beta Total=7 Current=2", got)
	}
}

func TestStartTabCaptureBoundsDOMReadyWait(t *testing.T) {
	saved := tabOpTimeout
	tabOpTimeout = 25 * time.Millisecond
	t.Cleanup(func() { tabOpTimeout = saved })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var starts atomic.Int32
	notActiveErr := &cdproto.Error{Code: -32000, Message: "Not attached to an active page"}
	e := New("")
	e.ctx = ctx
	e.rawQ = newRawFrameQueue(1)
	e.applySizingOp = func(context.Context, browser.WindowID, int, int, float64) error { return nil }
	e.startScreencastOp = func(context.Context, int, int, screencastFmt) error {
		starts.Add(1)
		return notActiveErr
	}

	done := make(chan error, 1)
	go func() {
		done <- e.startTabCapture(ctx, ctx, newSessionLifecycle())
	}()

	select {
	case err := <-done:
		if !pageNotActive(err) {
			t.Fatalf("startTabCapture err = %v, want Not attached to an active page", err)
		}
	case <-time.After(time.Second):
		t.Fatal("startTabCapture blocked indefinitely waiting for DOMContentLoaded")
	}
	if got := starts.Load(); got != 2 {
		t.Fatalf("startScreencast calls = %d, want 2", got)
	}
}

func TestTabCrashOnceIsolatedAcrossSessions(t *testing.T) {
	t.Parallel()

	e := New("")

	// Race a late session-1 crash callback against session-2 activation across
	// iterations so -race catches any shared sync.Once reset race.
	for range 64 {
		crashed1 := make(chan struct{})
		once1 := &sync.Once{}
		tab1 := &tabEntry{id: "tab-1"}

		crashed2 := make(chan struct{})
		once2 := &sync.Once{}
		tab2 := &tabEntry{id: "tab-1"}
		bg2 := &tabEntry{id: "tab-2"}

		e.mu.Lock()
		e.sessionCrashed = crashed1
		e.sessionCrashedOnce = once1
		e.tabs = []*tabEntry{tab1}
		e.tabByID = map[target.ID]*tabEntry{tab1.id: tab1}
		e.activeTabID = tab1.id
		e.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			e.handleTabCrash(tab1, crashed1, once1)
			e.handleTabCrash(tab1, crashed1, once1)
		}()
		go func() {
			defer wg.Done()
			e.mu.Lock()
			e.sessionCrashed = crashed2
			e.sessionCrashedOnce = once2
			e.tabs = []*tabEntry{tab2, bg2}
			e.tabByID = map[target.ID]*tabEntry{tab2.id: tab2, bg2.id: bg2}
			e.activeTabID = tab2.id
			e.mu.Unlock()
		}()
		wg.Wait()

		// A late session-1 event after session 2 is active must not affect session 2.
		e.handleTabCrash(tab1, crashed1, once1)
		// An inactive tab crash in session 2 must not close session 2's crash channel.
		e.handleTabCrash(bg2, crashed2, once2)
		if channelClosed(crashed2) {
			t.Fatal("session 2 crash channel closed by stale session 1 or inactive tab event")
		}

		// Session 2's active tab crash still closes crashed2 once.
		e.handleTabCrash(tab2, crashed2, once2)
		e.handleTabCrash(tab2, crashed2, once2)
		if !channelClosed(crashed2) {
			t.Fatal("session 2 crash channel did not close on active tab crash")
		}
	}
}
