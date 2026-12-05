package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/wimpysworld/nyala/internal/render"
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

const (
	// tabScreencastStopTimeout bounds Page.stopScreencast when switching away
	// from an active tab so a slow or closing target cannot wedge switching.
	tabScreencastStopTimeout = 500 * time.Millisecond
)

// tabOpTimeout bounds browser-level CDP commands during tab creation,
// activation, capture readiness wait, and explicit target close.
var tabOpTimeout = 5 * time.Second

// errDetachRefused reports that DetachTab did not hand off the active tab.
var errDetachRefused = errors.New("engine: detach tab refused")

// tabEntry holds per-tab CDP context and page state for one owned page target.
// All mutable fields are guarded by ChromiumEngine.mu.
type tabEntry struct {
	id       target.ID
	openerID target.ID
	ctx      context.Context
	cancel   context.CancelFunc
	// listenerCtx scopes per-tab ListenTarget registrations independently from
	// ctx so closing the private root tab removes its listeners without
	// cancelling the shared browser context.
	listenerCtx    context.Context
	listenerCancel context.CancelFunc
	// isPrivateRoot is true for the initial tab allocated by launchPrivate.
	// Its ctx is also the engine's browserCtx, so closing it while sibling tabs
	// remain closes the target on the browser executor instead of cancelling
	// browserCtx.
	isPrivateRoot bool

	windowID      browser.WindowID
	launchURL     string
	currentURL    string
	currentTitle  string
	scrollX       int
	scrollY       int
	scrollYTarget int
	find          FindState
	loadState     render.LoadState

	fontForcingID     page.ScriptIdentifier
	forcedCellW       float64
	forcedCellH       float64
	layoutShiftID     page.ScriptIdentifier
	layoutShiftCtxID  runtime.ExecutionContextID
	layoutShiftActive bool
	cursorCtxID       runtime.ExecutionContextID
	pointerCursor     string
	sizedSurfaceW     int
	sizedSurfaceH     int
	sizedScale        float64
	colourScheme      string

	lifecycle *sessionLifecycle
}

func newTabEntry(ctx context.Context, id, openerID target.ID, cancel context.CancelFunc, isPrivateRoot bool, launchURL string) *tabEntry {
	var listenerCtx context.Context
	var listenerCancel context.CancelFunc
	if ctx != nil {
		listenerCtx, listenerCancel = context.WithCancel(ctx)
	}
	return &tabEntry{
		id:             id,
		openerID:       openerID,
		ctx:            ctx,
		cancel:         cancel,
		listenerCtx:    listenerCtx,
		listenerCancel: listenerCancel,
		isPrivateRoot:  isPrivateRoot,
		launchURL:      launchURL,
		lifecycle:      newSessionLifecycle(),
	}
}

type tabOpKind int

const (
	tabOpTargetCreated tabOpKind = iota
	tabOpTargetDestroyed
	tabOpNewTab
	tabOpCloseTab
	tabOpSwitchTab
	tabOpDetachTab
)

type tabOp struct {
	kind       tabOpKind
	targetInfo *target.Info
	targetID   target.ID
	url        string
	delta      int
	handoff    func(targetID string) bool
	reply      chan error
}

// tabOpQueue is an unbounded FIFO queue that serialises browser target events
// and caller tab mutations onto one worker goroutine off chromedp's event loop.
type tabOpQueue struct {
	mu      sync.Mutex
	pending []tabOp
	head    int
	stopped bool
	ready   chan struct{}
}

func newTabOpQueue() *tabOpQueue {
	return &tabOpQueue{ready: make(chan struct{}, 1)}
}

func (q *tabOpQueue) push(op tabOp) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return false
	}
	q.pending = append(q.pending, op)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return true
}

