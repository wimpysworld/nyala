package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/wimpysworld/nyala/internal/render"
)

// gracefulCloseTimeout gives healthy local Chromium time to flush state while
// keeping a stuck close below one second.
const gracefulCloseTimeout = 500 * time.Millisecond

// startSession builds one live browser session from the engine's held state and
// starts the screencast and frame loop. It launches the allocator and context,
// registers a crash watcher, starts the stream and consuming frame loop, then
// dispatches navigation to the held URL without waiting for full page load. The
// returned channel is closed when the page reports Target.targetCrashed, so the
// supervisor can rebuild. All session state (scroll, backend, cell px) is read
// from the engine, never from a dead context. A rebuild navigates to the held
// launch URL (Navigate records it once and OpenURL never rewrites it), keeping
// the backend and cell state; the held scroll offset replays only when the
// crashed page was that launch URL, after its first contentful paint. The
// labelProcessSpawned mark is kept for a shared profile too, where launch may
// only connect to a browser another instance spawned, and for a remote attach,
// which then adds the labelRemoteAttached mark with the lost launch controls.
func (e *ChromiumEngine) startSession() (crashed chan struct{}, err error) {
	timer := newLoadTimer()
	if err = e.launch(e.browserFlag); err != nil {
		return nil, err
	}
	timer.mark(labelProcessSpawned)
	e.mu.Lock()
	if e.remoteURL != "" {
		timer.mark(labelRemoteAttached + ": " + strings.Join(RemoteLostControls(), ", "))
	}
	ctx := e.ctx
	browserCtx := e.browserCtx
	tab0 := e.activeTabLocked()
	attachTargetID := e.attachTargetID
	url := e.url
	frames := e.frames
	closing := e.closing
	scrollX, scrollY := e.scrollX, e.scrollY
	if e.currentURL != "" && e.currentURL != url {
		// The rebuild target is the launch URL, not the crashed page, so a
		// stale offset from another document must not replay onto it.
		scrollX, scrollY = 0, 0
		e.scrollX, e.scrollY, e.scrollYTarget = 0, 0, 0
	}
	if tab0 != nil {
		tab0.scrollX, tab0.scrollY, tab0.scrollYTarget = e.scrollX, e.scrollY, e.scrollYTarget
	}
	cx, cy := wheelCentre(e.cols, e.rows, e.cellW, e.cellH, e.layoutScale())
	e.mu.Unlock()
	// Cache the browser product, user agent, and native client hints once per engine.
	// A rebuild reuses them. A failure degrades to an empty version string and no
	// user-agent override, while missing client hints keep the legacy override.
	e.fetchBrowserVersion(ctx)
	// Probe WebGL support once the page context exists. The probe runs
	// synchronously before navigation, so it cannot race Page.navigate, and
	// webGLProbeTimeout bounds a stalled evaluate. A failure or timeout leaves
	// the tier unknown and never fails the session.
	e.probeWebGL(ctx)
	if err := e.applyUserAgentOverride(ctx); err != nil {
		e.teardownSession()
		return nil, err
	}

	// Feed a bounded, drop-oldest queue to a small pool of decode
	// workers, so several frames decode in parallel and the block-backend frame rate is
	// no longer capped by a single ~28 ms decode. A collector re-serialises the pool by
	// arrival sequence, so the live screen stays monotonic.
	workers := decodeWorkerCount()
	rawQ := newRawFrameQueue(workers + 1)
	// acks is the unbounded FIFO the ack pump drains. The pump starts before
	// StartScreencast, so the first delivered frame can release Chromium's in-flight
	// credit at once without running a CDP command on the event goroutine.
	acks := newAckQueue()
	ackPumpDone := make(chan struct{})
	ts := &textSync{}
	// reSnap, reflow, and scroll clock the snapshot goroutine off the page, not off
	// frame delivery: reSnap fires an immediate re-snapshot on resize or backend
	// switch (restartStream), reflow carries the debounced networkAlmostIdle late
	// reflow (watchLifecycle), and scroll carries the debounced scroll-offset change the
	// frame loop detects. Each is capacity 1 latest-wins, so a burst coalesces to one
	// wake. All are goroutine-scoped to this stream, so streamCtx cancellation stops
	// the goroutines cleanly on tab switch or session teardown.
	reSnap := make(chan struct{}, 1)
	reflow := make(chan struct{}, 1)
	scroll := make(chan struct{}, 1)
	// reEmit carries the held-frame re-emit poke from the snapshot goroutine to the
	// frame loop, so a static page repaints with text once the snapshot publishes.
	// Capacity 1 latest-wins, so a burst of publishes coalesces to one re-emit.
	reEmit := make(chan struct{}, 1)
	var lifecycle *sessionLifecycle
	if tab0 != nil && tab0.lifecycle != nil {
		lifecycle = tab0.lifecycle
	} else {
		lifecycle = newSessionLifecycle()
	}
	streamCtx, streamCancel := context.WithCancel(ctx)
	tabOps := newTabOpQueue()
	crashed = make(chan struct{})
	crashedOnce := &sync.Once{}
	if err := e.activateSession(ctx, func() {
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
		e.lifecycle = lifecycle
		e.timing = timer
		e.screencastFmt = screencastFmt{}
		e.screencastStarted = false
		e.streamSeq = 0
		e.tabOps = tabOps
		e.sessionCrashed = crashed
		e.sessionCrashedOnce = crashedOnce
		if tab0 != nil {
			tab0.colourScheme = e.colourScheme
		}
	}); err != nil {
		streamCancel()
		e.teardownSession()
		return nil, err
	}

	// Every listener, queue, worker, collector, and acknowledgement path is live
	// before navigation. Page.navigate can commit and paint immediately, so no
	// event or first post-commit frame may race plumbing construction.
	if tab0 != nil {
		e.watchTabCrash(tab0, crashed, crashedOnce)
		e.watchLifecycleForTab(tab0)
		e.registerTabScreencastListener(tab0)
	} else {
		e.watchCrash(crashed)
		e.watchLifecycle(ctx, lifecycle)
		e.registerScreencastListener(ctx, rawQ)
	}
	e.watchBrowserTargets(browserCtx, tabOps)
	go func() {
		defer close(ackPumpDone)
		e.ackPump(streamCtx, acks)
	}()
	{
		// Live: a pool of decode workers feeds one collector that re-serialises them by
		// arrival sequence and owns the compose, the held-frame re-emit, the scroll
		// tracking, and the frame send. The decoded channel is buffered to the worker
		// count so a finished worker never blocks handing off to the collector. The
		// pipeline completion joins both the collector and every worker.
		decoded := make(chan decodedFrame, workers)
		publisherDone := make(chan struct{})
		e.mu.Lock()
		e.framePublisherDone = publisherDone
		e.mu.Unlock()
		go e.runDecodePipeline(streamCtx, rawQ, decoded, frames, ts, scroll, reEmit, workers, publisherDone)
	}

	// Dispatch raw Page.navigate and wait only for its matching main-frame commit.
	// Capture starts after that commit, so about:blank can never enter the raw queue
	// or clear the viewer's loading cue. Full load and held subresources do not gate
	// progressive image delivery. The navGuard context aborts the unbounded
	// commit and readiness waits when the renderer crashes or Close begins:
	// on the supervised rebuild path this code runs on the supervisor
	// goroutine, and a navigation that never commits (a hung proxy, a
	// captive portal, a second renderer crash) would otherwise park the
	// supervisor forever and deadlock Close on supDone.
	navCtx, stopGuard := navGuard(ctx, crashed, closing)
	if attachTargetID != "" {
		err = e.attachAndStartCapture(ctx, navCtx, browserCtx, tab0, lifecycle)
	} else {
		err = e.navigateAndStartCapture(ctx, navCtx, lifecycle, url)
	}
	stopGuard()
	if err != nil {
		// Teardown clears the load state, so record the failure after it, or
		// the viewer would never see the error state.
		e.teardownSession()
		e.applyLoadEvent(loadEventNavError)
		return nil, err
	}
	timer.mark(labelScreencastStarted)
	// Text sync starts only after the committed document exists. Its first
	// snapshot separately waits for this main frame's first contentful paint.
	textSyncDone := make(chan struct{})
	tabWorkerDone := make(chan struct{})
	e.mu.Lock()
	e.textSyncDone = textSyncDone
	e.tabWorkerDone = tabWorkerDone
	e.mu.Unlock()
	go func() {
		defer close(textSyncDone)
		e.runTextSync(streamCtx, ts, reSnap, reflow, scroll, reEmit)
	}()
	// Start the serialised tab worker after initial tab 0 setup finishes so any
	// Target.targetCreated queued during load drains cleanly without racing startup.
	go e.runTabWorker(browserCtx, tabOps, tabWorkerDone)
	if scrollX != 0 || scrollY != 0 {
		// Replay the held offset only after the main frame's first
		// contentful paint: at commit the document has no height yet, so
		// Chromium would clamp the wheel to zero and lose the position. The
		// goroutine is stream-scoped; tab switch or teardown cancels streamCtx.
		go func() {
			select {
			case <-lifecycle.fcp:
			case <-streamCtx.Done():
				return
			}
			wheel := input.DispatchMouseEvent(input.MouseWheel, cx, cy).
				WithDeltaX(float64(scrollX)).
				WithDeltaY(float64(scrollY))
			_ = chromedp.Run(streamCtx, wheel)
		}()
	}
	e.notifyTabEvents()
	return crashed, nil
}

