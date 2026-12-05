package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

const selectionMaxPlaceholder = "__NYALA_SELECTION_MAX__"

//go:embed selection.js
var selectionSource string

// selectionMaxBytes caps the selection one copy carries back from the page. It
// is the largest payload the terminal clipboard write accepts (the viewer's
// clipboardMaxBytes), so an oversized selection is refused at the source and
// never crosses the CDP wire for a write that would refuse it anyway.
const selectionMaxBytes = 74994

const (
	selectionMaxFrameDepth  = 8
	selectionMaxSubframes   = 32
	selectionCleanupTimeout = 250 * time.Millisecond
)

// SelectionResult holds the outcome of one explicit page copy.
type SelectionResult struct {
	Text    string
	Over    bool
	Refused bool
}

type selectionPayload struct {
	Text    string `json:"text"`
	Over    bool   `json:"over"`
	Refused bool   `json:"refused"`
}

// buildSelectionScript returns the page copy-interceptor function with the
// character cap substituted for its placeholder.
func buildSelectionScript() string {
	return strings.Replace(strings.TrimSpace(selectionSource), selectionMaxPlaceholder, strconv.Itoa(selectionMaxBytes), 1)
}

// Selection copies the page's current selection through Chromium's native Copy
// command under a transient main-world interceptor, falling back to DOM, text
// control, open Shadow DOM, and same-origin subframe reads. Custom web editors
// that manage virtual selections respond to the trusted copy event while host
// clipboard writes are blocked and zero window or document globals are added.
//
// An over-bound selection returns Over true with empty text so the caller
// refuses rather than truncates. A page that calls preventDefault() on copy
// without supplying non-empty plain text returns Refused true. Empty text with
// Over and Refused both false means nothing was selected or the dispatch did
// not land.
//
// It is a read of the page, not of the terminal. Nyala never reads the terminal
// or host clipboard, so no page can pull the user's clipboard contents through
// this seam.
func (e *ChromiumEngine) Selection() SelectionResult {
	e.mu.Lock()
	ctx := e.ctx
	browserCtx := e.browserCtx
	activeTabID := e.activeTabID
	e.mu.Unlock()
	if ctx == nil {
		return SelectionResult{}
	}
	if activeTabID == "" {
		if tc := chromedp.FromContext(ctx); tc != nil && tc.Target != nil {
			activeTabID = tc.Target.TargetID
		}
	}

	script := buildSelectionScript()
	var res SelectionResult
	err := e.runInput(ctx, chromedp.ActionFunc(func(c context.Context) error {
		out, runErr := runSelectionCopy(c, ctx, browserCtx, activeTabID, script)
		if runErr != nil {
			return runErr
		}
		res = out
		return nil
	}))
	if err != nil {
		return SelectionResult{}
	}
	return normaliseSelectionResult(res)
}

// normaliseSelectionResult enforces the UTF-8 byte cap in Go (the page cap
// counts UTF-16 code units, so multi-byte text can pass it and still exceed
// selectionMaxBytes) and normalises mutually exclusive result flags.
func normaliseSelectionResult(res SelectionResult) SelectionResult {
	if res.Over || len(res.Text) > selectionMaxBytes {
		return SelectionResult{Over: true}
	}
	if res.Text != "" {
		return SelectionResult{Text: res.Text}
	}
	if res.Refused {
		return SelectionResult{Refused: true}
	}
	return SelectionResult{}
}

func runSelectionCopy(c, baseCtx, browserCtx context.Context, activeTabID target.ID, script string) (SelectionResult, error) {
	handleID, status, err := evalSelectionInstall(c, script, false)
	if err != nil {
		return SelectionResult{}, err
	}
	if handleID != "" {
		return runCopyWithHandle(c, c, baseCtx, handleID)
	}
	if status != "crossOrigin" {
		return SelectionResult{}, nil
	}
	if res, ok := tryOOPIFCopy(c, browserCtx, activeTabID, script); ok {
		return res, nil
	}
	if res, ok := tryFrameTreeCopy(c, baseCtx, script); ok {
		return res, nil
	}
	return SelectionResult{}, nil
}

func evalSelectionInstall(c context.Context, script string, requireFocus bool) (runtime.RemoteObjectID, string, error) {
	arg := "false"
	if requireFocus {
		arg = "true"
	}
	expr := "(" + script + ").call(document," + arg + ")"
	obj, exc, err := runtime.Evaluate(expr).Do(c)
	if err != nil {
		return "", "", err
	}
	if exc != nil {
		return "", "", exc
	}
	return classifyInstallObject(obj)
}

func callSelectionInstallOn(c context.Context, docID runtime.RemoteObjectID, script string) (runtime.RemoteObjectID, string, error) {
	fn := "function(){return (" + script + ").call(this,true);}"
	obj, exc, err := runtime.CallFunctionOn(fn).WithObjectID(docID).Do(c)
	if err != nil {
		return "", "", err
	}
	if exc != nil {
		return "", "", exc
	}
	return classifyInstallObject(obj)
}