func (q *tabOpQueue) pop() (tabOp, bool) {
	if q == nil {
		return tabOp{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.head == len(q.pending) {
		return tabOp{}, false
	}
	op := q.pending[q.head]
	q.pending[q.head] = tabOp{}
	q.head++
	if q.head == len(q.pending) {
		q.pending = q.pending[:0]
		q.head = 0
	}
	return op, true
}

func (q *tabOpQueue) stop(err error) {
	if q == nil {
		return
	}
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return
	}
	q.stopped = true
	remaining := q.pending[q.head:]
	q.pending = nil
	q.head = 0
	q.mu.Unlock()
	for _, op := range remaining {
		if op.reply != nil {
			op.reply <- err
		}
	}
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *tabOpQueue) isStopped() bool {
	if q == nil {
		return true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stopped
}

// shouldAdoptTarget reports whether a Target.targetCreated event describes a
// new page target opened by one of this engine's owned tabs. Targets without
// an owned opener (including sibling Nyala instances' targets, iframes,
// workers, and prerender subtypes) are rejected.
func shouldAdoptTarget(info *target.Info, owned map[target.ID]*tabEntry) bool {
	if info == nil {
		return false
	}
	if info.Type != "page" || info.Subtype != "" || info.OpenerID == "" {
		return false
	}
	if _, alreadyOwned := owned[info.TargetID]; alreadyOwned {
		return false
	}
	_, openerOwned := owned[info.OpenerID]
	return openerOwned
}

// nextFocusTabIndex returns the index in remaining (the tab slice after
// removing a closed tab that sat at closedIdx) that should receive focus next.
// If openerID is still owned in remaining, the opener receives focus; otherwise
// the nearest surviving tab is selected. Returns -1 when remaining is empty.
func nextFocusTabIndex(remaining []*tabEntry, closedIdx int, openerID target.ID) int {
	if len(remaining) == 0 {
		return -1
	}
	if openerID != "" {
		for i, tab := range remaining {
			if tab.id == openerID {
				return i
			}
		}
	}
	if closedIdx >= len(remaining) {
		return len(remaining) - 1
	}
	if closedIdx < 0 {
		return 0
	}
	return closedIdx
}

// wrappedTabIndex returns the target tab index when stepping by delta from
// active across count tabs, wrapping around both ends.
func wrappedTabIndex(active, delta, count int) int {
	if count <= 0 {
		return -1
	}
	if active < 0 || active >= count {
		active = 0
	}
	return ((active+delta)%count + count) % count
}

// drainFrames removes every currently buffered frame from frames and invokes
// Release on each drained frame so pooled RGBA planes are returned promptly.
func drainFrames(frames chan render.Frame) {
	if frames == nil {
		return
	}
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				return
			}
			if f.Release != nil {
				f.Release()
			}
		default:
			return
		}
	}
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

// TabSummary returns the active tab's target ID, its zero-based index (-1 when
// no tabs exist), and the number of owned tabs. It takes only the state lock,
// allocates nothing, and never waits on Chromium.
func (e *ChromiumEngine) TabSummary() (activeID string, activeIndex, count int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	count = len(e.tabs)
	if count == 0 {
		return "", -1, 0
	}
	activeIndex = -1
	for i, tab := range e.tabs {
		if tab.id == e.activeTabID {
			activeIndex = i
			activeID = string(tab.id)
			break
		}
	}
	return activeID, activeIndex, count
}

// TabEvents returns a notification channel poked whenever owned tabs are
// created, adopted, switched, closed, destroyed, or update their metadata.
func (e *ChromiumEngine) TabEvents() <-chan struct{} {
	e.mu.Lock()
	if e.tabEvents == nil {
		e.tabEvents = make(chan struct{}, 1)
	}
	ch := e.tabEvents
	e.mu.Unlock()
	return ch
}

// NewTab opens a new owned browser tab navigated to url (defaulting to
// about:blank when empty) and switches active streaming and input to it.
func (e *ChromiumEngine) NewTab(url string) error {
	if url == "" {
		url = "about:blank"
	}
	return e.submitTabOp(tabOp{kind: tabOpNewTab, url: url})
}

// CloseTab closes the active owned tab. If other owned tabs remain, focus
// returns to the tab's opener when still owned or to the nearest surviving tab.
// Closing the last owned tab shuts the engine down cleanly and closes Frames
// with a nil StreamError.
func (e *ChromiumEngine) CloseTab() error {
	return e.submitTabOp(tabOp{kind: tabOpCloseTab})
}

// SwitchTab moves active focus by delta tabs, wrapping around both ends of the
// owned tab list. It is a no-op when fewer than two tabs are owned or delta is
// zero.
func (e *ChromiumEngine) SwitchTab(delta int) error {
	return e.submitTabOp(tabOp{kind: tabOpSwitchTab, delta: delta})
}

// DetachTab hands the active owned tab off to handoff without closing its
// Chromium target, then switches this engine to a surviving owned tab. It
// returns false without modifying tab ownership when handoff is nil, fewer than
// two tabs are owned, or the engine is not running on a shared persistent
// profile. If handoff returns false, streaming resumes on the tab in Layer 1.
func (e *ChromiumEngine) DetachTab(handoff func(targetID string) bool) bool {
	if handoff == nil {
		return false
	}
	e.mu.Lock()
	canDetach := e.sessionActive && !channelClosed(e.closing) && len(e.tabs) > 1 && e.isSharedPersistentProfileLocked()
	e.mu.Unlock()
	if !canDetach {
		return false
	}
	return e.submitTabOp(tabOp{kind: tabOpDetachTab, handoff: handoff}) == nil
}

func (e *ChromiumEngine) submitTabOp(op tabOp) error {
	reply := make(chan error, 1)
	op.reply = reply
	e.mu.Lock()
	q := e.tabOps
	closing := e.closing
	e.mu.Unlock()
	if q == nil || channelClosed(closing) {
		return errNoSession
	}
	if !q.push(op) {
		return context.Canceled
	}
	select {
	case err := <-reply:
		return err
	case <-closing:
		select {
		case err := <-reply:
			return err
		default:
			return context.Canceled
		}
	}
}

