package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestStaleDevToolsActivePortIgnoredWhenUnlocked catches false-positive live
// target reports and unintended profile or lock file creation after an unclean
// shutdown.
func TestStaleDevToolsActivePortIgnoredWhenUnlocked(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	stalePortContent := []byte(portStr + "\n/devtools/browser/stale-browser\n")

	t.Run("missing profile directory is not created", func(t *testing.T) {
		missingDir := filepath.Join(t.TempDir(), "absent-profile")

		got, err := ListTargets(context.Background(), missingDir, "")
		if err != nil {
			t.Fatalf("ListTargets(missing): unexpected error %v", err)
		}
		if got.Profile != missingDir {
			t.Errorf("Profile = %q, want %q", got.Profile, missingDir)
		}
		if got.BrowserWebSocketURL != "" {
			t.Errorf("BrowserWebSocketURL = %q, want empty", got.BrowserWebSocketURL)
		}
		if got.Targets == nil || len(got.Targets) != 0 {
			t.Errorf("Targets = %#v, want non-nil empty slice", got.Targets)
		}
		if _, statErr := os.Stat(missingDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("Stat(%q) = %v, want os.ErrNotExist", missingDir, statErr)
		}
	})

	t.Run("stale DevToolsActivePort without lock file is ignored and creates no lock", func(t *testing.T) {
		profileDir := t.TempDir()
		if err := os.WriteFile(devToolsActivePortPath(profileDir), stalePortContent, 0o600); err != nil {
			t.Fatalf("write DevToolsActivePort: %v", err)
		}

		got, err := ListTargets(context.Background(), profileDir, "")
		if err != nil {
			t.Fatalf("ListTargets(no lock): unexpected error %v", err)
		}
		if got.BrowserWebSocketURL != "" || got.Targets == nil || len(got.Targets) != 0 {
			t.Fatalf("ListTargets(no lock) = %+v, want empty BrowserWebSocketURL and non-nil empty Targets", got)
		}
		if _, statErr := os.Stat(filepath.Join(profileDir, profileLockName)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("lock file Stat = %v, want os.ErrNotExist", statErr)
		}
		if hits.Load() != 0 {
			t.Fatalf("mock /json/list hits = %d, want 0", hits.Load())
		}
	})

	t.Run("stale DevToolsActivePort with unlocked lock file is ignored", func(t *testing.T) {
		profileDir := t.TempDir()
		if err := os.WriteFile(devToolsActivePortPath(profileDir), stalePortContent, 0o600); err != nil {
			t.Fatalf("write DevToolsActivePort: %v", err)
		}
		lockPath := filepath.Join(profileDir, profileLockName)
		if err := os.WriteFile(lockPath, []byte("999999"), 0o600); err != nil {
			t.Fatalf("write stale lock file: %v", err)
		}

		got, err := ListTargets(context.Background(), profileDir, "")
		if err != nil {
			t.Fatalf("ListTargets(unlocked): unexpected error %v", err)
		}
		if got.BrowserWebSocketURL != "" || got.Targets == nil || len(got.Targets) != 0 {
			t.Fatalf("ListTargets(unlocked) = %+v, want empty BrowserWebSocketURL and non-nil empty Targets", got)
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if !strings.Contains(string(encoded), `"targets":[]`) {
			t.Errorf("JSON = %s, want empty targets array []", encoded)
		}
		if hits.Load() != 0 {
			t.Fatalf("mock /json/list hits = %d, want 0", hits.Load())
		}
	})
}

// TestTargetsJSONFormattingAgainstMockCDPList catches broken JSON schema
// (including null instead of [] and missing required fields), missing
// type == "page" filtering, and timeout hangs against unresponsive ports.
func TestTargetsJSONFormattingAgainstMockCDPList(t *testing.T) {
	holdSharedProfileLock := func(t *testing.T, profileDir string) {
		t.Helper()
		lockPath := filepath.Join(profileDir, profileLockName)
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open lock file: %v", err)
		}
		if err := tryLockFile(f, lockShared); err != nil {
			_ = f.Close()
			t.Fatalf("tryLockFile(lockShared): %v", err)
		}
		t.Cleanup(func() {
			_ = unlockFile(f)
			_ = f.Close()
		})
	}

	writePortFile := func(t *testing.T, profileDir string, port int, browserPath string) {
		t.Helper()
		content := fmt.Sprintf("%d\n%s\n", port, browserPath)
		if err := os.WriteFile(devToolsActivePortPath(profileDir), []byte(content), 0o600); err != nil {
			t.Fatalf("write DevToolsActivePort: %v", err)
		}
	}

	t.Run("filters page targets and preserves JSON schema while bypassing proxies", func(t *testing.T) {
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
		t.Setenv("http_proxy", "http://127.0.0.1:1")

		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				{
					"id": "PAGE-1",
					"type": "page",
					"title": "Example Domain",
					"url": "https://example.com/?a=1&b=2",
					"webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/page/PAGE-1"
				},
				{
					"id": "SW-1",
					"type": "service_worker",
					"title": "Service Worker",
					"url": "https://example.com/sw.js",
					"webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/page/SW-1"
				},
				{
					"id": "IFRAME-1",
					"type": "iframe",
					"title": "Embedded Frame",
					"url": "https://frame.example.com/",
					"webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/page/IFRAME-1"
				},
				{
					"id": "PAGE-2",
					"type": "page",
					"title": "Second Tab",
					"url": "https://go.dev/",
					"webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/page/PAGE-2"
				}
			]`))
		}))
		defer srv.Close()

		_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
		if err != nil {
			t.Fatalf("SplitHostPort: %v", err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("Atoi(%q): %v", portStr, err)
		}

		profileDir := t.TempDir()
		holdSharedProfileLock(t, profileDir)
		writePortFile(t, profileDir, port, "/devtools/browser/live-id")

		got, err := ListTargets(context.Background(), profileDir, "")
		if err != nil {
			t.Fatalf("ListTargets: %v", err)
		}
		if gotPath != "/json/list" {
			t.Errorf("request path = %q, want /json/list", gotPath)
		}

		rawJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(rawJSON, &decoded); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}

		wantBrowserWS := fmt.Sprintf("ws://127.0.0.1:%d/devtools/browser/live-id", port)
		if decoded["profile"] != profileDir {
			t.Errorf("JSON profile = %v, want %q", decoded["profile"], profileDir)
		}
		if decoded["browserWebSocketUrl"] != wantBrowserWS {
			t.Errorf("JSON browserWebSocketUrl = %v, want %q", decoded["browserWebSocketUrl"], wantBrowserWS)
		}
		targets, ok := decoded["targets"].([]any)
		if !ok {
			t.Fatalf("JSON targets = %T, want array", decoded["targets"])
		}
		if len(targets) != 2 {
			t.Fatalf("len(targets) = %d, want 2 (only type=page): %s", len(targets), rawJSON)
		}

		first, ok := targets[0].(map[string]any)
		if !ok {
			t.Fatalf("targets[0] = %T, want object", targets[0])
		}
		for k, want := range map[string]string{
			"id":                   "PAGE-1",
			"title":                "Example Domain",
			"url":                  "https://example.com/?a=1&b=2",
			"webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/page/PAGE-1",
		} {
			if first[k] != want {
				t.Errorf("targets[0][%q] = %v, want %q", k, first[k], want)
			}
		}
		second, ok := targets[1].(map[string]any)
		if !ok {
			t.Fatalf("targets[1] = %T, want object", targets[1])
		}
		if second["id"] != "PAGE-2" || second["title"] != "Second Tab" {
			t.Errorf("targets[1] = %v, want PAGE-2 / Second Tab", second)
		}
	})

	t.Run("non-page targets produce empty JSON array instead of null", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"BG-1","type":"background_page","title":"BG","url":"about:blank","webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/page/BG-1"}]`))
		}))
		defer srv.Close()

		_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
		if err != nil {
			t.Fatalf("SplitHostPort: %v", err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("Atoi(%q): %v", portStr, err)
		}

		profileDir := t.TempDir()
		holdSharedProfileLock(t, profileDir)
		writePortFile(t, profileDir, port, "/devtools/browser/empty-pages")

		got, err := ListTargets(context.Background(), profileDir, "")
		if err != nil {
			t.Fatalf("ListTargets: %v", err)
		}
		rawJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if !strings.Contains(string(rawJSON), `"targets":[]`) {
			t.Errorf("JSON = %s, want empty array \"targets\":[] instead of null", rawJSON)
		}
	})

	t.Run("unresponsive port times out without hanging", func(t *testing.T) {
		origTimeout := targetsQueryTimeout
		targetsQueryTimeout = 150 * time.Millisecond
		t.Cleanup(func() { targetsQueryTimeout = origTimeout })

		var lc net.ListenConfig
		ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		release := make(chan struct{})
		stallDone := make(chan struct{})
		go func() {
			defer close(stallDone)
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			defer conn.Close()
			<-release
		}()
		t.Cleanup(func() {
			close(release)
			_ = ln.Close()
			<-stallDone
		})

		_, portStr, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			t.Fatalf("SplitHostPort: %v", err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("Atoi(%q): %v", portStr, err)
		}

		profileDir := t.TempDir()
		holdSharedProfileLock(t, profileDir)
		writePortFile(t, profileDir, port, "/devtools/browser/stalled")

		start := time.Now()
		_, err = ListTargets(context.Background(), profileDir, "")
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("ListTargets(stalled port): want timeout error, got nil")
		}
		if !errors.Is(err, context.DeadlineExceeded) && !os.IsTimeout(err) {
			t.Fatalf("ListTargets(stalled port) err = %v, want timeout error", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("ListTargets(stalled port) took %v, want bounded timeout", elapsed)
		}
	})
}
