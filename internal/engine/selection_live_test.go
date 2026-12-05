//go:build live

package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// clickCells sends count whole clicks at one cell through the normal SendMouse
// seam, so Chromium's own click-count handling sees a double or triple click: the
// press chain needs the same button on the same cell inside clickChainWindow, and
// each dispatch is synchronous, so the pairs arrive in order well inside it.
func clickCells(e *ChromiumEngine, count, col, row int) {
	for range count {
		e.SendMouse(MouseEvent{Action: MouseActionPress, Col: col, Row: row})
		e.SendMouse(MouseEvent{Action: MouseActionRelease, Col: col, Row: row})
	}
}

// waitForEngineSelection polls the engine's selection read until want accepts it,
// so an assertion tolerates the renderer completing the selection just after the
// gesture dispatch returns. It returns the last text read, so a failure reports
// what the page really held.
func waitForEngineSelection(t *testing.T, e *ChromiumEngine, want func(string) bool) (got string, ok bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		res := e.Selection()
		got = res.Text
		if want(got) {
			return got, true
		}
		if time.Now().After(deadline) {
			return got, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestLiveSelectionFromDrag proves the copy read returns what a drag selected:
// the words the pointer crossed, read back through the same seam the clipboard
// write consumes.
func TestLiveSelectionFromDrag(t *testing.T) {
	e, _ := liveEngineOn(t, liveDragPage)

	dragCells(e, MouseButtonLeft, 0,
		[2]int{0, 6}, [2]int{8, 6}, [2]int{20, 6}, [2]int{34, 6}, [2]int{34, 6})

	got, ok := waitForEngineSelection(t, e, func(s string) bool { return strings.Contains(s, "delta") })
	if !ok {
		t.Fatalf("selection read = %q after a text drag, want the dragged words", got)
	}
	// The press lands at the centre of column 0, inside the first character, so
	// the caret can snap past it: assert the words the drag crossed.
	for _, word := range []string{"bravo", "charlie", "delta"} {
		if !strings.Contains(got, word) {
			t.Fatalf("selection read = %q, want it to carry the dragged word %q", got, word)
		}
	}
}

// TestLiveSelectionFromDoubleClick proves a double click selects the word under
// the pointer and the copy read returns that word alone. The word select comes
// from Chromium's own click-count handling on the existing dispatch, so this pins
// the count reaching the browser as much as the read.
func TestLiveSelectionFromDoubleClick(t *testing.T) {
	e, _ := liveEngineOn(t, liveDragPage)

	// Column 8 of row 6 sits inside "bravo", the second word of the paragraph.
	clickCells(e, 2, 8, 6)

	got, ok := waitForEngineSelection(t, e, func(s string) bool { return strings.TrimSpace(s) != "" })
	if !ok {
		t.Fatalf("selection read = %q after a double click, want the word under the pointer", got)
	}
	if strings.TrimSpace(got) != "bravo" {
		t.Fatalf("selection read = %q after a double click, want the single word %q", got, "bravo")
	}
}

// TestLiveSelectionFromTripleClick proves a triple click extends the selection to
// the whole line the double click's word sits on, so the copy read returns the
// line rather than the word.
func TestLiveSelectionFromTripleClick(t *testing.T) {
	e, _ := liveEngineOn(t, liveDragPage)

	clickCells(e, 3, 8, 6)

	got, ok := waitForEngineSelection(t, e, func(s string) bool { return strings.Contains(s, "alpha") })
	if !ok {
		t.Fatalf("selection read = %q after a triple click, want the whole line", got)
	}
	for _, word := range []string{"alpha", "bravo", "charlie"} {
		if !strings.Contains(got, word) {
			t.Fatalf("selection read = %q after a triple click, want it to carry %q", got, word)
		}
	}
	if len(strings.TrimSpace(got)) <= len("bravo") {
		t.Fatalf("selection read = %q, want more than the double click's single word", got)
	}
}

// TestLiveSelectionEmptyWithNoSelection proves a copy on a page with nothing
// selected has nothing to write: the read reports an empty result, which is the
// signal the viewer treats as no clipboard write at all.
func TestLiveSelectionEmptyWithNoSelection(t *testing.T) {
	e, _ := liveEngineOn(t, liveDragPage)

	if res := e.Selection(); res != (SelectionResult{}) {
		t.Fatalf("selection read = %+v on a page with no selection, want empty result", res)
	}

	// A plain click places a caret and selects nothing, so it still has nothing to
	// copy: a collapsed selection must not read as text.
	clickCells(e, 1, 8, 6)

	if res := e.Selection(); res != (SelectionResult{}) {
		t.Fatalf("selection read = %+v after a plain click, want empty result", res)
	}
}

// TestLiveSingleClickLeavesSelectionCollapsed proves one click places a caret
// and selects nothing: the click chain reports count 1, so Chromium runs no word
// select. A press that reported a chained count would select the word under the
// pointer on a single click, and the word would stay highlighted as the reader
// worked. It clicks a second time well after the chain window to prove a lone
// click never chains onto an earlier one.
func TestLiveSingleClickLeavesSelectionCollapsed(t *testing.T) {
	e, ctx := liveEngineOn(t, liveDragPage)

	for _, cell := range [][2]int{{8, 6}, {20, 6}} {
		clickCells(e, 1, cell[0], cell[1])
		if !selectionCollapsed(t, ctx) {
			t.Fatalf("single click at cell %v selected %q, want a collapsed caret",
				cell, evalString(t, ctx, "String(window.getSelection().toString())"))
		}
		if res := e.Selection(); res != (SelectionResult{}) {
			t.Fatalf("selection read = %+v after a single click, want nothing to copy", res)
		}
		// Past clickChainWindow, so the next click starts its own chain.
		time.Sleep(clickChainWindow + 100*time.Millisecond)
	}
}

// TestLiveSelectionReadsTextControl proves a selection inside a focused text
// control is copyable. A control keeps its selection in an inner editor the
// document selection cannot see, so without the control branch a user selecting
// in a form field would copy nothing.
func TestLiveSelectionReadsTextControl(t *testing.T) {
	e, ctx := liveEngineOn(t, liveFindPage)

	evalVoid(t, ctx, "var q=document.getElementById('q');q.value='alpha bravo';q.focus();q.setSelectionRange(6,11)")

	got, ok := waitForEngineSelection(t, e, func(s string) bool { return s != "" })
	if !ok {
		t.Fatalf("selection read = %q for a text-control selection, want the selected characters", got)
	}
	if got != "bravo" {
		t.Fatalf("selection read = %q, want the control's selected text %q", got, "bravo")
	}
}

// TestLiveSelectionRefusesOversizedSelection proves the read refuses a selection
// past the copy bound at the source: nothing crosses the CDP wire and the
// clipboard is left untouched rather than taking a truncated fragment the user
// discovers later. The refusal is reported beside the empty text, so the bar can
// say why nothing was copied instead of looking like a completed copy.
func TestLiveSelectionRefusesOversizedSelection(t *testing.T) {
	e, ctx := liveEngineOn(t, liveDragPage)

	evalVoid(t, ctx, "var big=document.createElement('p');"+
		"big.textContent='x'.repeat("+strconv.Itoa(selectionMaxBytes+1)+");"+
		"document.body.appendChild(big);"+
		"window.getSelection().selectAllChildren(big)")

	// The page really holds the selection; only the read refuses it.
	if got := evalString(t, ctx, "String(window.getSelection().toString().length)"); got != strconv.Itoa(selectionMaxBytes+1) {
		t.Fatalf("page selection length = %q, want %d characters selected", got, selectionMaxBytes+1)
	}
	res := e.Selection()
	if res.Text != "" {
		t.Fatalf("selection read returned %d bytes for an oversized selection, want the empty string", len(res.Text))
	}
	if !res.Over || res.Refused {
		t.Fatalf("selection read = %+v for an oversized selection, want Over=true and Refused=false", res)
	}
}

// TestLiveSelectionCopyCustomEditors verifies Selection() across custom web
// editor patterns (clipboardData.setData with stopImmediatePropagation, hidden
// textarea copy-on-event, navigator.clipboard.writeText and write with
// ClipboardItem), open Shadow DOM controls, explicit page copy refusal,
// zero-global hygiene, and host-clipboard write blocking.
func TestLiveSelectionCopyCustomEditors(t *testing.T) {
	const pageHTML = `<!doctype html><html><head><title>custom-editors</title></head><body>
<div id="virtual" tabindex="0">virtual editor</div>
<div id="cm5" tabindex="0">cm5 editor</div>
<textarea id="cm5-hidden" style="position:fixed;left:-9999px;top:0;width:1px;height:1px"></textarea>
<div id="async-text" tabindex="0">async writeText editor</div>
<div id="async-item" tabindex="0">async write ClipboardItem editor</div>
<div id="refuse" tabindex="0">copy blocked editor</div>
<div id="early-capture" tabindex="0">early capture editor</div>
<input id="sentinel" value="SENTINEL">
<div id="stop-prop" tabindex="0">stop-prop-payload</div>
<input id="paste-probe">
<div id="shadow-host"></div>
<script>
window.nativeClipboardCalls = 0;
if (navigator.clipboard && Clipboard && Clipboard.prototype) {
	const origWriteText = Clipboard.prototype.writeText;
	const origWrite = Clipboard.prototype.write;
	Clipboard.prototype.writeText = function() { window.nativeClipboardCalls++; return origWriteText.apply(this, arguments); };
	Clipboard.prototype.write = function() { window.nativeClipboardCalls++; return origWrite.apply(this, arguments); };
}

document.getElementById('virtual').addEventListener('copy', function(e) {
	e.clipboardData.setData('text/plain', 'virtual-selection-payload');
	e.preventDefault();
	e.stopImmediatePropagation();
});

document.getElementById('cm5').addEventListener('copy', function() {
	var ta = document.getElementById('cm5-hidden');
	ta.value = 'hidden-textarea-payload';
	ta.focus();
	ta.select();
	setTimeout(function() { ta.value = ''; }, 0);
});

document.getElementById('async-text').addEventListener('copy', function(e) {
	e.preventDefault();
	navigator.clipboard.writeText('async-writetext-payload');
});

document.getElementById('async-item').addEventListener('copy', function(e) {
	e.preventDefault();
	var item = new ClipboardItem({
		'text/plain': new Blob(['async-clipboarditem-payload'], { type: 'text/plain' })
	});
	navigator.clipboard.write([item]);
});

document.getElementById('refuse').addEventListener('copy', function(e) {
	e.preventDefault();
});

window.addEventListener('copy', function(e) {
	if (document.activeElement && document.activeElement.id === 'early-capture') {
		e.clipboardData.setData('text/plain', 'early-capture-payload');
		e.preventDefault();
	}
}, true);

window.stopPropDefaultPrevented = null;
document.getElementById('stop-prop').addEventListener('copy', function(e) {
	window.stopPropDefaultPrevented = e.defaultPrevented;
	e.stopPropagation();
});

var sr = document.getElementById('shadow-host').attachShadow({ mode: 'open' });
var sInput = document.createElement('input');
sInput.id = 'shadow-input';
sInput.value = 'alpha shadow-selected omega';
sr.appendChild(sInput);
window.__selectShadow = function() {
	sInput.focus();
	sInput.setSelectionRange(6, 21);
};
</script></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, pageHTML)
	}))
	t.Cleanup(srv.Close)

	e, ctx := liveEngineOn(t, srv.URL)

	beforeWinKeys := evalString(t, ctx, "JSON.stringify(Object.getOwnPropertyNames(window).sort())")
	beforeDocKeys := evalString(t, ctx, "JSON.stringify(Object.getOwnPropertyNames(document).sort())")

	t.Run("virtual clipboardData with stopImmediatePropagation", func(t *testing.T) {
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); document.getElementById('virtual').focus()")
		if res := e.Selection(); res != (SelectionResult{Text: "virtual-selection-payload"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "virtual-selection-payload")
		}
	})

	t.Run("hidden textarea copy-on-event", func(t *testing.T) {
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); document.getElementById('cm5').focus()")
		if res := e.Selection(); res != (SelectionResult{Text: "hidden-textarea-payload"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "hidden-textarea-payload")
		}
	})

	t.Run("async navigator.clipboard.writeText", func(t *testing.T) {
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); document.getElementById('async-text').focus()")
		if res := e.Selection(); res != (SelectionResult{Text: "async-writetext-payload"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "async-writetext-payload")
		}
	})

	t.Run("async navigator.clipboard.write ClipboardItem", func(t *testing.T) {
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); document.getElementById('async-item').focus()")
		if res := e.Selection(); res != (SelectionResult{Text: "async-clipboarditem-payload"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "async-clipboarditem-payload")
		}
	})

	t.Run("open shadow DOM focused control", func(t *testing.T) {
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); window.__selectShadow()")
		if res := e.Selection(); res != (SelectionResult{Text: "shadow-selected"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "shadow-selected")
		}
	})

	t.Run("editor copy refusal", func(t *testing.T) {
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); document.getElementById('refuse').focus()")
		if res := e.Selection(); res != (SelectionResult{Refused: true}) {
			t.Fatalf("Selection() = %+v, want Refused=true", res)
		}
	})

	t.Run("stopPropagation without preventDefault leaves host clipboard untouched", func(t *testing.T) {
		evalVoid(t, ctx, "(() => { const s=document.getElementById('sentinel'); s.focus(); s.select(); })()")
		if err := chromedp.Run(ctx, chromedp.ActionFunc(dispatchCopyCommand)); err != nil {
			t.Fatalf("seed sentinel clipboard: %v", err)
		}
		evalVoid(t, ctx, "(() => { const el=document.getElementById('stop-prop'); el.focus(); window.getSelection().selectAllChildren(el); })()")
		if res := e.Selection(); res != (SelectionResult{Text: "stop-prop-payload"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "stop-prop-payload")
		}
		if got := evalString(t, ctx, "String(window.stopPropDefaultPrevented)"); got != "false" {
			t.Fatalf("copy listener observed e.defaultPrevented = %s, want false", got)
		}
		evalVoid(t, ctx, "(() => { const p=document.getElementById('paste-probe'); p.value=''; p.focus(); })()")
		if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
			if err := input.DispatchKeyEvent(input.KeyRawDown).WithCommands([]string{"Paste"}).Do(c); err != nil {
				return err
			}
			return input.DispatchKeyEvent(input.KeyUp).Do(c)
		})); err != nil {
			t.Fatalf("paste sentinel clipboard: %v", err)
		}
		if got := evalString(t, ctx, "document.getElementById('paste-probe').value"); got != "SENTINEL" {
			t.Fatalf("host clipboard after stopPropagation copy = %q, want %q", got, "SENTINEL")
		}
	})

	t.Run("earlier window capture listener setData", func(t *testing.T) {
		evalVoid(t, ctx, "(() => { const s=document.getElementById('sentinel'); s.focus(); s.select(); })()")
		if err := chromedp.Run(ctx, chromedp.ActionFunc(dispatchCopyCommand)); err != nil {
			t.Fatalf("seed sentinel clipboard: %v", err)
		}
		evalVoid(t, ctx, "window.getSelection().removeAllRanges(); document.getElementById('early-capture').focus()")
		if res := e.Selection(); res != (SelectionResult{Text: "early-capture-payload"}) {
			t.Fatalf("Selection() = %+v, want Text=%q", res, "early-capture-payload")
		}
		evalVoid(t, ctx, "(() => { const p=document.getElementById('paste-probe'); p.value=''; p.focus(); })()")
		if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
			if err := input.DispatchKeyEvent(input.KeyRawDown).WithCommands([]string{"Paste"}).Do(c); err != nil {
				return err
			}
			return input.DispatchKeyEvent(input.KeyUp).Do(c)
		})); err != nil {
			t.Fatalf("paste sentinel clipboard: %v", err)
		}
		if got := evalString(t, ctx, "document.getElementById('paste-probe').value"); got != "SENTINEL" {
			t.Fatalf("host clipboard after earlier window capture copy = %q, want %q", got, "SENTINEL")
		}
	})

	t.Run("zero globals and host clipboard untouched", func(t *testing.T) {
		if got := evalString(t, ctx, "String(window.nativeClipboardCalls)"); got != "0" {
			t.Fatalf("native Clipboard.prototype calls = %s, want 0 (host clipboard writes must be blocked)", got)
		}
		if got := evalString(t, ctx, "String(Object.getOwnPropertyDescriptor(navigator.clipboard, 'writeText') === undefined && Object.getOwnPropertyDescriptor(navigator.clipboard, 'write') === undefined)"); got != "true" {
			t.Fatalf("navigator.clipboard own-property overrides leaked after Selection(): %s", got)
		}
		afterWinKeys := evalString(t, ctx, "JSON.stringify(Object.getOwnPropertyNames(window).sort())")
		if afterWinKeys != beforeWinKeys {
			t.Fatalf("window globals changed across Selection(): before=%s after=%s", beforeWinKeys, afterWinKeys)
		}
		afterDocKeys := evalString(t, ctx, "JSON.stringify(Object.getOwnPropertyNames(document).sort())")
		if afterDocKeys != beforeDocKeys {
			t.Fatalf("document own properties changed across Selection(): before=%s after=%s", beforeDocKeys, afterDocKeys)
		}
	})
}

// TestLiveSelectionCopySubframes verifies Selection() in a same-origin iframe,
// a cross-origin same-site iframe, and a cross-site OOPIF, and proves the main
// tab stays alive and responsive after OOPIF detach.
func TestLiveSelectionCopySubframes(t *testing.T) {
	childHTML := func(payload string) string {
		return `<!doctype html><html><body style="margin:0">` +
			`<div id="ed" tabindex="0" style="width:100vw;height:100vh">` + payload + `</div>` +
			`<script>` +
			`var ed=document.getElementById('ed');` +
			`ed.addEventListener('focus',function(){window.parent.postMessage('focused','*');});` +
			`ed.addEventListener('blur',function(){window.parent.postMessage('blurred','*');});` +
			`ed.addEventListener('copy',function(e){e.clipboardData.setData('text/plain','` + payload + `');e.preventDefault();});` +
			`window.addEventListener('load',function(){window.parent.postMessage('ready','*');});` +
			`</script></body></html>`
	}

	childServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		payload := r.URL.Query().Get("payload")
		if payload == "" {
			payload = "child-default"
		}
		_, _ = fmt.Fprint(w, childHTML(payload))
	}))
	t.Cleanup(childServer.Close)

	hostHTML := func(frameSrc string) string {
		return `<!doctype html><html><head><title>frame-host</title></head><body style="margin:0">` +
			`<iframe id="f" src="` + frameSrc + `" style="position:fixed;left:0;top:0;width:400px;height:200px;border:0"></iframe>` +
			`<input id="host-input" value="main-tab-alive" style="position:fixed;left:0;top:240px;width:200px">` +
			`<script>` +
			`window.frameReady=''; window.frameFocused='';` +
			`window.addEventListener('message',function(ev){` +
			`if(ev.data==='ready')window.frameReady='yes';` +
			`if(ev.data==='focused')window.frameFocused='yes';` +
			`if(ev.data==='blurred')window.frameFocused='no';` +
			`});` +
			`</script></body></html>`
	}

	t.Run("same-origin iframe", func(t *testing.T) {
		e, ctx := liveEngineOn(t, "data:text/html,"+
			"<html><body style='margin:0'>"+
			"<iframe id='f' srcdoc=\"<body><div id='ed' tabindex='0'>editor</div><script>"+
			"document.getElementById('ed').addEventListener('copy',function(e){e.clipboardData.setData('text/plain','same-origin-iframe-payload');e.preventDefault();});"+
			"</script></body>\" style='width:300px;height:120px'></iframe></body></html>")

		evalVoid(t, ctx, "document.getElementById('f').contentDocument.getElementById('ed').focus()")
		if res := e.Selection(); res != (SelectionResult{Text: "same-origin-iframe-payload"}) {
			t.Fatalf("Selection() in same-origin iframe = %+v, want Text=%q", res, "same-origin-iframe-payload")
		}
	})

	runCrossOriginFrame := func(t *testing.T, childURL, want string) {
		t.Helper()
		hostServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, hostHTML(childURL))
		}))
		t.Cleanup(hostServer.Close)

		e, ctx := liveEngineOn(t, hostServer.URL)
		if got, ok := waitForString(t, ctx, "window.frameReady", "yes"); !ok {
			t.Fatalf("child frame never signalled ready (got %q)", got)
		}
		if got, ok := waitForString(t, ctx, "document.readyState", "complete"); !ok {
			t.Fatalf("host document never reached complete (got %q)", got)
		}

		// Headless Chromium can briefly blur an OOPIF right after initial launch
		// while browser UI settles, so retry focus once if a blur races the click.
		var res SelectionResult
		deadline := time.Now().Add(5 * time.Second)
		for {
			clickCells(e, 1, 10, 4)
			if _, ok := waitForString(t, ctx, "window.frameFocused", "yes"); ok {
				res = e.Selection()
				if res.Text == want {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("Selection() in cross-origin frame (%s) = %+v, want Text=%q", childURL, res, want)
			}
			time.Sleep(50 * time.Millisecond)
		}

		// Verify the parent tab stayed alive and responsive after frame handling/detach.
		if title := evalString(t, ctx, "document.title"); title != "frame-host" {
			t.Fatalf("parent document.title after frame copy = %q, want %q", title, "frame-host")
		}
		evalVoid(t, ctx, "var hi=document.getElementById('host-input');hi.focus();hi.setSelectionRange(0,hi.value.length)")
		if res := e.Selection(); res != (SelectionResult{Text: "main-tab-alive"}) {
			t.Fatalf("Selection() on parent tab after cross-origin frame copy = %+v, want Text=%q", res, "main-tab-alive")
		}
	}

	t.Run("cross-origin same-site iframe", func(t *testing.T) {
		// hostServer and childServer both bind 127.0.0.1 on distinct ports (cross-origin, same-site).
		runCrossOriginFrame(t, childServer.URL+"/?payload=cross-origin-same-site-payload", "cross-origin-same-site-payload")
	})

	t.Run("cross-site OOPIF", func(t *testing.T) {
		// hostServer binds 127.0.0.1 while childURL uses localhost (distinct site -> OOPIF).
		localhostURL := strings.Replace(childServer.URL, "127.0.0.1", "localhost", 1) + "/?payload=cross-site-oopif-payload"
		runCrossOriginFrame(t, localhostURL, "cross-site-oopif-payload")
	})
}

// TestLiveSelectionRefusesOversizedCustomEditor proves the 74,994-byte cap is
// enforced for custom editors (clipboardData.setData, navigator.clipboard.write
// Blob size check, and Go UTF-8 byte length re-check for multi-byte text).
func TestLiveSelectionRefusesOversizedCustomEditor(t *testing.T) {
	pageHTML := fmt.Sprintf(`<!doctype html><html><body>
<div id="over-setdata" tabindex="0">over setData</div>
<div id="over-blob" tabindex="0">over blob</div>
<div id="over-utf8" tabindex="0">over utf8</div>
<script>
document.getElementById('over-setdata').addEventListener('copy', function(e) {
	e.clipboardData.setData('text/plain', 'a'.repeat(%d));
	e.preventDefault();
});
document.getElementById('over-blob').addEventListener('copy', function(e) {
	e.preventDefault();
	var item = new ClipboardItem({
		'text/plain': new Blob(['b'.repeat(%d)], { type: 'text/plain' })
	});
	navigator.clipboard.write([item]);
});
document.getElementById('over-utf8').addEventListener('copy', function(e) {
	// 30,000 three-byte UTF-8 characters pass the UTF-16 length check (30,000 <= 74,994)
	// but exceed 74,994 UTF-8 bytes (90,000 bytes), catching Go byte-bound regressions.
	e.clipboardData.setData('text/plain', '\u20ac'.repeat(30000));
	e.preventDefault();
});
</script></body></html>`, selectionMaxBytes+1, selectionMaxBytes+1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, pageHTML)
	}))
	t.Cleanup(srv.Close)

	e, ctx := liveEngineOn(t, srv.URL)

	for _, id := range []string{"over-setdata", "over-blob", "over-utf8"} {
		t.Run(id, func(t *testing.T) {
			evalVoid(t, ctx, "document.getElementById('"+id+"').focus()")
			res := e.Selection()
			if res.Text != "" || !res.Over || res.Refused {
				t.Fatalf("Selection() for %s = %+v, want {Text:\"\", Over:true, Refused:false}", id, res)
			}
		})
	}
}