func (e *ChromiumEngine) notifyTabEvents() {
	e.mu.Lock()
	ch := e.tabEvents
	e.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (e *ChromiumEngine) signalNormalShutdown() {
	e.mu.Lock()
	closing := e.closing
	if closing != nil {
		e.closeOnce.Do(func() { close(closing) })
	}
	e.mu.Unlock()
}

func (e *ChromiumEngine) activeTabLocked() *tabEntry {
	if e.activeTabID == "" || e.tabByID == nil {
		return nil
	}
	return e.tabByID[e.activeTabID]
}

func (e *ChromiumEngine) isActiveTabLocked(tab *tabEntry) bool {
	return tab != nil && e.activeTabID == tab.id && e.tabByID[tab.id] == tab
}

func (e *ChromiumEngine) loadActiveTabLocked(tab *tabEntry) {
	if tab == nil {
		return
	}
	e.activeTabID = tab.id
	e.ctx = tab.ctx
	e.windowID = tab.windowID
	e.lifecycle = tab.lifecycle
	e.currentURL = tab.currentURL
	e.currentTitle = tab.currentTitle
	e.scrollX = tab.scrollX
	e.scrollY = tab.scrollY
	e.scrollYTarget = tab.scrollYTarget
	e.find = tab.find
	e.loadState = tab.loadState
	e.fontForcingID = tab.fontForcingID
	e.forcedCellW = tab.forcedCellW
	e.forcedCellH = tab.forcedCellH
	e.layoutShiftID = tab.layoutShiftID
	e.layoutShiftCtxID = tab.layoutShiftCtxID
	e.layoutShiftActive = tab.layoutShiftActive
	e.cursorCtxID = tab.cursorCtxID
	e.pointerCursor = tab.pointerCursor
	e.sizedSurfaceW = tab.sizedSurfaceW
	e.sizedSurfaceH = tab.sizedSurfaceH
	e.sizedScale = tab.sizedScale
	e.click = clickState{}
}

// watchBrowserTargets registers a browser-level ListenBrowser handler that
// queues Target.targetCreated and Target.targetDestroyed transitions onto the
// serialised tab worker without ever running CDP commands inline.
func (e *ChromiumEngine) watchBrowserTargets(browserCtx context.Context, q *tabOpQueue) {
	if browserCtx == nil || q == nil {
		return
	}
	chromedp.ListenBrowser(browserCtx, func(ev any) {
		switch t := ev.(type) {
		case *target.EventTargetCreated:
			if t.TargetInfo != nil && t.TargetInfo.Type == "page" && t.TargetInfo.Subtype == "" && t.TargetInfo.OpenerID != "" {
				q.push(tabOp{kind: tabOpTargetCreated, targetInfo: t.TargetInfo})
			}
		case *target.EventTargetDestroyed:
			if t.TargetID != "" {
				q.push(tabOp{kind: tabOpTargetDestroyed, targetID: t.TargetID})
			}
		case *target.EventTargetInfoChanged:
			e.handleBrowserTargetInfoChanged(t.TargetInfo)
		}
	})
}

func (e *ChromiumEngine) handleBrowserTargetInfoChanged(info *target.Info) {
	if info == nil {
		return
	}
	e.mu.Lock()
	if !e.sessionActive || e.tabByID == nil {
		e.mu.Unlock()
		return
	}
	tab, ok := e.tabByID[info.TargetID]
	if !ok {
		e.mu.Unlock()
		return
	}
	changed := false
	if info.Title != tab.currentTitle {
		tab.currentTitle = info.Title
		if e.isActiveTabLocked(tab) {
			e.currentTitle = info.Title
		}
		changed = true
	}
	e.mu.Unlock()
	if changed {
		e.notifyTabEvents()
	}
}

func (e *ChromiumEngine) runTabWorker(browserCtx context.Context, q *tabOpQueue, done chan struct{}) {
	defer close(done)
	if browserCtx == nil || q == nil {
		return
	}
	for {
		if op, ok := q.pop(); ok {
			shutdown, err := e.processTabOp(browserCtx, op)
			if op.reply != nil {
				op.reply <- err
			}
			if shutdown {
				e.signalNormalShutdown()
			}
			continue
		}
		if q.isStopped() {
			return
		}
		select {
		case <-q.ready:
		case <-browserCtx.Done():
			q.stop(context.Canceled)
			return
		}
	}
}

func (e *ChromiumEngine) processTabOp(browserCtx context.Context, op tabOp) (shutdown bool, err error) {
	switch op.kind {
	case tabOpTargetCreated:
		e.handleTargetCreated(browserCtx, op.targetInfo)
		return false, nil
	case tabOpTargetDestroyed:
		e.handleTargetDestroyed(op.targetID)
		return false, nil
	case tabOpNewTab:
		return false, e.handleNewTab(browserCtx, op.url)
	case tabOpCloseTab:
		return e.handleCloseTab(browserCtx)
	case tabOpSwitchTab:
		return false, e.handleSwitchTab(op.delta)
	case tabOpDetachTab:
		return false, e.handleDetachTab(browserCtx, op.handoff)
	default:
		return false, nil
	}
}

// stopActiveStream stops the active tab's screencast (when stopCDP is true),
// cancels streamCtx, stops acks, joins ackPump, the decode pipeline, and
// runTextSync, drains buffered frames (calling Release on each), and clears
// active stream plumbing so no stale frame or overlay can leak across a switch.
func (e *ChromiumEngine) stopActiveStream(stopCDP bool) {
	e.screencastCtl.Lock()
	e.mu.Lock()
	prevCtx := e.ctx
	started := e.screencastStarted
	streamCancel := e.streamCancel
	acks := e.acks
	ackPumpDone := e.ackPumpDone
	publisherDone := e.framePublisherDone
	textSyncDone := e.textSyncDone
	frames := e.frames
	e.rawQ = nil
	e.acks = nil
	e.ackPumpDone = nil
	e.framePublisherDone = nil
	e.textSyncDone = nil
	e.streamCtx = nil
	e.streamCancel = nil
	e.reSnap, e.reflow, e.scroll, e.reEmit = nil, nil, nil, nil
	e.text = nil
	e.screencastFmt = screencastFmt{}
	e.screencastStarted = false
	e.mu.Unlock()

	if stopCDP && started && prevCtx != nil && prevCtx.Err() == nil {
		stopCtx, stopCancel := context.WithTimeout(prevCtx, tabScreencastStopTimeout)
		_ = e.stopScreencast(stopCtx)
		stopCancel()
	}
	e.screencastCtl.Unlock()

	if streamCancel != nil {
		streamCancel()
	}
	acks.stop()
	if ackPumpDone != nil {
		<-ackPumpDone
	}
	if textSyncDone != nil {
		<-textSyncDone
	}
	if publisherDone != nil {
		<-publisherDone
	}
	drainFrames(frames)
}

func (e *ChromiumEngine) activateTabOnWorker(next *tabEntry, navigateURL string) error {
	if next == nil || next.ctx == nil {
		return errNoSession
	}
	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || e.tabByID[next.id] != next {
		e.mu.Unlock()
		return context.Canceled
	}
	e.loadActiveTabLocked(next)
	browserCtx := e.browserCtx
	scheme := e.colourScheme
	tabScheme := next.colourScheme
	frames := e.frames
	closing := e.closing
	crashed := e.sessionCrashed
	e.mu.Unlock()

	if browserCtx != nil && browserCtx.Err() == nil {
		if c := chromedp.FromContext(browserCtx); c != nil && c.Browser != nil {
			actCtx, actCancel := context.WithTimeout(browserCtx, tabOpTimeout)
			_ = target.ActivateTarget(next.id).Do(cdp.WithExecutor(actCtx, c.Browser))
			actCancel()
		}
	}

	if scheme != "" && tabScheme != scheme {
		schemeCtx, schemeCancel := context.WithTimeout(next.ctx, inputDispatchTimeout)
		err := e.applyColourScheme(schemeCtx, scheme)
		schemeCancel()
		if err == nil {
			e.mu.Lock()
			next.colourScheme = scheme
			e.mu.Unlock()
		}
	}

	e.syncFontForcing(next.ctx)

	workers := decodeWorkerCount()
	rawQ := newRawFrameQueue(workers + 1)
	acks := newAckQueue()
	ackPumpDone := make(chan struct{})
	ts := &textSync{}
	reSnap := make(chan struct{}, 1)
	reflow := make(chan struct{}, 1)
	scroll := make(chan struct{}, 1)
	reEmit := make(chan struct{}, 1)
	decoded := make(chan decodedFrame, workers)
	publisherDone := make(chan struct{})
	textSyncDone := make(chan struct{})
	streamCtx, streamCancel := context.WithCancel(next.ctx)

	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || e.activeTabID != next.id {
		e.mu.Unlock()
		streamCancel()
		return context.Canceled
	}
	e.streamCtx = streamCtx
	e.streamCancel = streamCancel
	e.rawQ = rawQ
	e.acks = acks
	e.ackPumpDone = ackPumpDone
	e.text = ts
	e.reSnap = reSnap
	e.reflow = reflow
	e.scroll = scroll
	e.reEmit = reEmit
	e.framePublisherDone = publisherDone
	e.textSyncDone = textSyncDone
	e.screencastFmt = screencastFmt{}
	e.screencastStarted = false
	e.streamSeq = 0
	e.mu.Unlock()

	go func() {
		defer close(ackPumpDone)
		e.ackPump(streamCtx, acks)
	}()
	go e.runDecodePipeline(streamCtx, rawQ, decoded, frames, ts, scroll, reEmit, workers, publisherDone)

	var startErr error
	if navigateURL != "" && navigateURL != "about:blank" {
		navCtx, stopGuard := navGuard(streamCtx, crashed, closing)
		if err := e.navigateToCommit(navCtx, next.lifecycle, navigateURL); err != nil {
			startErr = err
		} else {
			startErr = e.startTabCapture(next.ctx, navCtx, next.lifecycle)
		}
		stopGuard()
		if startErr != nil {
			e.applyLoadEventForTab(next, loadEventNavError)
		}
	} else {
		navCtx, stopGuard := navGuard(streamCtx, crashed, closing)
		startErr = e.startTabCapture(next.ctx, navCtx, next.lifecycle)
		stopGuard()
	}

	go func() {
		defer close(textSyncDone)
		e.runTextSync(streamCtx, ts, reSnap, reflow, scroll, reEmit)
	}()

	e.notifyTabEvents()
	return startErr
}

// startTabCapture reconciles sizing and starts the incoming tab's screencast
// under screencastCtl, retrying once after DOMContentLoaded (bounded by
// tabOpTimeout) when Chromium briefly reports "Not attached to an active page".
func (e *ChromiumEngine) startTabCapture(ctx, waitCtx context.Context, lifecycle *sessionLifecycle) error {
	start := func() error {
		e.screencastCtl.Lock()
		defer e.screencastCtl.Unlock()
		return e.transitionScreencastLocked(ctx, screencastTransition{resize: true, skipUnchangedSize: false})
	}
	err := start()
	if !pageNotActive(err) {
		return err
	}
	if lifecycle != nil {
		timer := time.NewTimer(tabOpTimeout)
		defer timer.Stop()
		select {
		case <-lifecycle.domReady:
		case <-waitCtx.Done():
			return waitCtx.Err()
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return start()
}

// inspectAttachedTab reads the main frame tree, document readiness, title, and
// FCP timing of an already-existing target after enableLifecycle has run. It
// seeds tab.lifecycle with the main frame and latches domReady/fcp when the
// document has progressed past "loading" or already painted FCP.
func inspectAttachedTab(ctx context.Context, tab *tabEntry) (frameURL, docTitle string, err error) {
	var (
		frameTree  *page.FrameTree
		readyState string
		fcpPainted bool
	)
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(runCtx context.Context) error {
		var runErr error
		frameTree, runErr = page.GetFrameTree().Do(runCtx)
		if runErr != nil {
			return runErr
		}
		if frameTree != nil && frameTree.Frame != nil {
			tab.lifecycle.seedFrame(frameTree.Frame)
			frameURL = frameTree.Frame.URL
		}
		if res, exc, evalErr := runtime.Evaluate("({rs: document.readyState || '', title: document.title || '', fcp: typeof performance !== 'undefined' && performance.getEntriesByName('first-contentful-paint').length > 0})").
			WithReturnByValue(true).Do(runCtx); evalErr == nil && exc == nil && res != nil && len(res.Value) > 0 {
			var snap struct {
				RS    string `json:"rs"`
				Title string `json:"title"`
				FCP   bool   `json:"fcp"`
			}
			if json.Unmarshal(res.Value, &snap) == nil {
				readyState = snap.RS
				docTitle = snap.Title
				fcpPainted = snap.FCP
			}
		}
		return nil
	})); err != nil {
		return "", "", err
	}
	if (readyState != "" && readyState != "loading") || fcpPainted {
		tab.lifecycle.latchReady()
	}
	return frameURL, docTitle, nil
}

func (e *ChromiumEngine) handleTargetCreated(browserCtx context.Context, info *target.Info) {
	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || !shouldAdoptTarget(info, e.tabByID) {
		e.mu.Unlock()
		return
	}
	handler := e.newTargetHandler
	canHandoff := handler != nil && e.isSharedPersistentProfileLocked() && !info.CanAccessOpener
	proxy := e.proxy
	crashed := e.sessionCrashed
	crashedOnce := e.sessionCrashedOnce
	e.mu.Unlock()

	if canHandoff && handler(string(info.TargetID), info.CanAccessOpener) {
		return
	}

	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || !shouldAdoptTarget(info, e.tabByID) {
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()

	tabCtx, tabCancel := chromedp.NewContext(browserCtx, chromedp.WithTargetID(info.TargetID))
	tab := newTabEntry(tabCtx, info.TargetID, info.OpenerID, tabCancel, false, info.URL)
	tab.currentURL = info.URL
	tab.currentTitle = info.Title

	e.watchTabCrash(tab, crashed, crashedOnce)
	e.watchLifecycleForTab(tab)
	e.registerTabScreencastListener(tab)

	var windowID browser.WindowID
	if err := chromedp.Run(tabCtx, chromedp.ActionFunc(func(runCtx context.Context) error {
		var err error
		windowID, _, err = browser.GetWindowForTarget().Do(runCtx)
		return err
	})); err != nil {
		tab.listenerCancel()
		tabCancel()
		return
	}

	if err := enableLifecycle(tabCtx); err != nil {
		tab.listenerCancel()
		tabCancel()
		return
	}

	frameURL, docTitle, err := inspectAttachedTab(tabCtx, tab)
	if err != nil {
		tab.listenerCancel()
		tabCancel()
		return
	}

	_ = e.applyUserAgentOverride(tabCtx)
	_ = enableProxyAuth(tabCtx, proxy)

	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) {
		e.mu.Unlock()
		tab.listenerCancel()
		tabCancel()
		return
	}
	if _, exists := e.tabByID[tab.id]; exists {
		e.mu.Unlock()
		tab.listenerCancel()
		tabCancel()
		return
	}
	tab.windowID = windowID
	if frameURL != "" && (tab.currentURL == "" || tab.currentURL == "about:blank") {
		tab.currentURL = frameURL
		if tab.launchURL == "" || tab.launchURL == "about:blank" {
			tab.launchURL = frameURL
		}
	}
	if docTitle != "" && tab.currentTitle == "" {
		tab.currentTitle = docTitle
	}
	e.tabs = append(e.tabs, tab)
	e.tabByID[tab.id] = tab
	e.mu.Unlock()

	e.stopActiveStream(true)
	_ = e.activateTabOnWorker(tab, "")
}

func (e *ChromiumEngine) handleTargetDestroyed(id target.ID) {
	e.mu.Lock()
	if !e.sessionActive || e.tabByID == nil {
		e.mu.Unlock()
		return
	}
	tab, ok := e.tabByID[id]
	if !ok {
		e.mu.Unlock()
		return
	}
	closedIdx := -1
	for i, candidate := range e.tabs {
		if candidate == tab {
			closedIdx = i
			e.tabs = append(e.tabs[:i], e.tabs[i+1:]...)
			break
		}
	}
	delete(e.tabByID, id)
	wasActive := e.activeTabID == id
	var next *tabEntry
	if wasActive && len(e.tabs) > 0 {
		next = e.tabs[nextFocusTabIndex(e.tabs, closedIdx, tab.openerID)]
	}
	remaining := len(e.tabs)
	e.mu.Unlock()

	if !wasActive {
		if tab.listenerCancel != nil {
			tab.listenerCancel()
		}
		if !tab.isPrivateRoot && tab.cancel != nil {
			tab.cancel()
		}
		e.notifyTabEvents()
		return
	}

	if remaining == 0 {
		e.signalNormalShutdown()
		if tab.listenerCancel != nil {
			tab.listenerCancel()
		}
		if !tab.isPrivateRoot && tab.cancel != nil {
			tab.cancel()
		}
		e.notifyTabEvents()
		return
	}

	e.stopActiveStream(false)
	if tab.listenerCancel != nil {
		tab.listenerCancel()
	}
	if !tab.isPrivateRoot && tab.cancel != nil {
		tab.cancel()
	}
	_ = e.activateTabOnWorker(next, "")
}

func (e *ChromiumEngine) handleNewTab(browserCtx context.Context, url string) error {
	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) {
		e.mu.Unlock()
		return context.Canceled
	}
	proxy := e.proxy
	crashed := e.sessionCrashed
	crashedOnce := e.sessionCrashedOnce
	e.mu.Unlock()

	c := chromedp.FromContext(browserCtx)
	if c == nil || c.Browser == nil {
		return errNoSession
	}
	createCtx, createCancel := context.WithTimeout(browserCtx, tabOpTimeout)
	id, err := target.CreateTarget("about:blank").WithNewWindow(true).Do(cdp.WithExecutor(createCtx, c.Browser))
	createCancel()
	if err != nil {
		return fmt.Errorf("engine: create tab target: %w", err)
	}

	tabCtx, tabCancel := chromedp.NewContext(browserCtx, chromedp.WithTargetID(id))
	tab := newTabEntry(tabCtx, id, "", tabCancel, false, url)

	e.watchTabCrash(tab, crashed, crashedOnce)
	e.watchLifecycleForTab(tab)
	e.registerTabScreencastListener(tab)

	var (
		windowID  browser.WindowID
		frameTree *page.FrameTree
	)
	if err := chromedp.Run(tabCtx, chromedp.ActionFunc(func(runCtx context.Context) error {
		var err error
		windowID, _, err = browser.GetWindowForTarget().Do(runCtx)
		if err != nil {
			return err
		}
		if url == "about:blank" {
			frameTree, _ = page.GetFrameTree().Do(runCtx)
		}
		return nil
	})); err != nil {
		tab.listenerCancel()
		tabCancel()
		return fmt.Errorf("engine: attach tab target: %w", err)
	}
	tab.windowID = windowID

	if err := enableLifecycle(tabCtx); err != nil {
		tab.listenerCancel()
		tabCancel()
		return fmt.Errorf("engine: enable tab lifecycle: %w", err)
	}
	_ = e.applyUserAgentOverride(tabCtx)
	_ = enableProxyAuth(tabCtx, proxy)

	if url == "about:blank" {
		if frameTree != nil && frameTree.Frame != nil {
			tab.lifecycle.seedFrame(frameTree.Frame)
		}
		tab.currentURL = "about:blank"
		tab.lifecycle.latchReady()
	}

	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) {
		e.mu.Unlock()
		tab.listenerCancel()
		tabCancel()
		return context.Canceled
	}
	e.tabs = append(e.tabs, tab)
	e.tabByID[tab.id] = tab
	e.mu.Unlock()

	e.stopActiveStream(true)
	return e.activateTabOnWorker(tab, url)
}