// activateSession applies any recorded DEC 2031 colour scheme before marking
// the session live. It re-checks e.colourScheme under e.mu before flipping
// sessionActive to true so a live SetColourScheme arriving during startup is
// neither dropped nor applied out of order.
func (e *ChromiumEngine) activateSession(ctx context.Context, publish func()) error {
	var applied string
	for {
		e.mu.Lock()
		scheme := e.colourScheme
		if scheme == applied {
			if publish != nil {
				publish()
			}
			e.sessionActive = true
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()
		if err := e.applyColourScheme(ctx, scheme); err != nil {
			return err
		}
		applied = scheme
	}
}

// navGuard derives a context for the startup navigation waits that is
// cancelled when the session crashes or the engine starts closing, so
// waitForCommit and the capture-readiness wait can never park the caller
// forever. The returned stop func releases the watcher; call it as soon as the
// guarded waits finish.
func navGuard(ctx context.Context, crashed, closing <-chan struct{}) (context.Context, func()) {
	navCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer cancel()
		select {
		case <-crashed:
		case <-closing:
		case <-stopped:
		}
	}()
	var once sync.Once
	return navCtx, func() { once.Do(func() { close(stopped) }) }
}

// navigateAndStartCapture is the startup ordering seam: prepared plumbing first,
// raw navigation second, matching commit third, and initial capture last. ctx is
// the session context; waitCtx bounds the navigation and readiness waits (the
// navGuard cancels it on a crash or Close) and must never reach the screencast
// start, whose session-identity check compares Done channels and would treat a
// derived context as a foreign session and silently skip the start.
func (e *ChromiumEngine) navigateAndStartCapture(ctx, waitCtx context.Context, lifecycle *sessionLifecycle, url string) error {
	if err := e.navigateToCommit(waitCtx, lifecycle, url); err != nil {
		return err
	}
	return e.startCaptureAfterCommit(ctx, waitCtx, lifecycle)
}

