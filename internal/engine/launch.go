package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/render/font"
)

// nyalaDataDir returns the base directory for Nyala persistent state beneath
// XDG_DATA_HOME or the user's home directory.
func nyalaDataDir() (string, error) {
	if dataHome := os.Getenv("XDG_DATA_HOME"); dataHome != "" {
		return filepath.Join(dataHome, "nyala"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot resolve profile directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "nyala"), nil
}

// resolveProfileDir returns the profile directory to use. It tries, in order:
// the --profile flag value, the NYALA_PROFILE environment variable, a profile
// beneath XDG_DATA_HOME, then a profile beneath the user's home directory. It
// only resolves a path; creation and locking are deferred until launch.
func resolveProfileDir(flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if value := os.Getenv("NYALA_PROFILE"); value != "" {
		return value, nil
	}
	base, err := nyalaDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "profile"), nil
}

// resolveSSHProfileDir returns the persistent profile directory for --ssh mode.
// An explicit --profile flag wins verbatim; otherwise it derives a host-scoped
// directory beneath <nyalaDataDir>/ssh/<key>, ignoring NYALA_PROFILE so remote
// localhost cookies never mix with local browsing state.
func resolveSSHProfileDir(flag, sshTarget string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	base, err := nyalaDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "ssh", sshProfileKey(sshTarget)), nil
}