func (e *ChromiumEngine) handleCloseTab(browserCtx context.Context) (bool, error) {
	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || len(e.tabs) == 0 {
		e.mu.Unlock()
		return false, nil
	}
	if len(e.tabs) == 1 {
		e.mu.Unlock()
		return true, nil
	}
	closedIdx := -1
	var closed *tabEntry
	for i, tab := range e.tabs {
		if tab.id == e.activeTabID {
			closedIdx = i
			closed = tab
			e.tabs = append(e.tabs[:i], e.tabs[i+1:]...)
			break
		}
	}
	if closed == nil {
		e.mu.Unlock()
		return false, nil
	}
	delete(e.tabByID, closed.id)
	next := e.tabs[nextFocusTabIndex(e.tabs, closedIdx, closed.openerID)]
	e.mu.Unlock()

	e.stopActiveStream(true)
	closeTabTarget(browserCtx, closed)
	return false, e.activateTabOnWorker(next, "")
}

func (e *ChromiumEngine) handleSwitchTab(delta int) error {
	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || len(e.tabs) <= 1 || delta == 0 {
		e.mu.Unlock()
		return nil
	}
	activeIdx := -1
	for i, tab := range e.tabs {
		if tab.id == e.activeTabID {
			activeIdx = i
			break
		}
	}
	targetIdx := wrappedTabIndex(activeIdx, delta, len(e.tabs))
	if targetIdx < 0 || targetIdx == activeIdx {
		e.mu.Unlock()
		return nil
	}
	next := e.tabs[targetIdx]
	e.mu.Unlock()

	e.stopActiveStream(true)
	return e.activateTabOnWorker(next, "")
}