// attachAndStartCapture finishes startup for a --target attach without calling
// Page.navigate. Lifecycle listeners are already registered on tab0 before
// enableLifecycle runs, so reading Page.getFrameTree, document.readyState, and
// FCP state afterwards handles both already-loaded and still-loading targets
// cleanly, then applies live Block font forcing and starts capture.
func (e *ChromiumEngine) attachAndStartCapture(ctx, waitCtx, browserCtx context.Context, tab0 *tabEntry, lifecycle *sessionLifecycle) error {
	if err := enableLifecycle(ctx); err != nil {
		return fmt.Errorf("engine: enable attached target lifecycle: %w", err)
	}
	if tab0 != nil {
		inspectCtx, inspectCancel := context.WithTimeout(waitCtx, tabOpTimeout)
		frameURL, docTitle, err := inspectAttachedTab(inspectCtx, tab0)
		inspectCancel()
		if err != nil {
			return fmt.Errorf("engine: inspect attached target: %w", err)
		}
		e.mu.Lock()
		if frameURL != "" {
			tab0.currentURL = frameURL
			e.currentURL = frameURL
			if tab0.launchURL == "" {
				tab0.launchURL = frameURL
			}
			if e.url == "" {
				e.url = frameURL
			}
		}
		if docTitle != "" {
			tab0.currentTitle = docTitle
			e.currentTitle = docTitle
		}
		e.mu.Unlock()
	}
	e.syncFontForcing(ctx)
	if tab0 != nil && browserCtx != nil && browserCtx.Err() == nil {
		if c := chromedp.FromContext(browserCtx); c != nil && c.Browser != nil && tab0.id != "" {
			actCtx, actCancel := context.WithTimeout(browserCtx, tabOpTimeout)
			_ = target.ActivateTarget(tab0.id).Do(cdp.WithExecutor(actCtx, c.Browser))
			actCancel()
		}
	}
	return e.startCaptureAfterCommit(ctx, waitCtx, lifecycle)
}

// startCaptureAfterCommit starts capture at the navigation commit. Chromium can
// briefly reject StartScreencast with "Not attached to an active page" while the
// committed renderer becomes active. That specific state waits for the matching
// main frame's DOMContentLoaded lifecycle event and retries once. This is an
// event-driven readiness retry, not a load wait or timer; a held subresource does
// not delay it. The readiness wait selects on waitCtx so a crash or Close
// releases it; the screencast starts take the session ctx, which carries the
// identity transitionScreencastLocked validates.
func (e *ChromiumEngine) startCaptureAfterCommit(ctx, waitCtx context.Context, lifecycle *sessionLifecycle) error {
	err := e.startInitialScreencast(ctx)
	if !pageNotActive(err) {
		return err
	}
	select {
	case <-lifecycle.domReady:
	case <-waitCtx.Done():
		return waitCtx.Err()
	}
	return e.startInitialScreencast(ctx)
}

func pageNotActive(err error) bool {
	var cdpErr *cdproto.Error
	return errors.As(err, &cdpErr) && cdpErr.Code == -32000 && cdpErr.Message == "Not attached to an active page"
}

// navigateToCommit dispatches raw Page.navigate and waits for the matching
// main-frame EventFrameNavigated. It does not wait for DOMContentLoaded, load, or
// network idle. ErrorText remains renderable: Chromium commits its error document
// under the returned frame and loader, so it follows the same commit gate.
func (e *ChromiumEngine) navigateToCommit(ctx context.Context, lifecycle *sessionLifecycle, url string) error {
	frameID, loaderID, isDownload, err := e.runNavigate(ctx, url)
	if err != nil {
		return fmt.Errorf("engine: navigate: %w", err)
	}
	if isDownload {
		return fmt.Errorf("engine: navigate: target became a download")
	}
	if _, err := lifecycle.waitForCommit(ctx, frameID, loaderID); err != nil {
		return fmt.Errorf("engine: wait for navigation commit: %w", err)
	}
	return nil
}

// runNavigate executes raw Page.navigate or the deterministic test hook. The
// CDP errorText result is dropped: Chromium commits its error document under
// the returned frame and loader, so rendering needs only those.
func (e *ChromiumEngine) runNavigate(ctx context.Context, url string) (frameID cdp.FrameID, loaderID cdp.LoaderID, isDownload bool, err error) {
	if e.navigateOp != nil {
		return e.navigateOp(ctx, url)
	}
	err = chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		frameID, loaderID, _, isDownload, err = page.Navigate(url).Do(ctx)
		return err
	}))
	return
}

// finishStartup marks the supervisor as live after startup has a session. If
// Close won the race while startup was blocked, it cancels the new session and
// closes the lifecycle channels that no supervisor will own.
func (e *ChromiumEngine) finishStartup() error {
	e.mu.Lock()
	closing := e.closing
	frames := e.frames
	supDone := e.supDone
	if channelClosed(closing) {
		e.supervised = false
		e.mu.Unlock()
		e.teardownSession()
		if frames != nil {
			close(frames)
		}
		if supDone != nil {
			close(supDone)
		}
		return context.Canceled
	}
	e.supervised = true
	e.mu.Unlock()
	return nil
}

// channelClosed reports whether ch has already been closed without blocking.
func channelClosed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// watchCrash registers a ListenTarget handler that closes crashed on the first
// Target.targetCrashed event. A sync.Once guards the close because the listener
// may fire more than once, matching the rest of the file's once idiom. The
// supervisor selects on crashed to trigger a rebuild.
func (e *ChromiumEngine) watchCrash(crashed chan struct{}) {
	e.mu.Lock()
	ctx := e.ctx
	e.mu.Unlock()
	var once sync.Once
	chromedp.ListenTarget(ctx, func(ev any) {
		if _, ok := ev.(*target.EventTargetCrashed); ok {
			once.Do(func() {
				close(crashed)
			})
		}
	})
}

// navigationCommit is the identity of one committed top-frame document.
type navigationCommit struct {
	frameID  cdp.FrameID
	loaderID cdp.LoaderID
}

// sessionLifecycle retains navigation commits in an unbounded FIFO and latches
// main-frame first contentful paint. The listener can therefore run before the
// Page.navigate command without blocking or losing a commit that arrives before
// the command response supplies its frame and loader identifiers.
type sessionLifecycle struct {
	mu         sync.Mutex
	commits    []navigationCommit
	head       int
	ready      chan struct{}
	mainFrame  cdp.FrameID
	mainLoader cdp.LoaderID
	fcp        chan struct{}
	fcpOnce    sync.Once
	afterFCP   atomic.Bool
	domReady   chan struct{}
	domOnce    sync.Once
}