// sshProfileKey derives a readable, filesystem-safe, collision-resistant
// directory name of the form <safe>-<sha256-hex-8> for sshTarget.
func sshProfileKey(target string) string {
	sum := sha256.Sum256([]byte(target))
	hash8 := hex.EncodeToString(sum[:4])

	var b strings.Builder
	b.Grow(len(target))
	for _, r := range target {
		isSafe := (r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '@' || r == '-'
		if isSafe {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	safe := strings.Trim(b.String(), ".")
	if len(safe) > 48 {
		safe = strings.TrimRight(safe[:48], ".")
	}
	if safe == "" {
		safe = "host"
	}
	return safe + "-" + hash8
}

// surfaceFloorPx is the minimum captured-surface dimension. A 0x0 pty (the agent
// shell reports no pixel size) would otherwise launch a blank, zero-size surface
// that Chromium cannot lay out. The floor keeps the layout viewport, the captured
// surface, and the screencast cap non-degenerate so the page still renders.
const surfaceFloorPx = 16

// surfaceSize returns the real CSS-pixel viewport the page lays out into: the
// terminal grid in cell pixels, cols*cellW by rows*cellH, the same for every
// backend. It is one of the three independent sizing values: the layout viewport
// (setDeviceMetricsOverride), the captured surface (Browser.SetContentsSize), and
// the screencast cap (maxWidth/maxHeight) all take this real viewport, while the
// Each axis is clamped to surfaceFloorPx so a 0x0 grid resolves to a small
// non-zero surface rather than a blank one.
func (e *ChromiumEngine) surfaceSize(cols, rows int) (pxW, pxH int) {
	w, h := render.GraphicsCaptureSize(cols, rows, e.cellW, e.cellH)
	return max(w, surfaceFloorPx), max(h, surfaceFloorPx)
}

// screencastCap returns the painted device surface the screencast is capped to:
// the paintedSurface derivation of the real surface at the active scale Z. On the
// block backend Z > 1 shrinks the CSS viewport, so the painted surface (round of
// the floored CSS height times Z) is at or just under surfaceSize, and capping the
// screencast to it keeps Chromium from downscaling a frame it painted one row over
// a cap set from an independently rounded surfaceSize. On a graphics backend the
// density Z keeps the painted surface at surfaceSize within one rounded row, so
// the captured pixel count stays set by the terminal grid. It takes the
// same (cols, rows) surfaceSize does and reads no engine field beyond the scale, so
// callers pass the grid they already hold under mu.
func (e *ChromiumEngine) screencastCap(cols, rows int) (pxW, pxH int) {
	surfW, surfH := e.surfaceSize(cols, rows)
	_, _, paintW, paintH := paintedSurface(surfW, surfH, e.layoutScale())
	return paintW, paintH
}

// textOverlayBackend reports whether the active backend consumes the crisp
// DOM-text overlay. Only the block backend folds Frame.Text onto its cell grid;
// the graphics backends (sixel, kitty) draw the bitmap alone and ignore the
// overlay, so composeFrame skips the DOM snapshot for them. It takes e.mu because
// the frame loop calls it off the mu-holding viewer goroutines that set e.backend.
func (e *ChromiumEngine) textOverlayBackend() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.backend.UsesTextOverlay()
}

type allocatorConfig struct {
	execPath              string
	profileDir            string
	surfaceWidth          int
	surfaceHeight         int
	scale                 float64
	proxy                 ProxyConfig
	enableGPU             bool
	enableAudio           bool
	disableFrameRateLimit bool
	disableNonProxiedUDP  bool
	exclusiveProfile      bool
}

// newAllocator builds a chromedp ExecAllocator for the resolved executable,
// sized to the configured real device-pixel surface (surfaceSize). It sets the
// launch --window-size from the surface size and the configured device scale factor:
// each backend passes its continuous Z (the block layout scale or the graphics
// density scale) so the page lays out at surf/Z CSS pixels. The window size matters because
// emulation.SetDeviceMetricsOverride resizes only the CSS viewport, not the
// captured content area; the surface is then sized authoritatively with
// Browser.SetContentsSize once the context and window id exist. When
// cfg.proxy.Server is set it adds --proxy-server; it adds --proxy-bypass-list only
// when both cfg.proxy.Server and cfg.proxy.Bypass are set, so a stray NO_PROXY
// without a proxy adds no flag. When cfg.profileDir is non-empty it uses that
// resolved directory; empty preserves chromedp's temporary profile behaviour.
// When enableGPU is set it adds the gpuFlags pair: --enable-gpu turns off the
// forced SwiftShader (CPU) default of headless Chromium so a real driver can serve
// WebGL, and --enable-unsafe-swiftshader keeps a software WebGL floor for a host
// with no usable GPU.
// When enableAudio is set it appends the bool false for mute-audio, overriding the
// mute-audio=true that Headless sets: chromedp flags are last-write-wins by map key,
// and this append lands after DefaultExecAllocatorOptions. The bool false emits no
// flag at all (audio on); a string "false" would emit --mute-audio=false and keep
// Chromium muted. It also sets autoplay-policy=no-user-gesture-required so audible
// media plays on load: Chromium otherwise blocks audible autoplay until a user
// gesture, and Nyala has no input yet. The caller gates audio on a detected host
// sink. disableFrameRateLimit appends Chromium's matching launch switch when
// requested; false preserves the default allocator options.
// It disables Blink's AutomationControlled feature and overrides chromedp's
// default enable-automation flag, so pages do not see navigator.webdriver as
// true. The false value emits no --enable-automation argument.
// It always adds --disable-smooth-scrolling: Chromium animates a keyboard
// scroll over about 150 ms, which a terminal pays for in frames, and the caret
// keys read the page's settled scroll offset back in the same dispatch that
// pressed the key, so an animated scroll would be read part way through.
func newAllocator(parent context.Context, cfg allocatorConfig) (context.Context, context.CancelFunc) {
	opts := []chromedp.ExecAllocatorOption{chromedp.ExecPath(cfg.execPath)}
	if cfg.profileDir != "" {
		opts = append(opts, chromedp.UserDataDir(cfg.profileDir))
	}
	for _, f := range launchFlags(cfg) {
		opts = append(opts, chromedp.Flag(f.name, f.value))
	}
	return chromedp.NewExecAllocator(parent, opts...)
}

// launchFlag is one Chromium command-line switch. value is a bool or a string,
// the two types chromedp.Flag accepts: a bool true emits --name, a bool false
// emits nothing, and a string emits --name=value.
type launchFlag struct {
	name  string
	value any
}

// chromedpDefaultFlags replicates chromedp.DefaultExecAllocatorOptions as a
// readable list, including the three switches chromedp.Headless sets. chromedp
// stores flags in an unexported map, so Nyala keeps its own copy to build argv
// for the detached shared browser from the same set the exec path uses.
var chromedpDefaultFlags = []launchFlag{
	{"no-first-run", true},
	{"no-default-browser-check", true},
	{"headless", true},
	{"hide-scrollbars", true},
	{"mute-audio", true},
	{"disable-background-networking", true},
	{"enable-features", "NetworkService,NetworkServiceInProcess"},
	{"disable-background-timer-throttling", true},
	{"disable-backgrounding-occluded-windows", true},
	{"disable-breakpad", true},
	{"disable-client-side-phishing-detection", true},
	{"disable-default-apps", true},
	{"disable-dev-shm-usage", true},
	{"disable-extensions", true},
	{"disable-features", "site-per-process,Translate,BlinkGenPropertyTrees"},
	{"disable-hang-monitor", true},
	{"disable-ipc-flooding-protection", true},
	{"disable-popup-blocking", true},
	{"disable-prompt-on-repost", true},
	{"disable-renderer-backgrounding", true},
	{"disable-sync", true},
	{"force-color-profile", "srgb"},
	{"metrics-recording-only", true},
	{"safebrowsing-disable-auto-update", true},
	{"enable-automation", true},
	{"password-store", "basic"},
	{"use-mock-keychain", true},
}

// launchFlags returns the full Chromium switch list for cfg: the chromedp
// defaults followed by Nyala's own switches, deduplicated by name with the last
// write winning, as the chromedp flag map does. So enable-automation false and
// mute-audio false replace the defaults and emit nothing. It excludes exec-path
// and user-data-dir, which each launch path sets itself. The result is pure, so
// both newAllocator and sharedArgv build from one source.
func launchFlags(cfg allocatorConfig) []launchFlag {
	flags := append([]launchFlag(nil), chromedpDefaultFlags...)
	flags = append(flags,
		launchFlag{"window-size", fmt.Sprintf("%d,%d", cfg.surfaceWidth, cfg.surfaceHeight)},
		launchFlag{"force-device-scale-factor", strconv.FormatFloat(cfg.scale, 'g', -1, 64)},
		launchFlag{"disable-blink-features", "AutomationControlled"},
		launchFlag{"enable-automation", false},
		launchFlag{"disable-smooth-scrolling", true},
	)
	for _, name := range gpuFlags(cfg.enableGPU) {
		flags = append(flags, launchFlag{name, true})
	}
	if cfg.enableAudio {
		flags = append(flags, launchFlag{"mute-audio", false})
		// Chromium blocks audible autoplay until a user gesture. Nyala has no input
		// yet, so audible media on a page would never start. Allow gesture-free
		// autoplay so it plays on load. Muted autoplay is already allowed, so this
		// pairs with the unmute above and rides the same live-path gate.
		flags = append(flags, launchFlag{"autoplay-policy", "no-user-gesture-required"})
	}
	for _, name := range frameRateLimitFlags(cfg.disableFrameRateLimit) {
		flags = append(flags, launchFlag{name, true})
	}
	for _, pair := range proxyFlags(cfg.proxy) {
		flags = append(flags, launchFlag{pair[0], pair[1]})
	}
	if cfg.disableNonProxiedUDP {
		flags = append(flags, launchFlag{"force-webrtc-ip-handling-policy", "disable_non_proxied_udp"})
	}
	index := make(map[string]int, len(flags))
	out := flags[:0]
	for _, f := range flags {
		if i, seen := index[f.name]; seen {
			out[i].value = f.value
			continue
		}
		index[f.name] = len(out)
		out = append(out, f)
	}
	return out
}

// sharedArgv converts flags to the argv for a detached shared browser, in the
// order chromedp.ExecAllocator.Allocate emits it: the flags, then
// --user-data-dir=profileDir, --no-sandbox when running as root,
// --remote-debugging-port=0, --keep-alive-for-test so the browser survives its
// last closed target, then about:blank. A bool true flag emits --name, a bool
// false emits nothing, and any other value emits --name=value.
func sharedArgv(flags []launchFlag, profileDir string) []string {
	argv := make([]string, 0, len(flags)+5)
	for _, f := range flags {
		switch v := f.value.(type) {
		case bool:
			if v {
				argv = append(argv, "--"+f.name)
			}
		default:
			argv = append(argv, fmt.Sprintf("--%s=%v", f.name, v))
		}
	}
	argv = append(argv, "--user-data-dir="+profileDir)
	if os.Getuid() == 0 {
		argv = append(argv, "--no-sandbox")
	}
	argv = append(argv, "--remote-debugging-port=0", "--keep-alive-for-test", "about:blank")
	return argv
}

// spawnDetached starts execPath with argv in a new session so the browser
// outlives this process: detachedSysProcAttr sets Setsid (a new process group
// on Windows) and, on purpose, no Pdeathsig, unlike
// chromedp's exec allocator. stdin, stdout, and stderr are opened on os.DevNull.
// The caller owns the returned process and must call Process.Release or Wait.
func spawnDetached(execPath string, argv []string) (*os.Process, error) {
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer devNull.Close()
	cmd := exec.Command(execPath, argv...) //nolint:noctx // detached on purpose: no context may kill the shared browser
	cmd.SysProcAttr = detachedSysProcAttr()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devNull, devNull, devNull
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

// devToolsActivePortFile is the file Chromium writes into its user data
// directory once --remote-debugging-port=0 has bound a port.
const devToolsActivePortFile = "DevToolsActivePort"

// devToolsActivePortPath returns the DevToolsActivePort path under profileDir.
func devToolsActivePortPath(profileDir string) string {
	return filepath.Join(profileDir, devToolsActivePortFile)
}

// parseDevToolsActivePortParts parses DevToolsActivePort contents: line one is
// the bound port (1-65535) and line two is the /devtools/browser/<id> path. It
// returns the port and the browser websocket URL ws://127.0.0.1:<port><path>,
// or an error when the file is empty, the port is out of range or not a number,
// or the second line is missing. Chromium writes the file in two steps, so a
// caller polls until the parse succeeds.
func parseDevToolsActivePortParts(data []byte) (int, string, error) {
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		return 0, "", fmt.Errorf("DevToolsActivePort: incomplete file %q", data)
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port < 1 || port > 65535 {
		return 0, "", fmt.Errorf("DevToolsActivePort: bad port %q", lines[0])
	}
	wsPath := strings.TrimSpace(lines[1])
	if wsPath == "" {
		return 0, "", fmt.Errorf("DevToolsActivePort: missing websocket path in %q", data)
	}
	return port, fmt.Sprintf("ws://127.0.0.1:%d%s", port, wsPath), nil
}

// parseDevToolsActivePort parses DevToolsActivePort contents and returns the
// browser websocket URL ws://127.0.0.1:<port><path>.
func parseDevToolsActivePort(data []byte) (string, error) {
	_, wsURL, err := parseDevToolsActivePortParts(data)
	return wsURL, err
}

// launchPollInterval is the delay between checks while waiting for the shared
// browser to write DevToolsActivePort or to exit.
const launchPollInterval = 50 * time.Millisecond

// waitDevToolsActivePort polls the DevToolsActivePort file under profileDir
// until it parses to a websocket URL or ctx ends. It returns ctx.Err on timeout.
func waitDevToolsActivePort(ctx context.Context, profileDir string) (string, error) {
	path := devToolsActivePortPath(profileDir)
	ticker := time.NewTicker(launchPollInterval)
	defer ticker.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil {
			if wsURL, perr := parseDevToolsActivePort(data); perr == nil {
				return wsURL, nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

// connectFunc is the signature of connectShared and connectRemote, so a test
// can replace the websocket dial through the engine's connectSharedOp hook.
type connectFunc func(parent context.Context, wsURL string, timeout time.Duration) (context.Context, context.CancelFunc, error)

// connectShared dials the shared browser at wsURL through a chromedp remote
// allocator and proves the socket with Browser.getVersion bounded by timeout.
// NoModifyURL keeps the exact URL DevToolsActivePort gave, so chromedp does not
// rewrite it through /json/version. It returns a holder context that carries the
// Browser but no target, and a cancel that cancels that context then the
// allocator. On error it cancels both and returns the error.
func connectShared(parent context.Context, wsURL string, timeout time.Duration) (context.Context, context.CancelFunc, error) {
	holder, cancel, err := connectBrowser(parent, wsURL, timeout, chromedp.NoModifyURL)
	if err != nil {
		return nil, nil, fmt.Errorf("connect shared browser %s: %w", wsURL, err)
	}
	return holder, cancel, nil
}

// connectBrowser is the one remote allocator dial. It connects to url with
// opts, proves the socket with Browser.getVersion bounded by timeout, and
// returns a holder context that carries the Browser but no target, and a cancel
// that cancels that context then the allocator. On error it cancels both.
//
// It allocates the Browser directly, the way chromedp's initContextBrowser
// does, instead of through chromedp.Run: under a remote allocator the first Run
// on a context without a target id creates an about:blank tab in some existing
// window, which could foreground over another client's page.
func connectBrowser(parent context.Context, url string, timeout time.Duration, opts ...chromedp.RemoteAllocatorOption) (context.Context, context.CancelFunc, error) {
	allocCtx, allocCancel := chromedp.NewRemoteAllocator(parent, url, opts...)
	holder, holderCancel := chromedp.NewContext(allocCtx)
	cancel := func() {
		holderCancel()
		allocCancel()
	}
	c := chromedp.FromContext(holder)
	b, err := c.Allocator.Allocate(holder, chromedp.WithDialTimeout(timeout))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	c.Browser = b
	probeCtx, probeCancel := context.WithTimeout(holder, timeout)
	defer probeCancel()
	if _, _, _, _, _, err := browser.GetVersion().Do(cdp.WithExecutor(probeCtx, b)); err != nil {
		cancel()
		return nil, nil, err
	}
	return holder, cancel, nil
}

// remoteAllocatorOptions selects the chromedp options for a user-supplied
// debugging URL. A ws URL that already names /devtools/browser/ is used as
// given, so it takes NoModifyURL. Any other form, such as http://host:port,
// returns nil so chromedp fetches /json/version and reads the socket URL from it.
func remoteAllocatorOptions(url string) []chromedp.RemoteAllocatorOption {
	if strings.Contains(url, "/devtools/browser/") {
		return []chromedp.RemoteAllocatorOption{chromedp.NoModifyURL}
	}
	return nil
}

// connectRemote dials a Chromium that Nyala did not launch at url. It is the
// production connectFunc of launchRemote and names the endpoint in its error.
func connectRemote(parent context.Context, url string, timeout time.Duration) (context.Context, context.CancelFunc, error) {
	holder, cancel, err := connectBrowser(parent, url, timeout, remoteAllocatorOptions(url)...)
	if err != nil {
		return nil, nil, remoteError(url, err)
	}
	return holder, cancel, nil
}

// newInstanceTarget creates this instance's page target in its own window on
// the holder's Browser and returns a child context attached to it. The child
// inherits the Browser, so its first chromedp.Run attaches to the target and
// creates nothing. A separate window keeps Browser.setContentsSize on one
// instance from resizing another.
func newInstanceTarget(holder context.Context) (context.Context, context.CancelFunc, error) {
	b := chromedp.FromContext(holder).Browser
	id, err := target.CreateTarget("about:blank").WithNewWindow(true).Do(cdp.WithExecutor(holder, b))
	if err != nil {
		return nil, nil, fmt.Errorf("create instance target: %w", err)
	}
	ctx, cancel := chromedp.NewContext(holder, chromedp.WithTargetID(id))
	return ctx, cancel, nil
}

// terminateBrowser sends SIGTERM to the browser's private process group, or its
// PID without one, and polls until it is gone or ctx ends. An initial ESRCH counts
// as success. The last client uses this path to stop the shared browser.
func terminateBrowser(ctx context.Context, pid int) error {
	return terminateBrowserTarget(ctx, pid, browserSignalTarget(pid))
}

func terminateBrowserTarget(ctx context.Context, pid, signalTarget int) error {
	if gone, err := signalTerminate(signalTarget); gone {
		return nil
	} else if err != nil {
		return fmt.Errorf("terminate browser %d: %w", pid, err)
	}
	ticker := time.NewTicker(launchPollInterval)
	defer ticker.Stop()
	for {
		if processGone(signalTarget) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("terminate browser %d: still alive: %w", pid, ctx.Err())
		case <-ticker.C:
		}
	}
}

// browserOwnsProfile reports whether pid is a Chromium running on profileDir.
// A pid read from the lock file can outlive its browser, and the kernel can
// hand the number to an unrelated process, so every signal to such a pid is
// gated on the process command line naming the profile.
func browserOwnsProfile(ctx context.Context, pid int, profileDir string) bool {
	args, ok := processCommandLine(ctx, pid)
	return ok && commandLineHasArg(args, "--user-data-dir="+profileDir)
}

// commandLineHasArg reports whether want appears in args as a whole argument.
// The kernel separates /proc cmdline arguments with NUL, but Chromium rewrites
// its own argv into one space-joined string, and ps joins with spaces, so both
// NUL and space bound an argument. A match must start at the beginning of args
// or after a bound and end at the end of args or before a bound, so a profile
// whose path extends want is rejected. A path that contains a space cannot
// match and the browser is left alone, which is the safe failure.
func commandLineHasArg(args, want string) bool {
	isBound := func(c byte) bool { return c == 0 || c == ' ' }
	for i := 0; ; {
		j := strings.Index(args[i:], want)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(want)
		if (start == 0 || isBound(args[start-1])) && (end == len(args) || isBound(args[end])) {
			return true
		}
		i = start + 1
	}
}

// terminateOwnedBrowser is terminateBrowser gated on browserOwnsProfile. It is
// the terminate step of sharedCloseOp, whose pid comes from the lock file.
func terminateOwnedBrowser(ctx context.Context, pid int, profileDir string) error {
	if !browserOwnsProfile(ctx, pid, profileDir) {
		return nil
	}
	return terminateBrowser(ctx, pid)
}

// stopBrowser terminates the browser with SIGTERM bounded by browserExitTimeout,
// then SIGKILL when its private process group or PID survives. launchShared uses
// it on a browser that answers no connection, or that it spawned and failed to
// reach. A fresh spawn on the same profile would collide with ProcessSingleton.
// A pid whose command line does not name profileDir is left alone.
func stopBrowser(pid int, profileDir string) {
	ctx, cancel := context.WithTimeout(context.Background(), browserExitTimeout)
	defer cancel()
	if !browserOwnsProfile(ctx, pid, profileDir) {
		return
	}
	signalTarget := browserSignalTarget(pid)
	if err := terminateBrowserTarget(ctx, pid, signalTarget); err != nil {
		// A private group can outlive its wrapper. Its surviving members retain
		// the group identifier, so escalation does not need the departed leader.
		if signalTarget < -1 || browserOwnsProfile(ctx, pid, profileDir) {
			killProcess(signalTarget)
		}
	}
}

// frameRateLimitFlags returns Chromium's launch-time frame-rate-limit switch
// only when the matching Nyala option is enabled. The pure result keeps flag
// presence and absence unit-testable without launching Chromium.
func frameRateLimitFlags(disable bool) []string {
	if !disable {
		return nil
	}
	return []string{"disable-frame-rate-limit"}
}

// gpuFlags returns the GPU-related Chromium launch switches newAllocator appends,
// in order, and nothing when the GPU is not enabled. --enable-gpu turns off the
// forced SwiftShader default of headless Chromium and reverts to normal driver
// selection, so a GPU-backed Mesa driver can serve WebGL. That flag alone is not
// enough: Chromium removed the automatic SwiftShader software WebGL fallback
// (deprecated from 130, off by default from 144), so a host with no usable
// GPU gets no WebGL context at all. A kmscon console is exactly that host, since
// kmscon holds the DRM card node and headless GL autodetection on Linux needs X11.
// --enable-unsafe-swiftshader is the opt-in Chromium now requires for that software
// fallback, and hardware GL still wins wherever a GPU works, so it only adds a
// floor. The trade-off: SwiftShader JITs shader code in a weaker sandbox posture
// and software WebGL is slow, which is why hardware stays preferred. The pure
// result keeps the flag set unit-testable without launching Chromium.
func gpuFlags(enable bool) []string {
	if !enable {
		return nil
	}
	return []string{"enable-gpu", "enable-unsafe-swiftshader"}
}

// proxyFlags returns the proxy-related Chromium flag name/value pairs newAllocator
// appends for cfg, in order. It adds proxy-server only when a Server is set, and
// proxy-bypass-list only when both a Server and a Bypass are set, so a stray
// NO_PROXY without a proxy adds no flag. A zero ProxyConfig yields no pairs. The
// chromedp ExecAllocatorOption that newAllocator builds from these pairs is an
// opaque func value, so this pure builder is the seam a unit test asserts on.
func proxyFlags(cfg ProxyConfig) [][2]string {
	if cfg.Server == "" {
		return nil
	}
	pairs := [][2]string{{"proxy-server", cfg.Server}}
	if cfg.Bypass != "" {
		pairs = append(pairs, [2]string{"proxy-bypass-list", cfg.Bypass})
	}
	return pairs
}

// paintedSurface derives the CSS layout dimensions and the resulting painted
// device surface from a target real surface surfW x surfH at device scale Z. The
// CSS dimensions are chosen so the page reflows to the target width yet never
// paints past the screencast cap: the width divides exactly (Z is surface over
// cssW by construction), so a round is correct, but the height takes a floor so
// cssH*Z <= surfH.
// A round of the height would let cssH*Z land one device row over surfH (the
// 1437*1.975 = 2839 > 2838 fault), so Chromium would downscale every frame; the
// floor keeps the painted surface at or under the cap. It returns the CSS
// dimensions and the painted device surface paintW = round(cssW*Z), paintH =
// round(cssH*Z), the surface Chromium actually paints and the screencast cap and
// the compose model both take, so the engine's model matches the delivered bitmap.
//
// The paint model holds exactly only while Z equals the launch
// --force-device-scale-factor: headless Chromium paints at the launch density for
// the whole process, and a later SetDeviceMetricsOverride changes layout alone.
// After a mid-session zoom to a larger Z the delivered bitmap is the complete css
// viewport at the launch density, so it is undersized against paint = css x Z and
// the viewer scales it onto the terminal grid (see the Kitty c=/r= placement keys
// and the Sixel grid upscale).
func paintedSurface(surfW, surfH int, z float64) (cssW, cssH, paintW, paintH int) {
	cssW = int(math.Round(float64(surfW) / z))
	cssH = int(math.Floor(float64(surfH) / z))
	paintW = int(math.Round(float64(cssW) * z))
	paintH = int(math.Round(float64(cssH) * z))
	return cssW, cssH, paintW, paintH
}

// applySizing sizes the layout viewport and the captured surface together on the
// live context, in the CSS pixels paintedSurface derives at device scale factor Z.
// It sets the CSS layout viewport with emulation.SetDeviceMetricsOverride(cssW,
// cssH, Z), then sizes the captured content area with Browser.SetContentsSize on
// windowID (width and height in DIP, which equal the CSS pixels). The two are
// distinct CDP concepts: the device-metrics override resizes only the layout
// viewport, never the captured surface, so the surface call is required or frames
// arrive cropped or blank. Under Z > 1 both must be the CSS dimensions, not the
// device surface, so the page lays out at the target width. The screencast cap
// (maxWidth/maxHeight, set by startScreencast) takes the painted device surface
// from the same paintedSurface computation, so Chromium never downscales a frame
// to fit a cap set one row short of the painted rows.
//
// Measured constraint (Chromium 150): the paint density is pinned to the launch
// --force-device-scale-factor and the live Z here changes layout only, so sizing
// the contents at any other derivation cannot change the delivered pixel density.
// Sizing them at the window extent instead of the CSS pair broke the Block
// contract (the bitmap must span exactly the css viewport) whenever Z fell below
// the launch scale, so the CSS pair is authoritative for both calls.
const (
	// windowRestoreTimeout bounds how long applySizing polls Browser.getWindowBounds
	// after restoring a remote headed window to normal state. OS and window-manager
	// transitions out of maximised, full-screen, or minimised states are asynchronous.
	windowRestoreTimeout      = time.Second
	windowRestorePollInterval = 25 * time.Millisecond
)

// windowSizingOps groups the Browser domain calls used by setContentsSizeWithRestore
// so unit tests can drive window-state transitions without launching Chromium.
type windowSizingOps struct {
	setContentsSize func(context.Context, browser.WindowID, int64, int64) error
	getWindowBounds func(context.Context, browser.WindowID) (*browser.Bounds, error)
	setWindowBounds func(context.Context, browser.WindowID, *browser.Bounds) error
	restoreTimeout  time.Duration
	pollInterval    time.Duration
}

func defaultWindowSizingOps() windowSizingOps {
	return windowSizingOps{
		setContentsSize: func(ctx context.Context, windowID browser.WindowID, width, height int64) error {
			return chromedp.Run(ctx,
				browser.SetContentsSize(windowID).WithWidth(width).WithHeight(height),
			)
		},
		getWindowBounds: func(ctx context.Context, windowID browser.WindowID) (*browser.Bounds, error) {
			var bounds *browser.Bounds
			err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
				var err error
				bounds, err = browser.GetWindowBounds(windowID).Do(ctx)
				return err
			}))
			return bounds, err
		},
		setWindowBounds: func(ctx context.Context, windowID browser.WindowID, bounds *browser.Bounds) error {
			return chromedp.Run(ctx,
				browser.SetWindowBounds(windowID, bounds),
			)
		},
		restoreTimeout: windowRestoreTimeout,
		pollInterval:   windowRestorePollInterval,
	}
}

// setContentsSizeWithRestore calls Browser.setContentsSize on windowID. When
// Chromium rejects it and Browser.getWindowBounds reports a non-normal state
// (maximised, full-screen, or minimised on a remote headed browser), it restores
// the window to normal, waits briefly for the transition, and retries once.
// Unreadable or already-normal states preserve the original sizing error.
func setContentsSizeWithRestore(ctx context.Context, windowID browser.WindowID, width, height int64, ops windowSizingOps) error {
	sizeErr := ops.setContentsSize(ctx, windowID, width, height)
	if sizeErr == nil || ctx.Err() != nil {
		return sizeErr
	}
	bounds, boundsErr := ops.getWindowBounds(ctx, windowID)
	if boundsErr != nil || bounds == nil || bounds.WindowState == "" || bounds.WindowState == browser.WindowStateNormal {
		return sizeErr
	}
	if err := ops.setWindowBounds(ctx, windowID, &browser.Bounds{WindowState: browser.WindowStateNormal}); err != nil {
		if ctx.Err() != nil {
			return err
		}
		return fmt.Errorf("restore window from %s before sizing: %w", bounds.WindowState, err)
	}
	if err := waitWindowNormal(ctx, windowID, ops); err != nil {
		return err
	}
	return ops.setContentsSize(ctx, windowID, width, height)
}

func waitWindowNormal(ctx context.Context, windowID browser.WindowID, ops windowSizingOps) error {
	if b, err := ops.getWindowBounds(ctx, windowID); err == nil && b != nil && b.WindowState == browser.WindowStateNormal {
		return nil
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	timeout := ops.restoreTimeout
	if timeout <= 0 {
		return nil
	}
	interval := ops.pollInterval
	if interval <= 0 {
		interval = windowRestorePollInterval
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return nil
		case <-ticker.C:
			if b, err := ops.getWindowBounds(ctx, windowID); err == nil && b != nil && b.WindowState == browser.WindowStateNormal {
				return nil
			} else if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
}

func applySizing(ctx context.Context, windowID browser.WindowID, surfW, surfH int, z float64) error {
	cssW, cssH, _, _ := paintedSurface(surfW, surfH, z)
	if err := chromedp.Run(ctx,
		emulation.SetDeviceMetricsOverride(int64(cssW), int64(cssH), z, false),
	); err != nil {
		return err
	}
	return setContentsSizeWithRestore(ctx, windowID, int64(cssW), int64(cssH), defaultWindowSizingOps())
}

// enableLifecycle enables the Page domain and lifecycle events once per session
// before navigation. CDP emits Page.lifecycleEvent only after
// SetLifecycleEventsEnabled, so without it the navigate waiter cannot match a
// loaderID from the "init" event and the paint milestone never fires.
func enableLifecycle(ctx context.Context) error {
	return chromedp.Run(ctx,
		page.Enable(),
		page.SetLifecycleEventsEnabled(true),
	)
}

// injectFontStylesheet registers the font-forcing stylesheet script to run on
// every new document. It seeds the cell size from snapshotCellPx and installs the
// script with Page.addScriptToEvaluateOnNewDocument, so the stylesheet applies to
// the first document this session loads and to every later one, including the
// document that follows a crash-recovery restart. It records the returned
// ScriptIdentifier under mu so a later backend switch can remove the script. It
// runs after enableLifecycle and before navigation so the script is registered
// before the first document loads.
func (e *ChromiumEngine) injectFontStylesheet(ctx context.Context) error {
	e.mu.Lock()
	cellW, cellH := e.snapshotCellPx()
	paintText := e.diagnosticTextPaint
	e.mu.Unlock()
	script := buildStylesheetScriptWithPaint(font.FiraCodeTTF(), cellW, cellH, paintText)
	var id page.ScriptIdentifier
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(runCtx context.Context) error {
		var err error
		id, err = page.AddScriptToEvaluateOnNewDocument(script).Do(runCtx)
		return err
	})); err != nil {
		return err
	}
	e.mu.Lock()
	e.fontForcingID = id
	e.forcedCellW, e.forcedCellH = cellW, cellH
	if tab := e.activeTabLocked(); tab != nil {
		tab.fontForcingID = id
		tab.forcedCellW, tab.forcedCellH = cellW, cellH
	}
	e.mu.Unlock()
	return nil
}

// Shared-browser launch budgets. devToolsWaitTimeout is a var so a launch test
// with a fake browser that never writes DevToolsActivePort can shorten it.
const (
	// maxLaunchAttempts caps the lock, spawn or connect, and attach cycle.
	maxLaunchAttempts = 3
	// adoptConnectTimeout bounds the probe of a browser a previous launcher left
	// running. A live pid that answers no connection is treated as wedged.
	adoptConnectTimeout = 2 * time.Second
	// sharedConnectTimeout bounds the dial and version probe of a browser this
	// launcher spawned or another launcher published.
	sharedConnectTimeout = 10 * time.Second
	// sharedLockTimeout bounds a client's wait for the launcher to downgrade.
	sharedLockTimeout = 60 * time.Second
	// browserExitTimeout bounds stopBrowser's SIGTERM wait before SIGKILL.
	browserExitTimeout = 10 * time.Second
	// remoteReconnectInterval separates dial attempts while a remote attach
	// rebuild waits for its endpoint to return.
	remoteReconnectInterval = time.Second
)

// remoteReconnectTimeout bounds how long a remote attach rebuild keeps dialling
// an endpoint that answers nothing, such as a dropped ssh tunnel, before the
// supervisor gives up. It is a var so a test can shorten it.
var remoteReconnectTimeout = 60 * time.Second

var devToolsWaitTimeout = 30 * time.Second

// launchPrivate builds the exec allocator and first chromedp context for a
// private (temporary profile) engine. chromedp owns the process: its Cancel on
// the first context sends Browser.close, and the allocator removes the
// temporary user data directory.
func launchPrivate(cfg allocatorConfig) (context.Context, context.CancelFunc, func(context.Context) error) {
	allocCtx, allocCancel := newAllocator(context.Background(), cfg)
	ctx, ctxCancel := chromedp.NewContext(allocCtx)
	cancel := func() {
		ctxCancel()
		allocCancel()
	}
	closeBrowser := func(closeCtx context.Context) error {
		if err := chromedp.Cancel(closeCtx); err != nil {
			return err
		}
		allocCancel()
		return nil
	}
	return ctx, cancel, closeBrowser
}

// errProfileInUse is returned without retrying when an exclusive-profile
// session (such as --ssh) finds .nyala.lock already held by another session.
var errProfileInUse = errors.New("profile is already in use by another Nyala session")

// errBrowserExited marks a spawned browser that exited before it published
// DevToolsActivePort.
var errBrowserExited = errors.New("browser exited")

// launchShared connects this engine to the profile's shared Chromium, spawning
// it when no other client has. Each attempt takes the lock in the right mode
// through attachShared, then creates this instance's own target with
// newInstanceTarget. A failed attempt unlocks the guard and retries, capped at
// maxLaunchAttempts, except for errProfileInUse which fails immediately. It
// returns the target context, a raw cancel that cancels the target then the
// websocket, and the sharedCloseOp graceful close.
func (e *ChromiumEngine) launchShared(cfg allocatorConfig) (context.Context, context.CancelFunc, func(context.Context) error, error) {
	e.mu.Lock()
	attachID := e.attachTargetID
	e.mu.Unlock()
	if attachID != "" {
		return e.attachSharedTarget(cfg, attachID)
	}
	if err := e.openProfileGuard(); err != nil {
		return nil, nil, nil, err
	}
	e.mu.Lock()
	guard := e.profileGuard
	connect := e.connectSharedOp
	e.mu.Unlock()
	if connect == nil {
		connect = connectShared
	}
	var errs []error
	for attempt := range maxLaunchAttempts {
		if attempt > 0 {
			time.Sleep(launchPollInterval)
		}
		holder, closeSocket, err := attachShared(guard, cfg, connect)
		if err == nil {
			var targetCtx context.Context
			var targetCancel context.CancelFunc
			targetCtx, targetCancel, err = newInstanceTarget(holder)
			if err == nil {
				return e.bindSharedTarget(holder, targetCtx, targetCancel, closeSocket, guard, cfg.profileDir)
			}
			closeSocket()
		}
		errs = append(errs, err, guard.unlock())
		if errors.Is(err, errProfileInUse) {
			return nil, nil, nil, err
		}
	}
	return nil, nil, nil, fmt.Errorf("launch shared browser after %d attempts: %w", maxLaunchAttempts, errors.Join(errs...))
}

// attachSharedTarget connects to an already-running shared browser under
// LOCK_SH and attaches to targetID without spawning a browser or creating a
// target. It fails fast when no live browser holds the profile or targetID is
// not among the browser's live page targets.
func (e *ChromiumEngine) attachSharedTarget(cfg allocatorConfig, targetID target.ID) (context.Context, context.CancelFunc, func(context.Context) error, error) {
	if err := e.openExistingProfileGuard(); err != nil {
		return nil, nil, nil, fmt.Errorf("attach target %q: %w", targetID, err)
	}
	e.mu.Lock()
	guard := e.profileGuard
	connect := e.connectSharedOp
	e.mu.Unlock()
	customConnect := connect != nil
	if connect == nil {
		connect = connectShared
	}
	lockCtx, stopLock := context.WithTimeout(context.Background(), sharedConnectTimeout)
	err := guard.acquireShared(lockCtx)
	stopLock()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("attach target %q: %w", targetID, err)
	}
	fail := func(err error) (context.Context, context.CancelFunc, func(context.Context) error, error) {
		_ = guard.unlock()
		return nil, nil, nil, err
	}
	if !customConnect {
		if pid, ok := guard.readPID(); !ok || !processAlive(pid) {
			return fail(fmt.Errorf("attach target %q: no live browser for profile %q", targetID, cfg.profileDir))
		}
		if err := checkProfileBrowser(guard, cfg, false); err != nil {
			return fail(err)
		}
	}
	wsURL, err := readDevToolsActivePort(cfg.profileDir)
	if err != nil {
		return fail(fmt.Errorf("attach target %q: no live browser for profile %q: %w", targetID, cfg.profileDir, err))
	}
	holder, closeSocket, err := connect(context.Background(), wsURL, sharedConnectTimeout)
	if err != nil {
		return fail(fmt.Errorf("attach target %q: %w", targetID, err))
	}
	c := chromedp.FromContext(holder)
	if c == nil || c.Browser == nil {
		closeSocket()
		return fail(fmt.Errorf("attach target %q: shared browser connection has no executor", targetID))
	}
	probeCtx, probeCancel := context.WithTimeout(holder, tabOpTimeout)
	infos, err := target.GetTargets().Do(cdp.WithExecutor(probeCtx, c.Browser))
	probeCancel()
	if err != nil {
		closeSocket()
		return fail(fmt.Errorf("attach target %q: list targets: %w", targetID, err))
	}
	found := false
	for _, info := range infos {
		if info != nil && info.TargetID == targetID && info.Type == "page" && info.Subtype == "" {
			found = true
			break
		}
	}
	if !found {
		closeSocket()
		return fail(fmt.Errorf("attach target %q: live page target not found in profile %q", targetID, cfg.profileDir))
	}
	targetCtx, targetCancel := chromedp.NewContext(holder, chromedp.WithTargetID(targetID))
	return e.bindSharedTarget(holder, targetCtx, targetCancel, closeSocket, guard, cfg.profileDir)
}

func (e *ChromiumEngine) bindTargetSession(holder, targetCtx context.Context, targetCancel, closeSocket context.CancelFunc) (context.CancelFunc, func(context.Context) error) {
	cancel := func() {
		targetCancel()
		closeSocket()
	}
	closeTarget := func(context.Context) error {
		if targetCtx.Err() != nil {
			return nil
		}
		return chromedp.Cancel(targetCtx)
	}
	e.mu.Lock()
	e.browserCtx = holder
	e.browserCancel = closeSocket
	e.initialTabCancel = targetCancel
	e.mu.Unlock()
	return cancel, closeTarget
}

func (e *ChromiumEngine) bindSharedTarget(holder, targetCtx context.Context, targetCancel, closeSocket context.CancelFunc, guard *profileGuard, profileDir string) (context.Context, context.CancelFunc, func(context.Context) error, error) {
	cancel, closeTarget := e.bindTargetSession(holder, targetCtx, targetCancel, closeSocket)
	terminate := func(ctx context.Context, pid int) error {
		return terminateOwnedBrowser(ctx, pid, profileDir)
	}
	return targetCtx, cancel, sharedCloseOp(guard, closeTarget, terminate, closeSocket), nil
}

// attachShared runs one lock-and-connect attempt. The LOCK_EX winner is the
// launcher: it adopts or spawns the browser through spawnShared, then downgrades
// to LOCK_SH so waiting clients proceed, unless cfg.exclusiveProfile keeps
// LOCK_EX held for the session lifetime. When cfg.exclusiveProfile is true and
// another session holds the lock, it fails immediately with errProfileInUse.
// Otherwise other engines wait for LOCK_SH, read DevToolsActivePort, and
// connect. It returns the holder context and its socket cancel. On error the
// caller unlocks and retries, so a client whose launcher died, or whose browser
// is gone, becomes the launcher itself.
func attachShared(guard *profileGuard, cfg allocatorConfig, connect connectFunc) (context.Context, context.CancelFunc, error) {
	exclusive, err := guard.tryExclusive()
	if err != nil {
		return nil, nil, err
	}
	if exclusive {
		holder, closeSocket, err := spawnShared(guard, cfg, connect)
		if err != nil {
			return nil, nil, err
		}
		if !cfg.exclusiveProfile {
			if err := guard.downgrade(); err != nil {
				closeSocket()
				return nil, nil, err
			}
		}
		return holder, closeSocket, nil
	}
	if cfg.exclusiveProfile {
		return nil, nil, fmt.Errorf("%w: %q; close the other session or pass --private or a separate --profile", errProfileInUse, cfg.profileDir)
	}
	lockCtx, stopLock := context.WithTimeout(context.Background(), sharedLockTimeout)
	defer stopLock()
	if err := guard.acquireShared(lockCtx); err != nil {
		return nil, nil, err
	}
	if err := checkProfileBrowser(guard, cfg, false); err != nil {
		return nil, nil, err
	}
	wsURL, err := readDevToolsActivePort(cfg.profileDir)
	if err != nil {
		return nil, nil, err
	}
	return connect(context.Background(), wsURL, sharedConnectTimeout)
}

// readDevToolsActivePort reads and parses the DevToolsActivePort file under
// profileDir once, without polling.
func readDevToolsActivePort(profileDir string) (string, error) {
	data, err := os.ReadFile(devToolsActivePortPath(profileDir))
	if err != nil {
		return "", err
	}
	return parseDevToolsActivePort(data)
}

// spawnShared runs under LOCK_EX. When the lock file names a live pid that
// still answers on its DevToolsActivePort, it adopts that browser and spawns
// nothing. A live pid that answers no connection is wedged or still shutting
// down, so it is stopped first: a fresh spawn on the same profile would collide
// with Chromium's ProcessSingleton. It then purges the tab-restore state,
// removes the stale port file, spawns the detached browser, records its pid,
// waits for the port file, and connects. On failure it stops the process it
// spawned. A goroutine reaps the child, so a null-signal liveness check on the
// pid stays truthful after the browser exits.
func spawnShared(guard *profileGuard, cfg allocatorConfig, connect connectFunc) (context.Context, context.CancelFunc, error) {
	profileDir := cfg.profileDir
	if err := checkProfileBrowser(guard, cfg, true); err != nil {
		return nil, nil, err
	}
	if pid, ok := guard.readPID(); ok && processAlive(pid) {
		if !cfg.exclusiveProfile {
			if wsURL, err := readDevToolsActivePort(profileDir); err == nil {
				if holder, closeSocket, err := connect(context.Background(), wsURL, adoptConnectTimeout); err == nil {
					return holder, closeSocket, nil
				}
			}
		}
		stopBrowser(pid, profileDir)
	}
	if err := purgeSessionState(profileDir); err != nil {
		return nil, nil, err
	}
	if err := os.Remove(devToolsActivePortPath(profileDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("remove stale %s: %w", devToolsActivePortFile, err)
	}
	proc, err := spawnDetached(cfg.execPath, sharedArgv(launchFlags(cfg), profileDir))
	if err != nil {
		return nil, nil, fmt.Errorf("spawn shared browser: %w", err)
	}
	pid := proc.Pid
	// The reap goroutine also ends the port wait, so a browser that exits
	// before it publishes DevToolsActivePort fails at once, not at the
	// devToolsWaitTimeout deadline.
	waitCtx, stopWait := context.WithCancelCause(context.Background())
	go func() {
		state, err := proc.Wait()
		if err == nil {
			err = fmt.Errorf("%w: %s", errBrowserExited, state)
		}
		stopWait(err)
	}()
	if err := guard.writePID(pid); err != nil {
		stopBrowser(pid, profileDir)
		return nil, nil, err
	}
	waitCtx, stopTimeout := context.WithTimeout(waitCtx, devToolsWaitTimeout)
	wsURL, err := waitDevToolsActivePort(waitCtx, profileDir)
	stopTimeout()
	if err != nil {
		stopBrowser(pid, profileDir)
		return nil, nil, fmt.Errorf("wait for %s: %w", devToolsActivePortFile, context.Cause(waitCtx))
	}
	holder, closeSocket, err := connect(context.Background(), wsURL, sharedConnectTimeout)
	if err != nil {
		stopBrowser(pid, profileDir)
		return nil, nil, err
	}
	return holder, closeSocket, nil
}

// sharedCloseOp builds the graceful close for a shared-browser session. It
// closes this instance's target, then tries LOCK_EX. Success means this is the
// last client, so it terminates the browser pid the launcher stored in the lock
// file, bounded by ctx, which carries the deadline teardownSession applies.
// Failure means another client lives, so the browser stays. The websocket
// closes before the terminate, so chromedp never logs a write on a socket the
// dying browser reset. It returns the first error. The funcs are parameters so
// a test can drive the decision without a browser.
func sharedCloseOp(guard *profileGuard, closeTarget func(context.Context) error, terminate func(context.Context, int) error, closeSocket func()) func(context.Context) error {
	return func(ctx context.Context) error {
		err := closeTarget(ctx)
		last, lockErr := guard.tryExclusive()
		if err == nil {
			err = lockErr
		}
		closeSocket()
		if last {
			if pid, ok := guard.readPID(); ok {
				if terr := terminate(ctx, pid); err == nil {
					err = terr
				}
			}
		}
		return err
	}
}

// remoteCloseOp builds the graceful close for a remote attach session. It
// closes this instance's target, then the websocket, and returns the close
// error. It never terminates the browser: the remote Chromium belongs to the
// user, and no pid or lock exists to terminate through. The target close runs
// under gracefulCloseTimeout, which a slow tunnel can miss, so teardownSession
// then falls back to a raw cancel and leaves an about:blank window on the
// remote browser.
func remoteCloseOp(closeTarget func(context.Context) error, closeSocket func()) func(context.Context) error {
	return func(ctx context.Context) error {
		err := closeTarget(ctx)
		closeSocket()
		return err
	}
}

// launchRemote attaches this engine to the running Chromium at url: it dials
// with sharedConnectTimeout, then creates this instance's own target with
// newInstanceTarget. It returns the target context, a raw cancel that cancels
// the target then the websocket, and the remoteCloseOp graceful close. It
// spawns nothing, takes no lock, and retries nothing, so a failure is reported
// once with the endpoint named.
func (e *ChromiumEngine) launchRemote(url string) (context.Context, context.CancelFunc, func(context.Context) error, error) {
	e.mu.Lock()
	connect := e.connectSharedOp
	rebuild := e.currentURL != ""
	closing := e.closing
	e.mu.Unlock()
	if connect == nil {
		connect = connectRemote
	}
	// The first launch fails fast on a bad endpoint. A rebuild follows a lost
	// connection, which over an ssh tunnel is the tunnel dropping, so it keeps
	// dialling until the endpoint returns, Close arrives, or the window ends.
	deadline := time.Now()
	if rebuild {
		deadline = deadline.Add(remoteReconnectTimeout)
	}
	var holder context.Context
	var closeSocket context.CancelFunc
	for {
		var err error
		holder, closeSocket, err = connect(context.Background(), url, sharedConnectTimeout)
		if err == nil {
			break
		}
		if !rebuild || time.Now().After(deadline) {
			return nil, nil, nil, err
		}
		select {
		case <-closing:
			return nil, nil, nil, err
		case <-time.After(remoteReconnectInterval):
		}
	}
	targetCtx, targetCancel, err := newInstanceTarget(holder)
	if err != nil {
		closeSocket()
		return nil, nil, nil, remoteError(url, err)
	}
	cancel, closeTarget := e.bindTargetSession(holder, targetCtx, targetCancel, closeSocket)
	return targetCtx, cancel, remoteCloseOp(closeTarget, closeSocket), nil
}

// remoteError wraps a remote attach failure so every error on that path names
// the endpoint and says that Nyala did not launch the browser.
func remoteError(url string, err error) error {
	return fmt.Errorf("attach to remote Chromium at %s (Nyala did not launch Chromium): %w", url, err)
}

// RemoteLostControls lists the launch-only controls that remote attach cannot
// apply, in a fixed order. The remote browser fixed each of them at its own
// start, so the matching Nyala flags and environment variables have no effect.
func RemoteLostControls() []string {
	return []string{
		"executable path (--browser, NYALA_BROWSER, CHROME_PATH)",
		"profile directory and lock",
		"window-size",
		"force-device-scale-factor",
		"headless",
		"enable-gpu and enable-unsafe-swiftshader",
		"audio unmute and autoplay-policy",
		"disable-frame-rate-limit",
		"proxy-server and proxy-bypass-list",
		"disable-smooth-scrolling",
		"keep-alive-for-test",
	}
}

// launch builds the session context through one of three branches. A set
// remoteURL takes launchRemote and attaches to a Chromium Nyala did not launch,
// with no executable resolution. Otherwise it resolves the executable from flag:
// a private engine (empty profileDir) takes launchPrivate and owns its Chromium
// through chromedp, and a persistent profile takes launchShared, one Chromium
// per profile, one target in its own window per engine. All three paths then
// fetch the window id, enable lifecycle events, and size the layout viewport
// and the captured surface together from the engine's cell geometry and scale.
// It stores the context, its cancel, the graceful close, and the window id on
// the engine.
func (e *ChromiumEngine) launch(flag string) error {
	e.mu.Lock()
	proxy := e.proxy
	proxyErr := e.proxyErr
	surfW, surfH := e.surfaceSize(e.cols, e.rows)
	forcing := e.backend.UsesTextOverlay()
	z := e.layoutScale()
	disableFrameRateLimit := e.disableFrameRateLimit
	disableNonProxiedUDP := e.disableNonProxiedUDP
	exclusiveProfile := e.exclusiveProfile
	remoteURL := e.remoteURL
	attachTargetID := e.attachTargetID
	e.mu.Unlock()
	if proxyErr != nil {
		return proxyErr
	}
	if attachTargetID != "" && (remoteURL != "" || exclusiveProfile) {
		return fmt.Errorf("engine: --target requires a shared persistent profile")
	}
	var (
		ctx           context.Context
		cancel        context.CancelFunc
		closeBrowser  func(context.Context) error
		isPrivateRoot bool
		err           error
	)
	// wrap names the remote endpoint on every session setup error after the
	// attach, so a raw CDP failure never hides which browser refused it.
	var wrap func(error) error
	if remoteURL != "" {
		wrap = func(err error) error { return remoteError(remoteURL, err) }
		if ctx, cancel, closeBrowser, err = e.launchRemote(remoteURL); err != nil {
			return err
		}
	} else {
		execPath, rerr := e.resolveBrowser(flag)
		if rerr != nil {
			return rerr
		}
		discovered := !explicitBrowser(flag)
		wrap = func(err error) error { return managedBrowserError(execPath, discovered, err) }
		e.mu.Lock()
		profileDir := e.profileDir
		e.mu.Unlock()
		cfg := allocatorConfig{
			execPath:              execPath,
			profileDir:            profileDir,
			surfaceWidth:          surfW,
			surfaceHeight:         surfH,
			scale:                 z,
			proxy:                 proxy,
			enableGPU:             true,
			enableAudio:           audioAvailable(),
			disableFrameRateLimit: disableFrameRateLimit,
			disableNonProxiedUDP:  disableNonProxiedUDP,
			exclusiveProfile:      exclusiveProfile,
		}
		if profileDir == "" {
			if attachTargetID != "" {
				return fmt.Errorf("engine: --target requires a shared persistent profile")
			}
			ctx, cancel, closeBrowser = launchPrivate(cfg)
			isPrivateRoot = true
		} else if ctx, cancel, closeBrowser, err = e.launchShared(cfg); err != nil {
			return wrap(err)
		}
	}
	e.mu.Lock()
	e.ctx = ctx
	e.closeBrowserOp = closeBrowser
	e.cancel = cancel
	if isPrivateRoot {
		e.browserCtx = ctx
		e.browserCancel = cancel
		e.initialTabCancel = nil
	}
	browserCtx := e.browserCtx
	targetCancel := e.initialTabCancel
	e.initialTabCancel = nil
	launchURL := e.url
	e.mu.Unlock()
	// Fetch the window id once per session so SetContentsSize can size the captured
	// surface here and on every restart. GetWindowForTarget runs through chromedp.Run
	// so it gets the target executor context.
	var windowID browser.WindowID
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(runCtx context.Context) error {
		id, _, gerr := browser.GetWindowForTarget().Do(runCtx)
		windowID = id
		return gerr
	})); err != nil {
		e.teardownSession()
		return wrap(err)
	}
	var tabID target.ID
	if tc := chromedp.FromContext(ctx); tc != nil && tc.Target != nil {
		tabID = tc.Target.TargetID
	}
	if bc := chromedp.FromContext(browserCtx); bc != nil && bc.Browser != nil {
		if err := target.SetDiscoverTargets(true).Do(cdp.WithExecutor(browserCtx, bc.Browser)); err != nil {
			e.teardownSession()
			return wrap(err)
		}
	}
	tab0 := newTabEntry(ctx, tabID, "", targetCancel, isPrivateRoot, launchURL)
	tab0.windowID = windowID
	e.mu.Lock()
	e.windowID = windowID
	e.lifecycle = tab0.lifecycle
	e.tabs = []*tabEntry{tab0}
	e.tabByID = map[target.ID]*tabEntry{tabID: tab0}
	e.activeTabID = tabID
	e.mu.Unlock()
	if attachTargetID == "" {
		if err := enableLifecycle(ctx); err != nil {
			e.teardownSession()
			return wrap(err)
		}
		// Force the page onto the monospace grid only for the block backend, which folds
		// the crisp text overlay onto its cell grid. The graphics backends draw the
		// bitmap alone, so forcing the font would distort a page they render faithfully.
		if forcing {
			if err := e.injectFontStylesheet(ctx); err != nil {
				e.teardownSession()
				return wrap(err)
			}
			// Register the layout-shift observer and its binding on the block backend, so a
			// reflow after the last navigation, resize, scroll, or networkAlmostIdle trigger
			// re-decodes the text and the overlay tracks the final layout. It shares
			// syncFontForcing's enable path, so a cycle away and back reconciles it with the
			// font forcing. A CDP miss degrades the trigger rather than the launch.
			e.enableLayoutShift(ctx)
		}
	}
	if err := applySizing(ctx, windowID, surfW, surfH, z); err != nil {
		e.teardownSession()
		return wrap(err)
	}
	e.mu.Lock()
	e.sizedSurfaceW, e.sizedSurfaceH, e.sizedScale = surfW, surfH, z
	tab0.sizedSurfaceW, tab0.sizedSurfaceH, tab0.sizedScale = surfW, surfH, z
	e.mu.Unlock()
	if err := enableProxyAuth(ctx, proxy); err != nil {
		e.teardownSession()
		return wrap(err)
	}
	return nil
}