func (e *ChromiumEngine) handleDetachTab(browserCtx context.Context, handoff func(targetID string) bool) error {
	if handoff == nil {
		return errDetachRefused
	}
	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || len(e.tabs) <= 1 || !e.isSharedPersistentProfileLocked() {
		e.mu.Unlock()
		return errDetachRefused
	}
	var tab *tabEntry
	for _, candidate := range e.tabs {
		if candidate.id == e.activeTabID {
			tab = candidate
			break
		}
	}
	if tab == nil || tab.id == "" {
		e.mu.Unlock()
		return errDetachRefused
	}
	targetID := string(tab.id)
	e.mu.Unlock()

	e.stopActiveStream(true)
	if !handoff(targetID) {
		_ = e.activateTabOnWorker(tab, "")
		return errDetachRefused
	}

	e.mu.Lock()
	if !e.sessionActive || channelClosed(e.closing) || e.tabByID[tab.id] != tab {
		e.mu.Unlock()
		return nil
	}
	detachedIdx := -1
	for i, candidate := range e.tabs {
		if candidate == tab {
			detachedIdx = i
			e.tabs = append(e.tabs[:i], e.tabs[i+1:]...)
			break
		}
	}
	delete(e.tabByID, tab.id)
	var next *tabEntry
	if len(e.tabs) > 0 {
		next = e.tabs[nextFocusTabIndex(e.tabs, detachedIdx, tab.openerID)]
	}
	e.mu.Unlock()

	detachTabTarget(browserCtx, tab)
	if next != nil {
		_ = e.activateTabOnWorker(next, "")
	}
	return nil
}