func newSessionLifecycle() *sessionLifecycle {
	return &sessionLifecycle{ready: make(chan struct{}, 1), fcp: make(chan struct{}), domReady: make(chan struct{})}
}

func (s *sessionLifecycle) recordDOMContentLoaded(frameID cdp.FrameID, loaderID cdp.LoaderID) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	mainFrame := s.mainFrame
	mainLoader := s.mainLoader
	s.mu.Unlock()
	if mainFrame == "" || frameID != mainFrame || (loaderID != "" && mainLoader != "" && loaderID != mainLoader) {
		return false
	}
	s.domOnce.Do(func() { close(s.domReady) })
	return true
}

func (s *sessionLifecycle) recordCommit(frame *cdp.Frame) {
	if s == nil || frame == nil || frame.ParentID != "" {
		return
	}
	s.mu.Lock()
	s.mainFrame = frame.ID
	s.mainLoader = frame.LoaderID
	s.commits = append(s.commits, navigationCommit{frameID: frame.ID, loaderID: frame.LoaderID})
	s.mu.Unlock()
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func (s *sessionLifecycle) recordFCP(frameID cdp.FrameID, loaderID ...cdp.LoaderID) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	mainFrame := s.mainFrame
	mainLoader := s.mainLoader
	s.mu.Unlock()
	eventLoader := cdp.LoaderID("")
	if len(loaderID) > 0 {
		eventLoader = loaderID[0]
	}
	if mainFrame == "" || frameID != mainFrame || (eventLoader != "" && mainLoader != "" && eventLoader != mainLoader) {
		return false
	}
	s.afterFCP.Store(true)
	s.fcpOnce.Do(func() { close(s.fcp) })
	return true
}

// seedFrame records the initial main-frame identifiers read from
// Page.getFrameTree when attaching to an already-existing target, without
// overwriting a main frame already recorded by an EventFrameNavigated commit.
func (s *sessionLifecycle) seedFrame(frame *cdp.Frame) {
	if s == nil || frame == nil || frame.ParentID != "" {
		return
	}
	s.mu.Lock()
	if s.mainFrame == "" {
		s.mainFrame = frame.ID
		s.mainLoader = frame.LoaderID
	}
	s.mu.Unlock()
}

// latchReady marks DOMContentLoaded and firstContentfulPaint as already
// reached when attaching to a target whose document has progressed past
// "loading", so runTextSync and AfterFCP frames never stall on past events.
func (s *sessionLifecycle) latchReady() {
	if s == nil {
		return
	}
	s.afterFCP.Store(true)
	s.domOnce.Do(func() { close(s.domReady) })
	s.fcpOnce.Do(func() { close(s.fcp) })
}

// isMainFrame reports whether frameID is the recorded main frame, so the
// lifecycle watcher applies within-document URL updates from the top frame
// only and ignores subframe events. It is false before the first commit.
func (s *sessionLifecycle) isMainFrame(frameID cdp.FrameID) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mainFrame != "" && frameID == s.mainFrame
}

func (s *sessionLifecycle) popMatching(frameID cdp.FrameID, loaderID cdp.LoaderID) (navigationCommit, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.head < len(s.commits) {
		commit := s.commits[s.head]
		s.head++
		if (frameID == "" || commit.frameID == frameID) && (loaderID == "" || commit.loaderID == loaderID) {
			if s.head == len(s.commits) {
				s.commits = s.commits[:0]
				s.head = 0
			}
			return commit, true
		}
	}
	s.commits = s.commits[:0]
	s.head = 0
	return navigationCommit{}, false
}

func (s *sessionLifecycle) waitForCommit(ctx context.Context, frameID cdp.FrameID, loaderID cdp.LoaderID) (navigationCommit, error) {
	if s == nil {
		return navigationCommit{}, fmt.Errorf("no lifecycle tracker")
	}
	for {
		if commit, ok := s.popMatching(frameID, loaderID); ok {
			return commit, nil
		}
		select {
		case <-s.ready:
		case <-ctx.Done():
			return navigationCommit{}, ctx.Err()
		}
	}
}

// afterMainFrameFCP reports the listener-ordered FCP state for a newly received
// screencast frame. Tests without session lifecycle retain the historical true
// default, while every live session installs a tracker before capture can start.
func (e *ChromiumEngine) afterMainFrameFCP() bool {
	e.mu.Lock()
	lifecycle := e.lifecycle
	e.mu.Unlock()
	return lifecycle == nil || lifecycle.afterFCP.Load()
}

// watchLifecycle records top-frame commits, latches the matching main-frame FCP,
// and retains the existing late-reflow and layout-shift triggers. It also
// records the committed main-frame URL for CurrentURL, kept fresh across SPA
// and fragment moves by Page.navigatedWithinDocument, and drops the page-search
// state on a main-frame commit, because the new document carries neither the
// highlights nor the page-side match list. It attaches before raw navigation and
// before screencast start.
func (e *ChromiumEngine) watchLifecycle(ctx context.Context, lifecycle *sessionLifecycle) {
	e.watchLifecycleWithTab(ctx, nil, lifecycle)
}

func (e *ChromiumEngine) watchLifecycleForTab(tab *tabEntry) {
	if tab == nil || tab.listenerCtx == nil {
		return
	}
	e.watchLifecycleWithTab(tab.listenerCtx, tab, tab.lifecycle)
}

