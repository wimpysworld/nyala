package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// targetsQueryTimeout bounds the local loopback HTTP query to Chromium's
// /json/list endpoint. It is a var so tests can shorten it against an
// unresponsive port.
var targetsQueryTimeout = 2 * time.Second

// maxTargetsResponseBytes caps the response body read from /json/list so a
// misbehaving local listener cannot exhaust memory.
const maxTargetsResponseBytes = 4 << 20

// Target describes one live page target exposed by a managed Chromium browser.
type Target struct {
	ID                   string `json:"id"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// LiveTargets describes the active managed browser and page targets for one
// persistent profile. Targets is always non-nil so JSON marshalling emits []
// when no live targets are present.
type LiveTargets struct {
	Profile             string   `json:"profile"`
	BrowserWebSocketURL string   `json:"browserWebSocketUrl"`
	Targets             []Target `json:"targets"`
}

// ListTargets inspects the managed Chromium profile resolved from profileFlag
// and browserFlag without creating profile files or launching a browser. When
// no live Nyala instance holds the profile lock, or DevToolsActivePort is
// absent, it returns an empty LiveTargets with a non-nil Targets slice.
func ListTargets(ctx context.Context, profileFlag, browserFlag string) (LiveTargets, error) {
	profileDir, err := resolveManagedProfileDir(profileFlag, browserFlag)
	if err != nil {
		return LiveTargets{Targets: []Target{}}, err
	}
	result := LiveTargets{
		Profile: profileDir,
		Targets: []Target{},
	}

	busy, err := profileLockBusy(profileDir)
	if err != nil {
		return result, err
	}
	if !busy {
		return result, nil
	}

	portPath := devToolsActivePortPath(profileDir)
	data, err := os.ReadFile(portPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return result, nil
		}
		return result, fmt.Errorf("read %s: %w", portPath, err)
	}

	port, browserWSURL, err := parseDevToolsActivePortParts(data)
	if err != nil {
		return result, err
	}
	result.BrowserWebSocketURL = browserWSURL

	targets, err := fetchPageTargets(ctx, port)
	if err != nil {
		return result, err
	}
	result.Targets = targets
	return result, nil
}

// resolveManagedProfileDir resolves the persistent profile directory using the
// same browser-family suffix rules as ChromiumEngine. Explicit --profile or
// NYALA_PROFILE overrides stay unchanged; default profiles append -brave or
// -edge when the resolved browser belongs to that family. When no explicit
// browser override is set and no browser executable is installed, it falls back
// to the base default profile path instead of failing.
func resolveManagedProfileDir(profileFlag, browserFlag string) (string, error) {
	profileDir, err := resolveProfileDir(profileFlag)
	if err != nil {
		return "", err
	}
	if profileFlag != "" || os.Getenv("NYALA_PROFILE") != "" {
		return profileDir, nil
	}

	explicitBrowser := browserFlag != "" || os.Getenv("NYALA_BROWSER") != "" || os.Getenv("CHROME_PATH") != ""
	execPath, err := resolveExecutable(browserFlag)
	if err != nil {
		if explicitBrowser {
			return "", err
		}
		return profileDir, nil
	}
	if family := browserFamily(execPath); family == "brave" || family == "edge" {
		profileDir += "-" + family
	}
	return profileDir, nil
}

// profileLockBusy probes whether another live Nyala instance holds .nyala.lock
// beneath profileDir. It opens an existing lock file with O_RDWR (without
// O_CREATE, so missing directories or files are never created while supplying
// the write access Windows LockFileEx requires for an exclusive lock probe).
// Neither flock(2) nor Windows LockFileEx provides a portable non-acquiring
// query (Linux fcntl F_GETLK does not observe flock locks), and a shared lock
// probe would not detect live clients holding lockShared. When the probe
// reports busy, it closes the descriptor without holding a lock. When unlocked,
// it briefly takes lockExclusive and releases it immediately. A concurrent
// launch retries via launchShared, whereas a closing last client that loses its
// single tryExclusive upgrade in sharedCloseOp during that window can leave
// Chromium running until the next launch adopts or stops it in spawnShared.
func profileLockBusy(profileDir string) (bool, error) {
	lockPath := filepath.Join(profileDir, profileLockName)
	file, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("open profile lock %q: %w", lockPath, err)
	}

	err = tryLockFile(file, lockExclusive)
	if isLockBusy(err) {
		_ = file.Close()
		return true, nil
	}
	if err != nil {
		_ = file.Close()
		return false, fmt.Errorf("probe profile lock %q: %w", lockPath, err)
	}

	unlockErr := unlockFile(file)
	closeErr := file.Close()
	if err := errors.Join(unlockErr, closeErr); err != nil {
		return false, fmt.Errorf("release profile lock %q: %w", lockPath, err)
	}
	return false, nil
}

type cdpListTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func fetchPageTargets(ctx context.Context, port int) ([]Target, error) {
	reqCtx, cancel := context.WithTimeout(ctx, targetsQueryTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("http://127.0.0.1:%d/json/list", port)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request for %s: %w", endpoint, err)
	}

	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   targetsQueryTimeout,
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query %s: unexpected status %s", endpoint, resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTargetsResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", endpoint, err)
	}
	if len(body) > maxTargetsResponseBytes {
		return nil, fmt.Errorf("read %s: response exceeded %d bytes", endpoint, maxTargetsResponseBytes)
	}

	var raw []cdpListTarget
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", endpoint, err)
	}

	targets := make([]Target, 0, len(raw))
	for _, item := range raw {
		if item.Type != "page" {
			continue
		}
		targets = append(targets, Target{
			ID:                   item.ID,
			Title:                item.Title,
			URL:                  item.URL,
			WebSocketDebuggerURL: item.WebSocketDebuggerURL,
		})
	}
	return targets, nil
}
