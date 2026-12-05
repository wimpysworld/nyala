//go:build live

package engine

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
)

func frameRunsText(runs []render.GlyphRun) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
		b.WriteByte(' ')
	}
	return b.String()
}

func waitForTabState(t *testing.T, e *ChromiumEngine, timeout time.Duration, pred func(TabState) bool, desc string) TabState {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	events := e.TabEvents()
	for {
		st := e.TabState()
		if pred(st) {
			return st
		}
		select {
		case <-events:
		case <-time.After(25 * time.Millisecond):
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s: last TabState=%+v", desc, e.TabState())
		}
	}
}

func waitForFrameCondition(t *testing.T, e *ChromiumEngine, pred func(render.Frame) bool, desc string) render.Frame {
	t.Helper()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	var lastText string
	for {
		select {
		case f, ok := <-e.Frames():
			if !ok {
				t.Fatalf("frames closed while waiting for %s (streamErr=%v, lastText=%q)", desc, e.StreamError(), lastText)
			}
			lastText = frameRunsText(f.Text)
			if pred(f) {
				return f
			}
			if f.Release != nil {
				f.Release()
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s (lastText=%q)", desc, lastText)
		}
	}
}

func waitForFramesClosed(t *testing.T, e *ChromiumEngine, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case f, ok := <-e.Frames():
			if !ok {
				return
			}
			if f.Release != nil {
				f.Release()
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for Frames() channel to close")
		}
	}
}

// TestLiveWindowOpenPopupLifecycle verifies that window.open auto-focuses the
// popup, preserves window.opener for postMessage, returns cleanly to the
// opener when window.close() fires Target.targetDestroyed, and enables CDP
// lifecycle events so a slow-loading adopted popup still delivers AfterFCP
// frames and its Block text overlay.
func TestLiveWindowOpenPopupLifecycle(t *testing.T) {
	if _, err := resolveExecutable(""); err != nil {
		t.Skipf("no Chromium for the live test: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/opener", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>OPENER_PAGE</title></head>
<body style="margin:0;background:white;color:black">
<button id="open" style="display:block;width:300px;height:80px;font-size:20px" onclick="window.open('/popup', '_blank')">OPEN_POPUP_BTN</button>
<button id="openslow" style="display:block;width:300px;height:80px;font-size:20px" onclick="window.open('/slow-popup', '_blank')">OPEN_SLOW_POPUP_BTN</button>
<p id="status">OPENER_WAITING_TOKEN</p>
<script>
window.addEventListener('message', function(ev) {
  document.getElementById('status').textContent = 'OPENER_GOT_' + ev.data;
});
</script>
</body></html>`)
	})
	mux.HandleFunc("/popup", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>POPUP_PAGE</title></head>
<body style="margin:0;background:white;color:black">
<button id="closebtn" style="display:block;width:300px;height:80px;font-size:20px" onclick="if (window.opener) { window.opener.postMessage('HANDSHAKE_OK', '*'); } window.close();">FINISH_POPUP_BTN</button>
<p>POPUP_VISIBLE_TOKEN</p>
</body></html>`)
	})
	mux.HandleFunc("/slow-popup", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>SLOW_POPUP_PAGE</title></head>`)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(250 * time.Millisecond)
		_, _ = fmt.Fprint(w, `<body style="margin:0;background:white;color:black">
<p>SLOW_POPUP_VISIBLE_TOKEN</p>
</body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e := New("")
	e.SetBackend(render.BackendBlock)
	e.SetCellPx(8, 16)
	e.Resize(80, 24)
	if err := e.Navigate(srv.URL + "/opener"); err != nil {
		t.Fatalf("Navigate opener: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })

	f := waitForFrameCondition(t, e, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "OPENER_WAITING_TOKEN")
	}, "opener initial text")
	if f.Release != nil {
		f.Release()
	}

	// Click the full-width top-left button in the opener to trigger window.open.
	e.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 1})
	e.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 1})

	st := waitForTabState(t, e, 10*time.Second, func(s TabState) bool {
		return s.Count == 2 && s.Active == 1
	}, "popup auto-focused as active tab 1")
	if !strings.Contains(st.Tabs[1].URL, "/popup") && !strings.Contains(e.CurrentURL(), "/popup") {
		waitForTabState(t, e, 5*time.Second, func(s TabState) bool {
			return s.Count == 2 && strings.Contains(s.Tabs[1].URL, "/popup")
		}, "popup URL commit")
	}

	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return strings.Contains(txt, "POPUP_VISIBLE_TOKEN") && !strings.Contains(txt, "OPENER_WAITING_TOKEN")
	}, "popup text rendered without opener text")
	if f.Release != nil {
		f.Release()
	}

	// Click the popup button to postMessage to window.opener and call window.close().
	e.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 1})
	e.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 1})

	waitForTabState(t, e, 10*time.Second, func(s TabState) bool {
		return s.Count == 1 && s.Active == 0
	}, "return focus to opener after window.close()")

	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return strings.Contains(txt, "OPENER_GOT_HANDSHAKE_OK") && !strings.Contains(txt, "POPUP_VISIBLE_TOKEN")
	}, "opener updated with postMessage payload")
	if f.Release != nil {
		f.Release()
	}

	// Click the second button (rows 5..9) to open a slow-loading popup whose
	// headers commit immediately while the body streams 250ms later, keeping
	// document.readyState == "loading" at target attach time.
	e.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 6})
	e.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 6})

	st = waitForTabState(t, e, 10*time.Second, func(s TabState) bool {
		return s.Count == 2 && s.Active == 1
	}, "slow popup auto-focused as active tab 1")
	if !strings.Contains(st.Tabs[1].URL, "/slow-popup") && !strings.Contains(e.CurrentURL(), "/slow-popup") {
		waitForTabState(t, e, 5*time.Second, func(s TabState) bool {
			return s.Count == 2 && strings.Contains(s.Tabs[1].URL, "/slow-popup")
		}, "slow popup URL commit")
	}

	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return f.AfterFCP &&
			strings.Contains(txt, "SLOW_POPUP_VISIBLE_TOKEN") &&
			!strings.Contains(txt, "OPENER_GOT_HANDSHAKE_OK")
	}, "slow popup AfterFCP frame and Block text overlay")
	if f.Release != nil {
		f.Release()
	}
}