// proxyAuthActionKind names the CDP call the auth listener runs for one event.
// It lets the pure proxyAuthAction decision be asserted in a unit test without a
// browser; the listener maps each kind to the matching fetch command.
type proxyAuthActionKind int

const (
	// proxyAuthNone means the event is not one the listener answers; do nothing.
	proxyAuthNone proxyAuthActionKind = iota
	// proxyAuthContinueWithAuth means answer Fetch.continueWithAuth with Resp.
	proxyAuthContinueWithAuth
	// proxyAuthContinueRequest means answer Fetch.continueRequest to drain the
	// pause that Fetch enablement created.
	proxyAuthContinueRequest
)

// proxyAuthAction describes the single CDP call the auth listener should run for
// one Fetch event. Kind selects the call; RequestID targets it; Resp carries the
// AuthChallengeResponse for the continueWithAuth arm and is nil otherwise.
type proxyAuthAction struct {
	Kind      proxyAuthActionKind
	RequestID fetch.RequestID
	Resp      *fetch.AuthChallengeResponse
}

// proxyAuthDecision is the pure decision the auth listener runs for one Fetch
// event. Given the event, the per-session answered-id set, and the proxy config,
// it returns the CDP action to run and records the request id in answered so a
// repeat challenge for the same request is answered Default instead of looping.
// It runs no CDP itself: the listener owns chromedp.Run. Keeping the decision
// pure lets it be driven with synthesised events in a unit test.
//
// An EventAuthRequired from a Proxy source is answered ProvideCredentials with
// the parsed user and password the first time, then Default on any repeat for
// that request id. A challenge from any other source is answered Default, since
// only proxy auth is in scope; Chromium's net stack handles the rest. An
// EventRequestPaused is continued unchanged to drain the pause that enabling
// Fetch with handleAuthRequests creates. Any other event yields a no-op.
func proxyAuthDecision(ev any, answered map[fetch.RequestID]bool, cfg ProxyConfig) proxyAuthAction {
	switch e := ev.(type) {
	case *fetch.EventAuthRequired:
		resp := &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseDefault}
		if !answered[e.RequestID] && e.AuthChallenge != nil && e.AuthChallenge.Source == fetch.AuthChallengeSourceProxy {
			resp = &fetch.AuthChallengeResponse{
				Response: fetch.AuthChallengeResponseResponseProvideCredentials,
				Username: cfg.User,
				Password: cfg.Password,
			}
		}
		answered[e.RequestID] = true
		return proxyAuthAction{Kind: proxyAuthContinueWithAuth, RequestID: e.RequestID, Resp: resp}
	case *fetch.EventRequestPaused:
		return proxyAuthAction{Kind: proxyAuthContinueRequest, RequestID: e.RequestID}
	default:
		return proxyAuthAction{Kind: proxyAuthNone}
	}
}