func (e *ChromiumEngine) watchLifecycleWithTab(listenCtx context.Context, tab *tabEntry, lifecycle *sessionLifecycle) {
	targetCtx := listenCtx
	if tab != nil && tab.ctx != nil {
		targetCtx = tab.ctx
	}
	chromedp.ListenTarget(listenCtx, func(ev any) {
		switch t := ev.(type) {
		case *page.EventFrameNavigated:
			lifecycle.recordCommit(t.Frame)
			if t.Frame != nil && t.Frame.ParentID == "" {
				e.applyLoadEventForTab(tab, loadEventCommit)
				e.recordTabURL(tab, t.Frame.URL)
				// The new document carries neither the search highlights nor
				// the page-side search state, so the held counts go with it.
				e.resetFindForTab(tab)
				e.refreshTitleForTab(tab)
			}
		case *page.EventNavigatedWithinDocument:
			if lifecycle.isMainFrame(t.FrameID) {
				e.recordTabURL(tab, t.URL)
				e.refreshTitleForTab(tab)
			}
		case *target.EventTargetInfoChanged:
			e.handleTargetInfoChangedForTab(targetCtx, tab, t.TargetInfo)
		case *page.EventLifecycleEvent:
			switch t.Name {
			case "DOMContentLoaded":
				if lifecycle.recordDOMContentLoaded(t.FrameID, t.LoaderID) {
					e.applyLoadEventForTab(tab, loadEventDOMReady)
				}
			case "firstContentfulPaint":
				if lifecycle.recordFCP(t.FrameID, t.LoaderID) {
					e.applyLoadEventForTab(tab, loadEventFCP)
					e.pokeReflowForTab(tab)
				}
			case "load":
				if lifecycle.isMainFrame(t.FrameID) {
					e.applyLoadEventForTab(tab, loadEventLoad)
				}
			case "networkAlmostIdle":
				e.pokeReflowForTab(tab)
			}
		case *runtime.EventBindingCalled:
			if isLayoutShiftBinding(t.Name) {
				kind, ok := parseLayoutShiftPayload(t.Payload)
				if ok {
					e.handleLayoutShiftPayloadForTab(tab, kind, t.ExecutionContextID)
				}
			}
		}
	})
}

// loadEvent is one input to the load-state machine.
type loadEvent int

const (
	// loadEventCommit is a main-frame Page.frameNavigated commit.
	loadEventCommit loadEvent = iota
	// loadEventFCP is the main frame's firstContentfulPaint lifecycle event.
	loadEventFCP
	// loadEventDOMReady is the main frame's DOMContentLoaded lifecycle event.
	loadEventDOMReady
	// loadEventLoad is the main frame's load lifecycle event.
	loadEventLoad
	// loadEventNavError is a navigation failure on the startup path.
	loadEventNavError
	// loadEventTeardown is a session teardown.
	loadEventTeardown
)

// transitionLoadState applies one load event to a load state and returns the
// next state. Progress is monotonic per navigation, so an out-of-order CDP
// event never regresses it: a commit resets to indeterminate, first
// contentful paint sets 50 per cent (first pixels, the perceptual midpoint),
// DOMContentLoaded sets 75 per cent (DOM complete, subresources pending),
// and load clears. A percentage milestone applies only after a commit and
// only when it raises the held percentage, so FCP after DOMContentLoaded
// keeps 75 and a milestone after load keeps clear. An error holds until the
// next commit or a teardown. It is the pure decision watchLifecycle applies,
// factored out so it is unit-tested without a browser.
func transitionLoadState(s render.LoadState, ev loadEvent) render.LoadState {
	switch ev {
	case loadEventCommit:
		return render.LoadState{State: render.LoadIndeterminate}
	case loadEventFCP:
		return raiseLoadPercent(s, 50)
	case loadEventDOMReady:
		return raiseLoadPercent(s, 75)
	case loadEventLoad:
		if s.State == render.LoadError {
			return s
		}
		return render.LoadState{}
	case loadEventNavError:
		return render.LoadState{State: render.LoadError}
	case loadEventTeardown:
		return render.LoadState{}
	}
	return s
}

// raiseLoadPercent applies a determinate milestone monotonically: it moves an
// indeterminate state to the percentage, raises a lower percentage, and leaves
// every other state (clear, error, a higher percentage) unchanged.
func raiseLoadPercent(s render.LoadState, pct int) render.LoadState {
	switch s.State {
	case render.LoadIndeterminate:
		return render.LoadState{State: render.LoadPercentage, Percent: pct}
	case render.LoadPercentage:
		if pct > s.Percent {
			return render.LoadState{State: render.LoadPercentage, Percent: pct}
		}
	}
	return s
}

// LoadState returns the current load-progress snapshot. It takes only the
// state lock and never waits on the browser, in the FindState pattern.
func (e *ChromiumEngine) LoadState() render.LoadState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loadState
}

// applyLoadEvent advances the held load state through transitionLoadState
// under the state lock. An event is applied only while sessionActive is set,
// so a lifecycle or navigation callback that was queued when teardownSession
// ran cannot repopulate the cleared state with a dead session's indicator.
// The startup navigation error is exempt, because startSession records it
// after teardown so the viewer sees the error state.
func (e *ChromiumEngine) applyLoadEvent(ev loadEvent) {
	e.applyLoadEventForTab(nil, ev)
}

func (e *ChromiumEngine) applyLoadEventForTab(tab *tabEntry, ev loadEvent) {
	e.mu.Lock()
	if e.sessionActive || ev == loadEventNavError {
		if tab != nil {
			tab.loadState = transitionLoadState(tab.loadState, ev)
			if e.isActiveTabLocked(tab) {
				e.loadState = tab.loadState
			}
		} else {
			e.loadState = transitionLoadState(e.loadState, ev)
			if active := e.activeTabLocked(); active != nil {
				active.loadState = e.loadState
			}
		}
	}
	e.mu.Unlock()
}

// recordNavDispatchErrorForTab records a failed navigation dispatch from OpenURL
// or SendNav as the error load state, so a navigation that never starts does not
// leave the indicator stuck at indeterminate. Unlike the startup navigation
// error, it applies only while sessionActive is set: the session stays live
// around a mid-session dispatch failure, and a dispatch that loses a race with
// teardown must not repopulate the cleared state. The next successful commit
// resets the state to indeterminate, so the error is bounded.
func (e *ChromiumEngine) recordNavDispatchErrorForTab(tab *tabEntry) {
	e.mu.Lock()
	if e.sessionActive {
		if tab != nil {
			tab.loadState = transitionLoadState(tab.loadState, loadEventNavError)
			if e.isActiveTabLocked(tab) {
				e.loadState = tab.loadState
			}
		} else {
			e.loadState = transitionLoadState(e.loadState, loadEventNavError)
			if active := e.activeTabLocked(); active != nil {
				active.loadState = e.loadState
			}
		}
	}
	e.mu.Unlock()
}