func classifyInstallObject(obj *runtime.RemoteObject) (runtime.RemoteObjectID, string, error) {
	if obj == nil {
		return "", "", nil
	}
	if obj.ObjectID != "" {
		return obj.ObjectID, "", nil
	}
	if obj.Type == runtime.TypeString && len(obj.Value) > 0 {
		var status string
		if err := json.Unmarshal(obj.Value, &status); err == nil {
			return "", status, nil
		}
	}
	return "", "", nil
}

func dispatchCopyCommand(c context.Context) error {
	if err := input.DispatchKeyEvent(input.KeyRawDown).WithCommands([]string{"Copy"}).Do(c); err != nil {
		return err
	}
	return input.DispatchKeyEvent(input.KeyUp).Do(c)
}

func finishSelectionHandle(c context.Context, handleID runtime.RemoteObjectID) (SelectionResult, error) {
	obj, exc, err := runtime.CallFunctionOn("function(){return this.finish();}").
		WithObjectID(handleID).
		WithAwaitPromise(true).
		WithReturnByValue(true).
		Do(c)
	if err != nil {
		return SelectionResult{}, err
	}
	if exc != nil {
		return SelectionResult{}, exc
	}
	if obj == nil || len(obj.Value) == 0 {
		return SelectionResult{}, nil
	}
	var p selectionPayload
	if err := json.Unmarshal(obj.Value, &p); err != nil {
		return SelectionResult{}, err
	}
	return SelectionResult(p), nil
}

func restoreSelectionHandle(c context.Context, handleID runtime.RemoteObjectID) {
	_, _, _ = runtime.CallFunctionOn("function(){this.restore();}").
		WithObjectID(handleID).
		Do(c)
}

func selectionCleanupContext(execCtx, baseCtx context.Context) (context.Context, context.CancelFunc) {
	if execCtx.Err() == nil {
		return execCtx, func() {}
	}
	if baseCtx != nil && baseCtx.Err() == nil {
		if tc := chromedp.FromContext(baseCtx); tc != nil && tc.Target != nil {
			c, cancel := context.WithTimeout(baseCtx, selectionCleanupTimeout)
			return cdp.WithExecutor(c, tc.Target), cancel
		}
	}
	return execCtx, func() {}
}

func runCopyWithHandle(pageCtx, execCtx, cleanupBaseCtx context.Context, handleID runtime.RemoteObjectID) (SelectionResult, error) {
	finished := false
	defer func() {
		cleanCtx, cancel := selectionCleanupContext(execCtx, cleanupBaseCtx)
		defer cancel()
		if !finished {
			restoreSelectionHandle(cleanCtx, handleID)
		}
		_ = runtime.ReleaseObject(handleID).Do(cleanCtx)
	}()

	if err := dispatchCopyCommand(pageCtx); err != nil {
		return SelectionResult{}, err
	}
	res, err := finishSelectionHandle(execCtx, handleID)
	if err != nil {
		return SelectionResult{}, err
	}
	finished = true
	return res, nil
}

// descendantIframeTargets returns the iframe target IDs in infos whose ParentID
// chain reaches activeTargetID within selectionMaxFrameDepth hops. Targets
// belonging to sibling tabs, sibling Nyala instances, non-iframe targets, or
// targets linked only by OpenerID are excluded.
func descendantIframeTargets(infos []*target.Info, activeTargetID target.ID) []target.ID {
	if activeTargetID == "" || len(infos) == 0 {
		return nil
	}
	parentOf := make(map[target.ID]target.ID, len(infos))
	for _, info := range infos {
		if info != nil && info.TargetID != "" && info.ParentID != "" {
			parentOf[info.TargetID] = info.ParentID
		}
	}
	var (
		out  []target.ID
		seen map[target.ID]struct{}
	)
	for _, info := range infos {
		if info == nil || info.Type != "iframe" || info.TargetID == "" || info.ParentID == "" {
			continue
		}
		cur := info.ParentID
		matched := false
		for range selectionMaxFrameDepth {
			if cur == activeTargetID {
				matched = true
				break
			}
			next, ok := parentOf[cur]
			if !ok || next == "" || next == cur {
				break
			}
			cur = next
		}
		if !matched {
			continue
		}
		if seen == nil {
			seen = make(map[target.ID]struct{})
		}
		if _, dup := seen[info.TargetID]; dup {
			continue
		}
		seen[info.TargetID] = struct{}{}
		out = append(out, info.TargetID)
		if len(out) >= selectionMaxSubframes {
			break
		}
	}
	return out
}