// enableProxyAuth enables the Fetch domain with handleAuthRequests and registers
// a ListenTarget handler that answers proxy auth challenges over CDP. It is a
// no-op when the parsed config carries no credentials, so the credential-free
// and no-proxy paths register no listener and call no fetch.Enable, and pay zero
// per-request Fetch cost. With credentials it mirrors the watchCrash listener:
// the answered-id set is created per session here (not a shared engine field), so
// a rebuild that re-runs launch resets it. The listener runs its CDP call in a
// goroutine and never holds e.mu across chromedp.Run.
func enableProxyAuth(ctx context.Context, cfg ProxyConfig) error {
	if !cfg.HasCredentials {
		return nil
	}
	// fetch.Enable with no RequestPattern set pauses every request, not just the
	// ones carrying an auth challenge. That blanket pause is load-bearing: the
	// listener's proxyAuthContinueRequest arm continues each paused request
	// unchanged, so the no-pattern enable plus the continue drain keeps traffic
	// flowing while answering proxy auth. Narrowing the patterns would skip the
	// drain but also risk missing an auth challenge, so the blanket enable stays.
	if err := chromedp.Run(ctx, fetch.Enable().WithHandleAuthRequests(true)); err != nil {
		return err
	}
	answered := make(map[fetch.RequestID]bool)
	chromedp.ListenTarget(ctx, func(ev any) {
		action := proxyAuthDecision(ev, answered, cfg)
		switch action.Kind {
		case proxyAuthContinueWithAuth:
			go func() { _ = chromedp.Run(ctx, fetch.ContinueWithAuth(action.RequestID, action.Resp)) }()
		case proxyAuthContinueRequest:
			go func() { _ = chromedp.Run(ctx, fetch.ContinueRequest(action.RequestID)) }()
		case proxyAuthNone:
		}
	})
	return nil
}