// handleLayoutShiftPayload applies one decoded layout-shift binding payload. An
// announce names the isolated world the observer runs in, so it records the
// execution context id; a navigation builds a fresh world, so the newest announce
// replaces any stale id. An announce that fills a previously empty id also pokes
// the reflow channel once, because a cycle from a graphics backend to Block on a
// quiet page has no other trigger and would hold with no text. An announce that
// only replaces a live id does not poke, because it is not a layout shift. An
// announce is applied only while layoutShiftActive is set, so a callback that was
// queued when disableLayoutShift or teardownSession ran cannot restore a dead
// execution context id. A shift
// pokes the reflow channel. It is the listener logic, factored out of
// watchLifecycle so it is unit-tested without a browser.
func (e *ChromiumEngine) handleLayoutShiftPayload(kind string, ctxID runtime.ExecutionContextID) {
	e.handleLayoutShiftPayloadForTab(nil, kind, ctxID)
}

func (e *ChromiumEngine) handleLayoutShiftPayloadForTab(tab *tabEntry, kind string, ctxID runtime.ExecutionContextID) {
	switch kind {
	case layoutShiftPayloadAnnounce:
		e.mu.Lock()
		var active, wasEmpty, poke bool
		if tab != nil {
			active = tab.layoutShiftActive
			wasEmpty = tab.layoutShiftCtxID == 0
			if active {
				tab.layoutShiftCtxID = ctxID
				if e.isActiveTabLocked(tab) {
					e.layoutShiftCtxID = ctxID
					poke = wasEmpty && ctxID != 0
				}
			}
		} else {
			active = e.layoutShiftActive
			wasEmpty = e.layoutShiftCtxID == 0
			if active {
				e.layoutShiftCtxID = ctxID
				if cur := e.activeTabLocked(); cur != nil {
					cur.layoutShiftCtxID = ctxID
				}
				poke = wasEmpty && ctxID != 0
			}
		}
		e.mu.Unlock()
		if poke {
			e.pokeReflow()
		}
	case layoutShiftPayloadShift:
		e.pokeReflowForTab(tab)
	}
}

// refreshTitleForTab reads document.title asynchronously for CurrentTitle after
// a main-frame navigation. It evaluates in the held layout-shift isolated world
// through walkEvaluateParams, so the page cannot observe the read, and runs on
// its own goroutine bounded by inputDispatchTimeout, so a wedged browser drops
// the read instead of parking the event thread. A zero context id or an
// evaluate error records nothing; Target.targetInfoChanged covers the title
// once the world announces or the page sets it later.
func (e *ChromiumEngine) refreshTitleForTab(tab *tabEntry) {
	e.mu.Lock()
	var ctx context.Context
	var ctxID runtime.ExecutionContextID
	if tab != nil {
		ctx = tab.ctx
		ctxID = tab.layoutShiftCtxID
	} else {
		ctx = e.ctx
		ctxID = e.layoutShiftCtxID
	}
	e.mu.Unlock()
	if ctx == nil || ctxID == 0 {
		return
	}
	go func() {
		runCtx, cancel := context.WithTimeout(ctx, inputDispatchTimeout)
		defer cancel()
		var title string
		err := chromedp.Run(runCtx, chromedp.ActionFunc(func(c context.Context) error {
			res, exc, evalErr := walkEvaluateParams("document.title", ctxID).Do(c)
			if evalErr != nil {
				return evalErr
			}
			if exc != nil {
				return fmt.Errorf("engine: title read threw: %s", exc.Text)
			}
			if res == nil || len(res.Value) == 0 {
				return fmt.Errorf("engine: title read returned no value")
			}
			return json.Unmarshal(res.Value, &title)
		}))
		if err != nil {
			return
		}
		e.recordTitleForContextForTab(tab, ctxID, title)
	}()
}

// recordTitleForContext records a title read that evaluated in the isolated
// world ctxID, and only while that world is still the held one in a live
// session. A read that started in a dying session can complete after teardown
// and a rebuild; without this check under mu it would overwrite the new
// session's title with the dead session's. This mirrors the sessionActive
// discipline applyLoadEvent and handleLayoutShiftPayload use.
func (e *ChromiumEngine) recordTitleForContext(ctxID runtime.ExecutionContextID, title string) {
	e.recordTitleForContextForTab(nil, ctxID, title)
}

func (e *ChromiumEngine) recordTitleForContextForTab(tab *tabEntry, ctxID runtime.ExecutionContextID, title string) {
	changed := false
	e.mu.Lock()
	if e.sessionActive {
		if tab != nil {
			if tab.layoutShiftCtxID == ctxID {
				changed = tab.currentTitle != title
				tab.currentTitle = title
				if e.isActiveTabLocked(tab) {
					e.currentTitle = title
				}
			}
		} else if e.layoutShiftCtxID == ctxID {
			e.currentTitle = title
			if cur := e.activeTabLocked(); cur != nil {
				changed = cur.currentTitle != title
				cur.currentTitle = title
			}
		}
	}
	e.mu.Unlock()
	if changed {
		e.notifyTabEvents()
	}
}