// TestLiveTabSwitchIsolation verifies that switching between two tabs on a
// real Chromium engine isolates frame pixels, Block GlyphRun overlays, and
// FindState per tab, and that closing tab 0 in private mode keeps tab 1 alive.
func TestLiveTabSwitchIsolation(t *testing.T) {
	if _, err := resolveExecutable(""); err != nil {
		t.Skipf("no Chromium for the live test: %v", err)
	}

	redRGB := [3]int{220, 20, 20}
	blueRGB := [3]int{20, 40, 220}

	mux := http.NewServeMux()
	mux.HandleFunc("/red", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>RED_TAB</title></head>
<body style="margin:0;width:100vw;height:100vh;background:rgb(220,20,20);color:white">
<p>ALPHA_ONLY_TOKEN</p><p>redmatch redmatch</p>
</body></html>`)
	})
	mux.HandleFunc("/blue", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>BLUE_TAB</title></head>
<body style="margin:0;width:100vw;height:100vh;background:rgb(20,40,220);color:white">
<p>BETA_ONLY_TOKEN</p><p>bluematch bluematch bluematch</p>
</body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e := New("")
	e.SetBackend(render.BackendBlock)
	e.SetCellPx(8, 16)
	e.Resize(80, 24)
	if err := e.Navigate(srv.URL + "/red"); err != nil {
		t.Fatalf("Navigate /red: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })

	f := waitForFrameCondition(t, e, func(f render.Frame) bool {
		return countColour(f.Img, redRGB) > 5000 && strings.Contains(frameRunsText(f.Text), "ALPHA_ONLY_TOKEN")
	}, "red tab pixels and text")
	if f.Release != nil {
		f.Release()
	}

	e.Find("redmatch")
	if got := e.FindState(); got.Query != "redmatch" || got.Total != 2 || got.Current != 1 {
		t.Fatalf("tab 0 FindState = %+v, want redmatch 1/2", got)
	}

	if err := e.NewTab(srv.URL + "/blue"); err != nil {
		t.Fatalf("NewTab /blue: %v", err)
	}
	if st := e.TabState(); st.Count != 2 || st.Active != 1 {
		t.Fatalf("TabState after NewTab = %+v, want Count=2 Active=1", st)
	}
	if got := e.FindState(); got != (FindState{}) {
		t.Fatalf("tab 1 FindState leaked from tab 0: got %+v, want empty", got)
	}

	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return countColour(f.Img, blueRGB) > 5000 &&
			countColour(f.Img, redRGB) == 0 &&
			strings.Contains(txt, "BETA_ONLY_TOKEN") &&
			!strings.Contains(txt, "ALPHA_ONLY_TOKEN")
	}, "blue tab isolated pixels and text")
	if f.Release != nil {
		f.Release()
	}

	e.Find("bluematch")
	if got := e.FindState(); got.Query != "bluematch" || got.Total != 3 || got.Current != 1 {
		t.Fatalf("tab 1 FindState = %+v, want bluematch 1/3", got)
	}

	// Switch back to tab 0 and confirm red pixels, red text, and tab 0 FindState return cleanly.
	if err := e.SwitchTab(-1); err != nil {
		t.Fatalf("SwitchTab(-1): %v", err)
	}
	if st := e.TabState(); st.Count != 2 || st.Active != 0 {
		t.Fatalf("TabState after SwitchTab(-1) = %+v, want Count=2 Active=0", st)
	}
	if got := e.FindState(); got.Query != "redmatch" || got.Total != 2 || got.Current != 1 {
		t.Fatalf("tab 0 FindState after switch back = %+v, want redmatch 1/2", got)
	}

	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return countColour(f.Img, redRGB) > 5000 &&
			countColour(f.Img, blueRGB) == 0 &&
			strings.Contains(txt, "ALPHA_ONLY_TOKEN") &&
			!strings.Contains(txt, "BETA_ONLY_TOKEN")
	}, "red tab isolated pixels and text after switch back")
	if f.Release != nil {
		f.Release()
	}

	// Closing tab 0 (launchPrivate's root tab) must keep the browser and tab 1 alive.
	if err := e.CloseTab(); err != nil {
		t.Fatalf("CloseTab on private root tab 0: %v", err)
	}
	if st := e.TabState(); st.Count != 1 || st.Active != 0 {
		t.Fatalf("TabState after closing tab 0 = %+v, want Count=1 Active=0", st)
	}
	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return countColour(f.Img, blueRGB) > 5000 && strings.Contains(txt, "BETA_ONLY_TOKEN")
	}, "surviving tab 1 after private root tab 0 closed")
	if f.Release != nil {
		f.Release()
	}
}

// TestLiveConcurrentInstanceTargetIsolation verifies that two ChromiumEngine
// instances sharing one persistent profile never attach to, list, or close
// each other's tabs or popups, and that closing the final owned target of the
// last client shuts down the shared Chromium process cleanly.
func TestLiveConcurrentInstanceTargetIsolation(t *testing.T) {
	if _, err := resolveExecutable(""); err != nil {
		t.Skipf("no Chromium for the live test: %v", err)
	}

	profileDir := filepath.Join(t.TempDir(), "profile")
	t.Cleanup(func() {
		_ = exec.Command("pkill", "-9", "-f", "--user-data-dir="+profileDir).Run() //nolint:gosec,noctx // profileDir is a t.TempDir path
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		safe := html.EscapeString(r.URL.Query().Get("name"))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>%s</title></head>
<body style="margin:0;background:white;color:black">
<button style="display:block;width:300px;height:80px" onclick="window.open('/page?name=%s_POPUP', '_blank')">OPEN</button>
<p>TOKEN_%s</p>
</body></html>`, safe, safe, safe)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	startEngine := func(name string) *ChromiumEngine {
		e := New("")
		if err := e.SetProfileDir(profileDir); err != nil {
			t.Fatalf("%s SetProfileDir: %v", name, err)
		}
		e.SetBackend(render.BackendBlock)
		e.SetCellPx(8, 16)
		e.Resize(80, 24)
		if err := e.Navigate(srv.URL + "/page?name=" + name); err != nil {
			t.Fatalf("%s Navigate: %v", name, err)
		}
		t.Cleanup(func() { _ = e.Close() })
		f := waitForFrameCondition(t, e, func(f render.Frame) bool {
			return strings.Contains(frameRunsText(f.Text), "TOKEN_"+name)
		}, name+" initial frame")
		if f.Release != nil {
			f.Release()
		}
		return e
	}

	e1 := startEngine("INST1_A")
	e2 := startEngine("INST2_A")

	pid := liveReadLockPID(t, profileDir)
	if !processAlive(pid) {
		t.Fatalf("shared browser pid %d is not alive", pid)
	}

	// Open a second tab on e1 and trigger a window.open popup from it.
	if err := e1.NewTab(srv.URL + "/page?name=INST1_B"); err != nil {
		t.Fatalf("e1 NewTab: %v", err)
	}
	f := waitForFrameCondition(t, e1, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "TOKEN_INST1_B")
	}, "e1 tab 2 frame")
	if f.Release != nil {
		f.Release()
	}

	e1.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 1})
	e1.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 1})
	st1 := waitForTabState(t, e1, 10*time.Second, func(s TabState) bool {
		return s.Count == 3 && s.Active == 2
	}, "e1 adopted its popup")

	// Open a second tab on e2.
	if err := e2.NewTab(srv.URL + "/page?name=INST2_B"); err != nil {
		t.Fatalf("e2 NewTab: %v", err)
	}
	f = waitForFrameCondition(t, e2, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "TOKEN_INST2_B")
	}, "e2 tab 2 frame")
	if f.Release != nil {
		f.Release()
	}
	st2 := e2.TabState()

	if st1.Count != 3 || st2.Count != 2 {
		t.Fatalf("tab counts = (%d, %d), want (3, 2)", st1.Count, st2.Count)
	}

	// Verify target ID sets are strictly disjoint between e1 and e2.
	e1IDs := make(map[string]bool, len(st1.Tabs))
	for _, tab := range st1.Tabs {
		e1IDs[tab.ID] = true
	}
	for _, tab := range st2.Tabs {
		if e1IDs[tab.ID] {
			t.Fatalf("target %s owned by both e1 and e2", tab.ID)
		}
	}

	// Close all three of e1's tabs via CloseTab; the last one closes e1.Frames()
	// cleanly without disturbing e2 or killing the shared browser.
	for i := range 3 {
		if err := e1.CloseTab(); err != nil {
			t.Fatalf("e1 CloseTab #%d: %v", i+1, err)
		}
	}
	waitForFramesClosed(t, e1, 10*time.Second)
	if err := e1.StreamError(); err != nil {
		t.Fatalf("e1 StreamError after closing last tab = %v, want nil", err)
	}
	if err := e1.Close(); err != nil {
		t.Fatalf("e1 Close: %v", err)
	}

	if !processAlive(pid) {
		t.Fatalf("shared browser pid %d died while e2 was still active", pid)
	}
	if st2After := e2.TabState(); st2After.Count != 2 {
		t.Fatalf("e2 TabState after e1 closed = %+v, want Count=2 untouched", st2After)
	}
	if err := e2.SwitchTab(-1); err != nil {
		t.Fatalf("e2 SwitchTab(-1): %v", err)
	}
	f = waitForFrameCondition(t, e2, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "TOKEN_INST2_A")
	}, "e2 surviving tab after e1 closed")
	if f.Release != nil {
		f.Release()
	}

	// Close e2's remaining two tabs; the final CloseTab must close Frames cleanly
	// with StreamError == nil and terminate the shared Chromium process.
	for i := range 2 {
		if err := e2.CloseTab(); err != nil {
			t.Fatalf("e2 CloseTab #%d: %v", i+1, err)
		}
	}
	waitForFramesClosed(t, e2, 10*time.Second)
	if err := e2.StreamError(); err != nil {
		t.Fatalf("e2 StreamError after closing last tab = %v, want nil", err)
	}
	if err := e2.Close(); err != nil {
		t.Fatalf("e2 Close: %v", err)
	}

	liveWaitPIDGone(t, pid, 10*time.Second, "shared browser after final owned target closed")
}