// detachTabTarget detaches this engine's CDP session from tab without closing
// the Chromium page target. It clears chromedp's Context.Target before calling
// tab.cancel so chromedp's cancellation goroutine skips Target.closeTarget.
func detachTabTarget(browserCtx context.Context, tab *tabEntry) {
	if tab == nil {
		return
	}
	if tab.listenerCancel != nil {
		tab.listenerCancel()
	}
	if tab.ctx != nil && tab.ctx.Err() == nil {
		if tc := chromedp.FromContext(tab.ctx); tc != nil && tc.Target != nil {
			sessionID := tc.Target.SessionID
			if sessionID != "" && browserCtx != nil && browserCtx.Err() == nil {
				if bc := chromedp.FromContext(browserCtx); bc != nil && bc.Browser != nil {
					detachCtx, cancel := context.WithTimeout(browserCtx, tabOpTimeout)
					_ = target.DetachFromTarget().WithSessionID(sessionID).Do(cdp.WithExecutor(detachCtx, bc.Browser))
					cancel()
				}
			}
			tc.Target = nil
		}
	}
	if tab.cancel != nil {
		tab.cancel()
	}
}

// closeTabTarget closes one owned tab without cancelling the root browser
// context. For launchPrivate's initial tab (isPrivateRoot), it detaches and
// closes the target via the browser executor so sibling tabs stay alive.
func closeTabTarget(browserCtx context.Context, tab *tabEntry) {
	if tab == nil {
		return
	}
	if tab.listenerCancel != nil {
		tab.listenerCancel()
	}
	if tab.isPrivateRoot {
		if browserCtx == nil || browserCtx.Err() != nil {
			return
		}
		c := chromedp.FromContext(browserCtx)
		if c == nil || c.Browser == nil {
			return
		}
		closeCtx, cancel := context.WithTimeout(browserCtx, tabOpTimeout)
		defer cancel()
		browserExec := cdp.WithExecutor(closeCtx, c.Browser)
		if tc := chromedp.FromContext(tab.ctx); tc != nil && tc.Target != nil && tc.Target.SessionID != "" {
			_ = target.DetachFromTarget().WithSessionID(tc.Target.SessionID).Do(browserExec)
		}
		if tab.id != "" {
			_ = target.CloseTarget(tab.id).Do(browserExec)
		}
		return
	}
	if tab.cancel != nil {
		tab.cancel()
	}
}