// handleTargetInfoChangedForTab records a title change reported by
// Target.targetInfoChanged for the engine's own page target, which covers SPA
// title changes without a navigation. It resolves the engine's target id from
// the chromedp context lazily, because the target attaches after the listener
// registers, then applies the pure decision in titleFromTargetInfo. It records
// only when the title differs from the held one, and only while ctx is still
// the live session's context, so an event delivered as a dying session tears
// down cannot overwrite the rebuilt session's title.
func (e *ChromiumEngine) handleTargetInfoChangedForTab(ctx context.Context, tab *tabEntry, info *target.Info) {
	var ownID target.ID
	var curTitle string
	if tab != nil {
		ownID = tab.id
		e.mu.Lock()
		curTitle = tab.currentTitle
		e.mu.Unlock()
	} else {
		c := chromedp.FromContext(ctx)
		if c == nil || c.Target == nil {
			return
		}
		ownID = c.Target.TargetID
		curTitle = e.CurrentTitle()
	}
	title, ok := titleFromTargetInfo(info, ownID, curTitle)
	if !ok {
		return
	}
	changed := false
	e.mu.Lock()
	if e.sessionActive {
		if tab != nil {
			if e.tabByID[tab.id] == tab {
				tab.currentTitle = title
				if e.isActiveTabLocked(tab) {
					e.currentTitle = title
				}
				changed = true
			}
		} else if e.ctx == ctx {
			e.currentTitle = title
			if cur := e.activeTabLocked(); cur != nil {
				cur.currentTitle = title
			}
			changed = true
		}
	}
	e.mu.Unlock()
	if changed {
		e.notifyTabEvents()
	}
}

// titleFromTargetInfo decides whether a Target.targetInfoChanged event carries
// a new title for the engine's own target. ok is false for a nil info, a
// different target, or a title equal to current, so an unchanged title is not
// re-recorded. It is the pure decision the listener applies, factored out so
// it is unit-tested without a browser.
func titleFromTargetInfo(info *target.Info, own target.ID, current string) (title string, ok bool) {
	if info == nil || info.TargetID != own {
		return "", false
	}
	if info.Title == current {
		return "", false
	}
	return info.Title, true
}

// isLayoutShiftBinding reports whether a Runtime.bindingCalled name is the
// layout-shift binding, so the lifecycle watcher pokes the reflow channel only for the
// engine's own binding and ignores any other page-registered binding. It is the pure
// match the listener runs, factored out so it is unit-tested without a browser.
func isLayoutShiftBinding(name string) bool {
	return name == layoutShiftBinding
}

// layoutShiftPayloadAnnounce is the payload the observer script sends once at
// install, so the engine learns the isolated execution context id it runs in.
const layoutShiftPayloadAnnounce = "announce"

// layoutShiftPayloadShift is the payload prefix the observer script sends on each
// qualifying layout shift, as 'shift:<cumulative>:<generation>'.
const layoutShiftPayloadShift = "shift"

// parseLayoutShiftPayload decodes a layout-shift binding payload into its kind. A
// Runtime binding takes exactly one string argument, so the script encodes both
// messages into one field: the literal 'announce' and
// 'shift:<cumulative>:<generation>'. The shift score and generation are validated
// but not returned, because the reflow trigger acts on the kind alone; the
// generation the overlay pairs on is read from the page in the snapshot sequence.
// ok is false for any other payload, including a malformed shift, so the caller
// ignores it rather than acting on a half-read message. It is the pure decode the
// listener runs, factored out so it is unit-tested without a browser.
func parseLayoutShiftPayload(payload string) (kind string, ok bool) {
	if payload == layoutShiftPayloadAnnounce {
		return layoutShiftPayloadAnnounce, true
	}
	parts := strings.Split(payload, ":")
	if len(parts) != 3 || parts[0] != layoutShiftPayloadShift {
		return "", false
	}
	if _, err := strconv.ParseFloat(parts[1], 64); err != nil {
		return "", false
	}
	if _, err := strconv.ParseInt(parts[2], 10, 64); err != nil {
		return "", false
	}
	return layoutShiftPayloadShift, true
}

// pokeReflow signals the snapshot goroutine for a debounced late re-snapshot. The
// send is latest-wins (select-with-default on a capacity-1 channel), so a burst of
// networkAlmostIdle events collapses to one pending wake and the event goroutine
// never blocks. It reads e.reflow under mu because watchLifecycle may fire before
// startSession sets the channel and teardownSession clears it; a nil channel drops
// the poke, which the no-backstop trigger tolerates.
func (e *ChromiumEngine) pokeReflow() {
	e.pokeReflowForTab(nil)
}

func (e *ChromiumEngine) pokeReflowForTab(tab *tabEntry) {
	e.mu.Lock()
	if tab != nil && !e.isActiveTabLocked(tab) {
		e.mu.Unlock()
		return
	}
	reflow := e.reflow
	e.mu.Unlock()
	if reflow == nil {
		return
	}
	select {
	case reflow <- struct{}{}:
	default:
	}
}