func tryOOPIFCopy(pageCtx, browserCtx context.Context, activeTabID target.ID, script string) (SelectionResult, bool) {
	if browserCtx == nil || browserCtx.Err() != nil || activeTabID == "" {
		return SelectionResult{}, false
	}
	bc := chromedp.FromContext(browserCtx)
	if bc == nil || bc.Browser == nil {
		return SelectionResult{}, false
	}
	infos, err := target.GetTargets().Do(cdp.WithExecutor(pageCtx, bc.Browser))
	if err != nil {
		return SelectionResult{}, false
	}
	ids := descendantIframeTargets(infos, activeTabID)
	if len(ids) == 0 {
		return SelectionResult{}, false
	}
	deadline, hasDeadline := pageCtx.Deadline()
	for _, id := range ids {
		if pageCtx.Err() != nil {
			return SelectionResult{}, false
		}
		if res, ok := copyFromOOPIF(pageCtx, browserCtx, id, script, deadline, hasDeadline); ok {
			return res, true
		}
	}
	return SelectionResult{}, false
}

func copyFromOOPIF(pageCtx, browserCtx context.Context, id target.ID, script string, deadline time.Time, hasDeadline bool) (SelectionResult, bool) {
	fCtx, fCancel := chromedp.NewContext(browserCtx, chromedp.WithTargetID(id))
	defer detachFrameTarget(browserCtx, fCtx, fCancel)

	opCtx := fCtx
	if hasDeadline {
		var opCancel context.CancelFunc
		opCtx, opCancel = context.WithDeadline(fCtx, deadline)
		defer opCancel()
	}

	var (
		res     SelectionResult
		handled bool
	)
	_ = chromedp.Run(opCtx, chromedp.ActionFunc(func(fc context.Context) error {
		handleID, _, err := evalSelectionInstall(fc, script, true)
		if err != nil || handleID == "" {
			return err
		}
		handled = true
		out, err := runCopyWithHandle(pageCtx, fc, fCtx, handleID)
		if err != nil {
			return err
		}
		res = out
		return nil
	}))
	return res, handled
}

// detachFrameTarget detaches the temporary CDP session for an OOPIF without
// closing the iframe target or parent page. Clearing tc.Target before fCancel
// prevents chromedp's cancellation goroutine from calling Target.closeTarget.
func detachFrameTarget(browserCtx, fCtx context.Context, fCancel context.CancelFunc) {
	if fCtx != nil && fCtx.Err() == nil {
		if tc := chromedp.FromContext(fCtx); tc != nil && tc.Target != nil {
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
	if fCancel != nil {
		fCancel()
	}
}

func collectChildFrameIDs(tree *page.FrameTree) []cdp.FrameID {
	if tree == nil || len(tree.ChildFrames) == 0 {
		return nil
	}
	var out []cdp.FrameID
	var walk func(children []*page.FrameTree, depth int)
	walk = func(children []*page.FrameTree, depth int) {
		if depth > selectionMaxFrameDepth || len(out) >= selectionMaxSubframes {
			return
		}
		for _, child := range children {
			if len(out) >= selectionMaxSubframes {
				return
			}
			if child == nil || child.Frame == nil {
				continue
			}
			out = append(out, child.Frame.ID)
			if len(child.ChildFrames) > 0 {
				walk(child.ChildFrames, depth+1)
			}
		}
	}
	walk(tree.ChildFrames, 1)
	return out
}

func tryFrameTreeCopy(c, baseCtx context.Context, script string) (SelectionResult, bool) {
	tree, err := page.GetFrameTree().Do(c)
	if err != nil || tree == nil {
		return SelectionResult{}, false
	}
	for _, frameID := range collectChildFrameIDs(tree) {
		if c.Err() != nil {
			return SelectionResult{}, false
		}
		res, ok := copyFromChildFrame(c, baseCtx, frameID, script)
		if ok {
			return res, true
		}
	}
	return SelectionResult{}, false
}

func copyFromChildFrame(c, baseCtx context.Context, frameID cdp.FrameID, script string) (SelectionResult, bool) {
	backendNodeID, _, err := dom.GetFrameOwner(frameID).Do(c)
	if err != nil || backendNodeID == 0 {
		return SelectionResult{}, false
	}
	node, err := dom.DescribeNode().WithBackendNodeID(backendNodeID).WithDepth(1).Do(c)
	if err != nil || node == nil || node.ContentDocument == nil || node.ContentDocument.BackendNodeID == 0 {
		return SelectionResult{}, false
	}
	docObj, err := dom.ResolveNode().WithBackendNodeID(node.ContentDocument.BackendNodeID).Do(c)
	if err != nil || docObj == nil || docObj.ObjectID == "" {
		return SelectionResult{}, false
	}
	defer func() {
		cleanCtx, cancel := selectionCleanupContext(c, baseCtx)
		defer cancel()
		_ = runtime.ReleaseObject(docObj.ObjectID).Do(cleanCtx)
	}()

	handleID, _, err := callSelectionInstallOn(c, docObj.ObjectID, script)
	if err != nil || handleID == "" {
		return SelectionResult{}, false
	}
	res, err := runCopyWithHandle(c, c, baseCtx, handleID)
	if err != nil {
		return SelectionResult{}, true
	}
	return res, true
}