// closeRemainingTabs closes every non-root owned tab before closeBrowserOp
// runs during full teardownSession.
func closeRemainingTabs(closeCtx, browserCtx context.Context, tabs []*tabEntry) error {
	var firstErr error
	for _, tab := range tabs {
		if tab == nil {
			continue
		}
		if tab.listenerCancel != nil {
			tab.listenerCancel()
		}
		if tab.isPrivateRoot {
			// launchPrivate's closeBrowserOp sends Browser.close on browserCtx,
			// closing the root target and the Chromium process together.
			continue
		}
		if tab.ctx != nil && tab.ctx.Err() == nil && browserCtx != nil {
			if c := chromedp.FromContext(browserCtx); c != nil && c.Browser != nil && tab.id != "" {
				browserExec := cdp.WithExecutor(closeCtx, c.Browser)
				if tc := chromedp.FromContext(tab.ctx); tc != nil && tc.Target != nil && tc.Target.SessionID != "" {
					_ = target.DetachFromTarget().WithSessionID(tc.Target.SessionID).Do(browserExec)
				}
				if err := target.CloseTarget(tab.id).Do(browserExec); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
		if tab.cancel != nil {
			tab.cancel()
		}
	}
	return firstErr
}

// registerTabScreencastListener registers one screencast listener for tab's
// entire lifetime and gates frame ingest on tab.id == e.activeTabID && e.rawQ != nil.
func (e *ChromiumEngine) registerTabScreencastListener(tab *tabEntry) {
	if tab == nil || tab.listenerCtx == nil {
		return
	}
	chromedp.ListenTarget(tab.listenerCtx, func(ev any) {
		f, ok := ev.(*page.EventScreencastFrame)
		if !ok {
			return
		}
		e.ingestTabScreencastFrame(tab, f)
	})
}

func (e *ChromiumEngine) ingestTabScreencastFrame(tab *tabEntry, f *page.EventScreencastFrame) {
	if tab == nil || f == nil {
		return
	}
	e.mu.Lock()
	if e.activeTabID != tab.id || e.rawQ == nil {
		e.mu.Unlock()
		return
	}
	rawQ := e.rawQ
	acks := e.acks
	lifecycle := tab.lifecycle
	e.streamSeq++
	seq := e.streamSeq
	e.mu.Unlock()

	afterFCP := lifecycle == nil || lifecycle.afterFCP.Load()
	e.receiveScreencastFrameTo(acks, f, afterFCP)
	rawQ.put(seqRawFrame{seq: seq, data: f.Data, meta: f.Metadata, afterFCP: afterFCP})
}

func (e *ChromiumEngine) watchTabCrash(tab *tabEntry, crashed chan struct{}, crashedOnce *sync.Once) {
	if tab == nil || tab.listenerCtx == nil || crashed == nil || crashedOnce == nil {
		return
	}
	chromedp.ListenTarget(tab.listenerCtx, func(ev any) {
		if _, ok := ev.(*target.EventTargetCrashed); ok {
			e.handleTabCrash(tab, crashed, crashedOnce)
		}
	})
}

func (e *ChromiumEngine) handleTabCrash(tab *tabEntry, crashed chan struct{}, crashedOnce *sync.Once) {
	if tab == nil || crashed == nil || crashedOnce == nil {
		return
	}
	e.mu.Lock()
	active := e.isActiveTabLocked(tab) && e.sessionCrashed == crashed
	e.mu.Unlock()
	if active {
		crashedOnce.Do(func() {
			close(crashed)
		})
	}
}