// TestLiveTargetAttach verifies that a second ChromiumEngine configured with
// SetAttachTargetID attaches to an existing page target in the shared
// persistent profile without navigating, renders its already-loaded content
// with cookies and window.opener intact, fails fast on an unknown target ID,
// and exits without closing or disturbing the first instance's targets.
func TestLiveTargetAttach(t *testing.T) {
	if _, err := resolveExecutable(""); err != nil {
		t.Skipf("no Chromium for the live test: %v", err)
	}

	profileDir := filepath.Join(t.TempDir(), "profile")
	t.Cleanup(func() {
		_ = exec.Command("pkill", "-9", "-f", "--user-data-dir="+profileDir).Run() //nolint:gosec,noctx // profileDir is a t.TempDir path
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/opener", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // local HTTP httptest cookie read via document.cookie
			Name:     "nyala_session",
			Value:    "SHARED_COOKIE_OK",
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
		})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>ATTACH_OPENER</title></head>
<body style="margin:0;background:white;color:black">
<button style="display:block;width:300px;height:80px;font-size:20px" onclick="window.open('/child', '_blank')">OPEN_CHILD</button>
<p id="status">OPENER_READY_TOKEN</p>
<script>
window.addEventListener('message', function(ev) {
  document.getElementById('status').textContent = 'OPENER_GOT_' + ev.data;
});
</script>
</body></html>`)
	})
	mux.HandleFunc("/child", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>ATTACH_CHILD</title></head>
<body style="margin:0;background:white;color:black">
<button style="display:block;width:300px;height:80px;font-size:20px" onclick="if (window.opener) { window.opener.postMessage('FROM_ATTACHED', '*'); }">PING_OPENER</button>
<p>ATTACHED_CHILD_TOKEN</p>
<p id="cookie"></p>
<script>
document.getElementById('cookie').textContent = 'COOKIE_' + document.cookie;
</script>
</body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e1 := New("")
	if err := e1.SetProfileDir(profileDir); err != nil {
		t.Fatalf("e1 SetProfileDir: %v", err)
	}
	e1.SetBackend(render.BackendBlock)
	e1.SetCellPx(8, 16)
	e1.Resize(80, 24)
	if err := e1.Navigate(srv.URL + "/opener"); err != nil {
		t.Fatalf("e1 Navigate: %v", err)
	}
	t.Cleanup(func() { _ = e1.Close() })

	f := waitForFrameCondition(t, e1, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "OPENER_READY_TOKEN")
	}, "e1 opener ready")
	if f.Release != nil {
		f.Release()
	}

	pid := liveReadLockPID(t, profileDir)

	// Open child window with window.opener preserved, then detach it from e1.
	e1.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 1})
	e1.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 1})
	st := waitForTabState(t, e1, 10*time.Second, func(s TabState) bool {
		return s.Count == 2 && s.Active == 1
	}, "e1 adopted child tab")
	f = waitForFrameCondition(t, e1, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "ATTACHED_CHILD_TOKEN")
	}, "e1 child rendered before detach")
	if f.Release != nil {
		f.Release()
	}

	childID := st.Tabs[1].ID
	if ok := e1.DetachTab(func(targetID string) bool { return targetID == childID }); !ok {
		t.Fatal("e1 DetachTab returned false, want true")
	}
	if st1 := e1.TabState(); st1.Count != 1 || st1.Active != 0 {
		t.Fatalf("e1 TabState after DetachTab = %+v, want Count=1 Active=0", st1)
	}
	f = waitForFrameCondition(t, e1, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "OPENER_READY_TOKEN")
	}, "e1 returned to opener after detach")
	if f.Release != nil {
		f.Release()
	}

	// Attaching to an unknown target ID must fail fast without spawning a browser.
	eBad := New("")
	if err := eBad.SetProfileDir(profileDir); err != nil {
		t.Fatalf("eBad SetProfileDir: %v", err)
	}
	eBad.SetAttachTargetID("NONEXISTENT_TARGET_ID")
	eBad.SetBackend(render.BackendBlock)
	eBad.SetCellPx(8, 16)
	eBad.Resize(80, 24)
	if err := eBad.Navigate(""); err == nil {
		_ = eBad.Close()
		t.Fatal("eBad Navigate with nonexistent target ID = nil, want error")
	}
	_ = eBad.Close()

	// Attach e2 to the detached child target without navigating.
	e2 := New("")
	if err := e2.SetProfileDir(profileDir); err != nil {
		t.Fatalf("e2 SetProfileDir: %v", err)
	}
	e2.SetAttachTargetID(childID)
	e2.SetBackend(render.BackendBlock)
	e2.SetCellPx(8, 16)
	e2.Resize(80, 24)
	if err := e2.Navigate(""); err != nil {
		t.Fatalf("e2 Navigate(--target %s): %v", childID, err)
	}
	t.Cleanup(func() { _ = e2.Close() })

	f = waitForFrameCondition(t, e2, func(f render.Frame) bool {
		txt := frameRunsText(f.Text)
		return f.AfterFCP &&
			strings.Contains(txt, "ATTACHED_CHILD_TOKEN") &&
			strings.Contains(txt, "SHARED_COOKIE_OK")
	}, "e2 attached child AfterFCP frame with cookie")
	if f.Release != nil {
		f.Release()
	}
	if got := e2.CurrentURL(); !strings.Contains(got, "/child") {
		t.Fatalf("e2 CurrentURL = %q, want /child", got)
	}

	// Click PING_OPENER inside e2 to prove window.opener survived cross-instance attach.
	e2.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 1})
	e2.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 1})

	f = waitForFrameCondition(t, e1, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "OPENER_GOT_FROM_ATTACHED")
	}, "e1 opener received postMessage from attached e2")
	if f.Release != nil {
		f.Release()
	}

	// Closing e2 must leave e1 and the shared browser alive and undisturbed.
	if err := e2.Close(); err != nil {
		t.Fatalf("e2 Close: %v", err)
	}
	if !processAlive(pid) {
		t.Fatalf("shared browser pid %d died when e2 closed while e1 was active", pid)
	}
	if st1 := e1.TabState(); st1.Count != 1 || !strings.Contains(st1.Tabs[0].URL, "/opener") {
		t.Fatalf("e1 TabState after e2 closed = %+v, want untouched opener tab", st1)
	}
	e1.Find("OPENER_GOT_FROM_ATTACHED")
	if fs := e1.FindState(); fs.Total != 1 {
		t.Fatalf("e1 FindState after e2 closed = %+v, want Total=1", fs)
	}

	if err := e1.Close(); err != nil {
		t.Fatalf("e1 Close: %v", err)
	}
	liveWaitPIDGone(t, pid, 10*time.Second, "shared browser after last client closed")
}

// TestLiveMuxHandoffFallback verifies that a failing newTargetHandler falls
// back cleanly to Layer 1 adoption without dropping the navigation, that
// transient window.open popups (CanAccessOpener == true) bypass
// newTargetHandler and stay in Layer 1, and that DetachTab resumes in Layer 1
// on false and detaches without closing the Chromium target on true.
func TestLiveMuxHandoffFallback(t *testing.T) {
	if _, err := resolveExecutable(""); err != nil {
		t.Skipf("no Chromium for the live test: %v", err)
	}

	profileDir := filepath.Join(t.TempDir(), "profile")
	t.Cleanup(func() {
		_ = exec.Command("pkill", "-9", "-f", "--user-data-dir="+profileDir).Run() //nolint:gosec,noctx // profileDir is a t.TempDir path
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/home", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>HOME_PAGE</title></head>
<body style="margin:0;background:white;color:black">
<a href="/blank" target="_blank" rel="noopener" style="display:block;width:300px;height:80px;font-size:20px">OPEN_BLANK</a>
<button style="display:block;width:300px;height:80px;font-size:20px" onclick="window.open('/popup', '_blank')">OPEN_POPUP</button>
<p>HOME_FALLBACK_TOKEN</p>
</body></html>`)
	})
	mux.HandleFunc("/blank", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>BLANK_PAGE</title></head>
<body style="margin:0;background:white;color:black">
<p>BLANK_FALLBACK_TOKEN</p>
</body></html>`)
	})
	mux.HandleFunc("/popup", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>POPUP_PAGE</title></head>
<body style="margin:0;background:white;color:black">
<p>POPUP_LAYER1_TOKEN</p>
</body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	var (
		mu              sync.Mutex
		handlerCalls    int
		lastHandlerID   string
		lastAccessState bool
	)

	e := New("")
	if err := e.SetProfileDir(profileDir); err != nil {
		t.Fatalf("SetProfileDir: %v", err)
	}
	e.SetNewTargetHandler(func(targetID string, canAccessOpener bool) bool {
		mu.Lock()
		handlerCalls++
		lastHandlerID = targetID
		lastAccessState = canAccessOpener
		mu.Unlock()
		return false
	})
	e.SetBackend(render.BackendBlock)
	e.SetCellPx(8, 16)
	e.Resize(80, 24)
	if err := e.Navigate(srv.URL + "/home"); err != nil {
		t.Fatalf("Navigate /home: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })

	f := waitForFrameCondition(t, e, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "HOME_FALLBACK_TOKEN")
	}, "home initial frame")
	if f.Release != nil {
		f.Release()
	}

	// Single-tab DetachTab must be refused.
	if e.DetachTab(func(string) bool { return true }) {
		t.Fatal("DetachTab with 1 tab returned true, want false")
	}

	// Clicking target="_blank" rel="noopener" invokes newTargetHandler; returning
	// false must fall back to Layer 1 adoption without dropping the navigation.
	e.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 1})
	e.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 1})

	st := waitForTabState(t, e, 10*time.Second, func(s TabState) bool {
		return s.Count == 2 && s.Active == 1
	}, "fallback adopted blank tab")
	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "BLANK_FALLBACK_TOKEN")
	}, "blank tab rendered in Layer 1 after handler returned false")
	if f.Release != nil {
		f.Release()
	}

	mu.Lock()
	calls, gotID, gotAccess := handlerCalls, lastHandlerID, lastAccessState
	mu.Unlock()
	if calls != 1 || gotID != st.Tabs[1].ID || gotAccess {
		t.Fatalf("newTargetHandler = (calls=%d id=%q canAccessOpener=%v), want (1, %q, false)", calls, gotID, gotAccess, st.Tabs[1].ID)
	}

	// DetachTab returning false must keep the tab in Layer 1 and resume streaming.
	if e.DetachTab(func(string) bool { return false }) {
		t.Fatal("DetachTab returned true when handoff returned false")
	}
	if stAfter := e.TabState(); stAfter.Count != 2 || stAfter.Active != 1 {
		t.Fatalf("TabState after failed DetachTab = %+v, want Count=2 Active=1", stAfter)
	}
	e.Find("BLANK_FALLBACK_TOKEN")
	if fs := e.FindState(); fs.Total != 1 {
		t.Fatalf("FindState after failed DetachTab = %+v, want Total=1 on surviving tab", fs)
	}
	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "BLANK_FALLBACK_TOKEN")
	}, "blank tab resumed streaming after failed DetachTab")
	if f.Release != nil {
		f.Release()
	}

	// DetachTab returning true must detach without closing the Chromium target.
	detachedID := st.Tabs[1].ID
	if !e.DetachTab(func(id string) bool { return id == detachedID }) {
		t.Fatal("DetachTab returned false when handoff returned true")
	}
	if stAfter := e.TabState(); stAfter.Count != 1 || stAfter.Active != 0 {
		t.Fatalf("TabState after successful DetachTab = %+v, want Count=1 Active=0", stAfter)
	}
	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "HOME_FALLBACK_TOKEN")
	}, "home tab resumed after DetachTab")
	if f.Release != nil {
		f.Release()
	}

	liveTargets, err := ListTargets(t.Context(), profileDir, "")
	if err != nil {
		t.Fatalf("ListTargets after DetachTab: %v", err)
	}
	foundDetached := false
	for _, tgt := range liveTargets.Targets {
		if tgt.ID == detachedID {
			foundDetached = true
			break
		}
	}
	if !foundDetached {
		t.Fatalf("detached target %s was closed in Chromium; live targets = %+v", detachedID, liveTargets.Targets)
	}

	// Transient window.open popup (CanAccessOpener == true) must bypass
	// newTargetHandler and adopt directly into Layer 1.
	mu.Lock()
	handlerCalls = 0
	mu.Unlock()

	e.SendMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 6})
	e.SendMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 5, Row: 6})

	waitForTabState(t, e, 10*time.Second, func(s TabState) bool {
		return s.Count == 2 && s.Active == 1
	}, "window.open popup adopted into Layer 1")
	f = waitForFrameCondition(t, e, func(f render.Frame) bool {
		return strings.Contains(frameRunsText(f.Text), "POPUP_LAYER1_TOKEN")
	}, "popup rendered in Layer 1")
	if f.Release != nil {
		f.Release()
	}

	mu.Lock()
	popupCalls := handlerCalls
	mu.Unlock()
	if popupCalls != 0 {
		t.Fatalf("newTargetHandler called %d times for CanAccessOpener popup, want 0", popupCalls)
	}
}