// teardownSession tears down the live session without closing the frames
// channel, so normal Close, error cleanup, and crash rebuild share one path. For
// a live session it runs closeBrowserOp bounded by gracefulCloseTimeout: a
// private engine sends Browser.close through chromedp.Cancel, and a shared
// profile closes its own target then terminates the browser only as the last
// client (sharedCloseOp). A close error, timeout, or dead session selects raw
// cancellation, so browser or CDP failure cannot block exit or crash rebuild.
// It then waits for the session's frame publisher and decode workers, then drains
// frames buffered before cancellation won its selects. This prevents an old-session
// frame surviving recovery and finalises decode-failure reporting before Close returns.
// It clears the per-session fields so a stale context is never reused. It
// deliberately keeps currentTitle, so a crash rebuild never blanks the
// terminal title. It clears the load state, so a crash rebuild or a failed
// navigation never carries a stale progress state.
func (e *ChromiumEngine) teardownSession() {
	e.mu.Lock()
	ctx := e.ctx
	browserCtx := e.browserCtx
	closeBrowser := e.closeBrowserOp
	cancel := e.cancel
	browserCancel := e.browserCancel
	closeTimeout := e.closeTimeout
	streamCancel := e.streamCancel
	acks := e.acks
	ackPumpDone := e.ackPumpDone
	publisherDone := e.framePublisherDone
	textSyncDone := e.textSyncDone
	tabOps := e.tabOps
	tabWorkerDone := e.tabWorkerDone
	remainingTabs := e.tabs
	frames := e.frames
	e.ctx, e.browserCtx, e.browserCancel, e.initialTabCancel = nil, nil, nil, nil
	e.streamCtx, e.streamCancel = nil, nil
	e.closeBrowserOp, e.cancel, e.acks, e.text = nil, nil, nil, nil
	e.ackPumpDone = nil
	e.rawQ = nil
	e.reSnap, e.reflow, e.scroll, e.reEmit = nil, nil, nil, nil
	e.lifecycle = nil
	e.framePublisherDone = nil
	e.textSyncDone = nil
	e.tabOps = nil
	e.tabWorkerDone = nil
	e.tabs = nil
	e.tabByID = nil
	e.activeTabID = ""
	e.sessionCrashed = nil
	e.sessionCrashedOnce = nil
	e.screencastFmt = screencastFmt{}
	e.screencastStarted = false
	e.sizedSurfaceW, e.sizedSurfaceH, e.sizedScale = 0, 0, 0
	e.sessionStreamErr = nil
	e.windowID = 0
	e.fontForcingID = ""
	e.forcedCellW, e.forcedCellH = 0, 0
	e.layoutShiftID = ""
	e.layoutShiftCtxID = 0
	e.cursorCtxID = 0
	e.layoutShiftActive = false
	e.sessionActive = false
	e.loadState = transitionLoadState(e.loadState, loadEventTeardown)
	e.mu.Unlock()
	tabOps.stop(context.Canceled)
	if streamCancel != nil {
		streamCancel()
	}
	acks.stop()
	if closeTimeout <= 0 {
		closeTimeout = gracefulCloseTimeout
	}
	closeGuardCtx := browserCtx
	if closeGuardCtx == nil {
		closeGuardCtx = ctx
	}
	if closeGuardCtx != nil && closeGuardCtx.Err() == nil && closeBrowser != nil {
		// chromedp.Cancel cancels ctx before it returns. Keep that cancellation
		// separate from the deadline that bounds the graceful close attempt.
		closeCtx, stopClose := context.WithTimeout(context.WithoutCancel(closeGuardCtx), closeTimeout)
		closeDone := make(chan error, 1)
		go func() {
			var err error
			if len(remainingTabs) > 0 {
				err = closeRemainingTabs(closeCtx, browserCtx, remainingTabs)
			}
			if berr := closeBrowser(closeCtx); err == nil {
				err = berr
			}
			closeDone <- err
		}()
		var closeFailed bool
		select {
		case err := <-closeDone:
			closeFailed = err != nil || errors.Is(closeCtx.Err(), context.DeadlineExceeded)
		case <-closeCtx.Done():
			closeFailed = true
		}
		stopClose()
		if closeFailed {
			for _, tab := range remainingTabs {
				if tab.listenerCancel != nil {
					tab.listenerCancel()
				}
				if !tab.isPrivateRoot && tab.cancel != nil {
					tab.cancel()
				}
			}
			if cancel != nil {
				cancel()
			} else if browserCancel != nil {
				browserCancel()
			}
		}
	} else {
		for _, tab := range remainingTabs {
			if tab.listenerCancel != nil {
				tab.listenerCancel()
			}
			if !tab.isPrivateRoot && tab.cancel != nil {
				tab.cancel()
			}
		}
		if cancel != nil {
			cancel()
		} else if browserCancel != nil {
			browserCancel()
		}
	}
	if tabWorkerDone != nil {
		<-tabWorkerDone
	}
	if ackPumpDone != nil {
		<-ackPumpDone
	}
	if textSyncDone != nil {
		<-textSyncDone
	}
	if publisherDone != nil {
		<-publisherDone
		drainFrames(frames)
	}
}

// supervise owns the engine lifetime and is the single owner of the session
// fields, so no teardown races with Close. It waits for a crash, a
// lost-connection context cancellation, or Close. On Close it tears the live
// session down and closes frames, the single point that closes it. On a crash or
// a lost connection it tears the dead session down and rebuilds from held state,
// re-navigating to the held URL so frames resume. A rebuild that fails to
// relaunch records the error and ends the supervisor, closing frames. Close has
// priority over a rebuild. The supervisor checks for Close before and after
// tearing down the failed session so it does not relaunch during shutdown.
func (e *ChromiumEngine) supervise(crashed chan struct{}) {
	defer close(e.supDone)
	defer close(e.frames)
	for {
		e.mu.Lock()
		watchCtx := e.browserCtx
		if watchCtx == nil {
			watchCtx = e.ctx
		}
		e.mu.Unlock()
		if watchCtx == nil {
			return
		}
		select {
		case <-e.closing:
			e.teardownSession()
			return
		case <-crashed:
		case <-watchCtx.Done():
		}
		// A concurrent Close always wins over a rebuild. The select picks a ready
		// case at random, so a crash or context cancellation racing Close can land
		// here with closing already set; re-check it and tear down instead of
		// relaunching Chromium during shutdown.
		if channelClosed(e.closing) {
			e.teardownSession()
			return
		}
		e.mu.Lock()
		sessionErr := e.sessionStreamErr
		e.mu.Unlock()
		next, err := e.rebuild()
		if err != nil {
			if !channelClosed(e.closing) {
				streamErr := fmt.Errorf("engine: rebuild screencast: %w", err)
				if sessionErr != nil {
					streamErr = fmt.Errorf("%w (recovery failed: %w)", sessionErr, err)
				}
				e.mu.Lock()
				e.streamErr = streamErr
				e.mu.Unlock()
			}
			return
		}
		crashed = next
	}
}

// rebuild tears down the dead session and starts a fresh one from held state. It
// returns the new session's crash channel or the relaunch error. On a shared
// profile a dead browser closes the websocket, the remote allocator cancels the
// holder context and with it e.ctx, and the rerun of launch reacquires the lock
// in the right mode on the same guard fd, so it relaunches or reconnects.
func (e *ChromiumEngine) rebuild() (chan struct{}, error) {
	e.teardownSession()
	// A dead browser's target ID does not survive a crash rebuild; clear it so
	// recovery creates a fresh target and navigates to the held URL.
	e.mu.Lock()
	e.attachTargetID = ""
	e.mu.Unlock()
	if channelClosed(e.closing) {
		return nil, context.Canceled
	}
	startSession := e.startSession
	if e.startSessionOp != nil {
		startSession = e.startSessionOp
	}
	return startSession()
}
