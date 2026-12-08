package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDarwinResolutionsSpec = "1280x720,1920x1200"
	darwinITerm2BundleID         = "com.googlecode.iterm2"
	darwinGhosttyBundleID        = "com.mitchellh.ghostty"
	darwinAlacrittyBundleID      = "org.alacritty"
	darwinMenuBarHeight          = 25
	darwinTitleBarHeight         = 28
	darwinLSRegisterPath         = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	darwinPlistBuddyPath         = "/usr/libexec/PlistBuddy"
)

func defaultResolutionsForOS(goos string) string {
	if goos == "darwin" {
		return defaultDarwinResolutionsSpec
	}
	return defaultResolutionsSpec
}

func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func darwinAppSearchDirs() []string {
	dirs := []string{
		"/Applications",
		"/Applications/Nix Apps",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs,
			filepath.Join(home, "Applications"),
			filepath.Join(home, "Applications", "Home Manager Apps"),
			filepath.Join(home, "Applications", "Home Manager Trampolines"),
			filepath.Join(home, ".nix-profile", "Applications"),
			filepath.Join(home, ".local", "state", "nix", "profiles", "home-manager", "home-path", "Applications"),
		)
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		dirs = append(dirs, filepath.Join("/etc/profiles/per-user", u.Username, "Applications"))
	}
	return dirs
}

// resolveDarwinAppBundle finds the real .app bundle directory on disk
// (resolving Nix / Home Manager symlinks so AppleScript can read its .sdef
// directly even when LaunchServices has not indexed Home Manager Apps).
func resolveDarwinAppBundle(bundleID string, names []string) (string, error) {
	dirs := darwinAppSearchDirs()
	for _, dir := range dirs {
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			resolved, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				continue
			}
			if st, err := os.Stat(filepath.Join(resolved, "Contents", "Info.plist")); err == nil && !st.IsDir() {
				return resolved, nil
			}
		}
	}
	if mdfind, err := exec.LookPath("mdfind"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		//nolint:gosec // mdfind is resolved via exec.LookPath; bundleID is a package constant
		out, err := exec.CommandContext(ctx, mdfind, fmt.Sprintf("kMDItemCFBundleIdentifier == '%s'", bundleID)).Output()
		cancel()
		if err == nil {
			for line := range strings.SplitSeq(string(out), "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasSuffix(line, ".app") {
					continue
				}
				resolved, err := filepath.EvalSymlinks(line)
				if err != nil {
					resolved = line
				}
				if st, err := os.Stat(filepath.Join(resolved, "Contents", "Info.plist")); err == nil && !st.IsDir() {
					return resolved, nil
				}
			}
		}
	}
	return "", fmt.Errorf("macOS app %s (%s) not found in %s",
		bundleID, strings.Join(names, ", "), strings.Join(dirs, ", "))
}

func resolveDarwinTerminalApp(termName string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(termName)) {
	case "iterm2":
		return resolveDarwinAppBundle(darwinITerm2BundleID, []string{"iTerm2.app", "iTerm.app"})
	case "ghostty":
		return resolveDarwinAppBundle(darwinGhosttyBundleID, []string{"Ghostty.app"})
	case "alacritty":
		if appPath, err := resolveDarwinAppBundle(darwinAlacrittyBundleID, []string{"Alacritty.app"}); err == nil {
			binPath := filepath.Join(appPath, "Contents", "MacOS", "alacritty")
			if st, statErr := os.Stat(binPath); statErr == nil && !st.IsDir() {
				return binPath, nil
			}
		}
		if binPath, err := exec.LookPath("alacritty"); err == nil {
			return binPath, nil
		}
		return "", fmt.Errorf("macOS Alacritty not found (checked Alacritty.app and PATH)")
	default:
		return "", fmt.Errorf("unsupported macOS launcher terminal %q (supported: iterm2, ghostty, alacritty, current)", termName)
	}
}

func darwinITerm2SupportsKitty() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	appPath, err := resolveDarwinTerminalApp("iterm2")
	if err != nil {
		return false
	}
	return versionAtLeast(readDarwinAppVersion(appPath), 3, 7, 3)
}

func readDarwinAppVersion(appPath string) string {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	if _, err := os.Stat(darwinPlistBuddyPath); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	//nolint:gosec // darwinPlistBuddyPath is a fixed macOS system path
	out, err := exec.CommandContext(ctx, darwinPlistBuddyPath, "-c", "Print :CFBundleShortVersionString", plistPath).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func versionAtLeast(version string, wantMajor, wantMinor, wantPatch int) bool {
	v := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(version)), "v")
	if v == "" {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	parseLeadingInt := func(s string) (int, bool) {
		end := 0
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == 0 {
			return 0, false
		}
		n, err := strconv.Atoi(s[:end])
		return n, err == nil
	}
	major, ok := parseLeadingInt(parts[0])
	if !ok {
		return false
	}
	minor, ok := parseLeadingInt(parts[1])
	if !ok {
		return false
	}
	patch := 0
	if len(parts) >= 3 {
		patch, ok = parseLeadingInt(parts[2])
		if !ok {
			return false
		}
	}
	if major != wantMajor {
		return major > wantMajor
	}
	if minor != wantMinor {
		return minor > wantMinor
	}
	return patch >= wantPatch
}

func registerDarwinApp(ctx context.Context, appPath string) {
	if _, err := os.Stat(darwinLSRegisterPath); err != nil {
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	//nolint:gosec // darwinLSRegisterPath is a fixed macOS system path
	_ = exec.CommandContext(tctx, darwinLSRegisterPath, "-f", appPath).Run()
}

func buildLaunchScriptContent(workDir string, argv []string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("cd ")
	b.WriteString(shellQuote(workDir))
	b.WriteString(" || exit 1\n")
	envVals := map[string]string{}
	for _, kv := range os.Environ() {
		key, val, ok := strings.Cut(kv, "=")
		if !ok || val == "" {
			continue
		}
		if key == "NYALA_REMOTE_DEBUGGING_URL" {
			continue
		}
		if key != "PATH" && key != "CHROME_PATH" && key != "XDG_DATA_HOME" && !strings.HasPrefix(key, "NYALA_") {
			continue
		}
		if strings.ContainsFunc(key, func(r rune) bool {
			return (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_'
		}) {
			continue
		}
		envVals[key] = val
	}
	for _, key := range slices.Sorted(maps.Keys(envVals)) {
		b.WriteString("export ")
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(shellQuote(envVals[key]))
		b.WriteByte('\n')
	}
	// Strip outer multiplexer markers and remote-attach mode selection (bench
	// runs always pass --private); keep TERM, TERM_PROGRAM, ITERM_SESSION_ID,
	// LC_TERMINAL, and GHOSTTY_* set by the newly spawned macOS terminal window.
	b.WriteString("exec env -u TMUX -u TMUX_PANE -u ZELLIJ -u ZELLIJ_SESSION_NAME -u STY -u HERDR_ENV -u HERDR_PANE_ID -u NYALA_REMOTE_DEBUGGING_URL")
	for _, a := range argv {
		b.WriteByte(' ')
		b.WriteString(shellQuote(a))
	}
	b.WriteByte('\n')
	return b.String()
}

func writeDarwinLaunchScript(outDir, workDir string, argv []string) (string, error) {
	f, err := os.CreateTemp(outDir, "child-launch-*.sh")
	if err != nil {
		return "", fmt.Errorf("create launch script: %w", err)
	}
	path := f.Name()
	if _, err := f.WriteString(buildLaunchScriptContent(workDir, argv)); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write launch script: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close launch script: %w", err)
	}
	//nolint:gosec // launch script must be executable by iTerm2 / Ghostty
	if err := os.Chmod(path, 0o700); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("chmod launch script: %w", err)
	}
	return path, nil
}

// buildITerm2AppleScript addresses iTerm2 by its resolved .app bundle path so
// osascript reads iTerm2's scripting dictionary directly from disk even for
// Nix / Home Manager installed bundles.
func buildITerm2AppleScript(appPath string, res resolution) string {
	return fmt.Sprintf(`on run argv
	set launchCmd to item 1 of argv
	tell application %q
		activate
		set w to (create window with default profile command launchCmd)
		set bounds of w to {0, %d, %d, %d}
		return id of w
	end tell
end run
`, appPath, darwinMenuBarHeight, res.W, darwinMenuBarHeight+res.H+darwinTitleBarHeight)
}

func buildITerm2CloseAppleScript(appPath string) string {
	return fmt.Sprintf(`on run argv
	set targetID to item 1 of argv
	tell application %q
		try
			close (first window whose id is (targetID as integer))
		on error
			try
				close (first window whose id is targetID)
			end try
		end try
	end tell
end run
`, appPath)
}

// buildGhosttyLaunchAppleScript uses Ghostty 1.3+'s native AppleScript
// dictionary addressed by its resolved .app bundle path.
func buildGhosttyLaunchAppleScript(appPath string) string {
	return fmt.Sprintf(`on run argv
	set workDir to item 1 of argv
	set launchCmd to item 2 of argv
	tell application %q
		activate
		set cfg to new surface configuration
		set initial working directory of cfg to workDir
		set command of cfg to launchCmd
		set wait after command of cfg to false
		set win to new window with configuration cfg
		activate window win
		return id of win
	end tell
end run
`, appPath)
}

func buildGhosttyResizeAppleScript(res resolution) string {
	return fmt.Sprintf(`tell application "System Events"
	repeat 40 times
		if exists process "Ghostty" then
			tell process "Ghostty"
				if (count of windows) > 0 then
					set position of front window to {0, %d}
					set size of front window to {%d, %d}
					return "ok"
				end if
			end tell
		end if
		delay 0.05
	end repeat
	return "not-found"
end tell
`, darwinMenuBarHeight, res.W, res.H+darwinTitleBarHeight)
}

func buildGhosttyCloseAppleScript(appPath string) string {
	return fmt.Sprintf(`on run argv
	set targetID to item 1 of argv
	tell application %q
		try
			close window (first window whose id is targetID)
		end try
	end tell
end run
`, appPath)
}

func buildAlacrittyResizeAppleScript(res resolution) string {
	return fmt.Sprintf(`tell application "System Events"
	repeat 60 times
		repeat with procName in {"Alacritty", "alacritty"}
			if exists process procName then
				tell process procName
					if (count of windows) > 0 then
						set frontmost to true
						set position of front window to {0, %d}
						set size of front window to {%d, %d}
						return "ok"
					end if
				end tell
			end if
		end repeat
		delay 0.05
	end repeat
	return "not-found"
end tell
`, darwinMenuBarHeight, res.W, res.H+darwinTitleBarHeight)
}

func launchDarwinTerminal(ctx context.Context, termName, appPath string, res resolution, workDir string, childArgs []string, donePath string, waitTimeout time.Duration) error {
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		return fmt.Errorf("osascript not found: %w", err)
	}
	scriptPath, err := writeDarwinLaunchScript(filepath.Dir(donePath), workDir, childArgs)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(scriptPath) }()

	if strings.HasSuffix(appPath, ".app") {
		registerDarwinApp(ctx, appPath)
	}

	switch strings.ToLower(strings.TrimSpace(termName)) {
	case "iterm2":
		return launchDarwinITerm2(ctx, osascript, appPath, res, scriptPath, donePath, waitTimeout)
	case "ghostty":
		return launchDarwinGhostty(ctx, osascript, appPath, res, workDir, scriptPath, donePath, waitTimeout)
	case "alacritty":
		return launchDarwinAlacritty(ctx, osascript, appPath, res, workDir, scriptPath, donePath, waitTimeout)
	default:
		return fmt.Errorf("unsupported macOS launcher terminal %q (supported: iterm2, ghostty, alacritty, current)", termName)
	}
}

func launchDarwinITerm2(ctx context.Context, osascript, appPath string, res resolution, scriptPath, donePath string, waitTimeout time.Duration) error {
	//nolint:gosec // osascript is resolved via exec.LookPath
	out, err := exec.CommandContext(ctx, osascript, "-e", buildITerm2AppleScript(appPath, res), "--", scriptPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launch iTerm2 (%s) via osascript: %w (%s)", appPath, err, strings.TrimSpace(string(out)))
	}
	winID := strings.TrimSpace(string(out))
	err = waitForDarwinDone(ctx, donePath, waitTimeout)
	closeDarwinWindow(osascript, buildITerm2CloseAppleScript(appPath), winID)
	return err
}

func launchDarwinGhostty(ctx context.Context, osascript, appPath string, res resolution, workDir, scriptPath, donePath string, waitTimeout time.Duration) error {
	//nolint:gosec // osascript is resolved via exec.LookPath
	out, err := exec.CommandContext(ctx, osascript, "-e", buildGhosttyLaunchAppleScript(appPath), "--", workDir, scriptPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launch Ghostty (%s) via osascript: %w (%s)", appPath, err, strings.TrimSpace(string(out)))
	}
	winID := strings.TrimSpace(string(out))

	// Resize the newly activated Ghostty window via System Events.
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	//nolint:gosec // osascript is resolved via exec.LookPath
	resizeOut, resizeErr := exec.CommandContext(rctx, osascript, "-e", buildGhosttyResizeAppleScript(res)).CombinedOutput()
	cancel()
	resizeResult := strings.TrimSpace(string(resizeOut))
	if resizeErr != nil || resizeResult != "ok" {
		fmt.Fprintf(os.Stderr, "  WARNING: Ghostty resize via System Events failed (grant Accessibility permission to your terminal): %s\n",
			resizeResult)
	}

	err = waitForDarwinDone(ctx, donePath, waitTimeout)
	closeDarwinWindow(osascript, buildGhosttyCloseAppleScript(appPath), winID)
	return err
}

func launchDarwinAlacritty(ctx context.Context, osascript, binPath string, res resolution, workDir, scriptPath, donePath string, waitTimeout time.Duration) error {
	args := []string{
		"--working-directory", workDir,
		"-o", "window.opacity=1.0",
		"-o", "window.padding.x=0",
		"-o", "window.padding.y=0",
		"-e", scriptPath,
	}
	//nolint:gosec // binPath is resolved by resolveDarwinTerminalApp
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = workDir
	cmd.Env = cleanTerminalEnv(os.Environ())
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch Alacritty (%s): %w", binPath, err)
	}

	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	//nolint:gosec // osascript is resolved via exec.LookPath
	resizeOut, resizeErr := exec.CommandContext(rctx, osascript, "-e", buildAlacrittyResizeAppleScript(res)).CombinedOutput()
	cancel()
	resizeResult := strings.TrimSpace(string(resizeOut))
	if resizeErr != nil || resizeResult != "ok" {
		fmt.Fprintf(os.Stderr, "  WARNING: Alacritty resize via System Events failed (grant Accessibility permission to your terminal): %s\n",
			resizeResult)
	}

	var waitErr error
	waitDone := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(waitDone)
	}()

	var doneErr error
	doneReady := make(chan struct{})
	doneCtx, cancelDone := context.WithCancel(ctx)
	defer cancelDone()
	go func() {
		doneErr = waitForDarwinDone(doneCtx, donePath, waitTimeout)
		close(doneReady)
	}()

	select {
	case <-doneReady:
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-waitDone
		}
		return doneErr
	case <-waitDone:
		cancelDone()
		<-doneReady
		if info, err := os.Stat(donePath); err == nil && info.Size() > 0 {
			return nil
		}
		if waitErr != nil {
			return fmt.Errorf("alacritty exited before child finished: %w", waitErr)
		}
		return errors.New("alacritty exited cleanly before child finished")
	}
}

func waitForDarwinDone(ctx context.Context, donePath string, timeout time.Duration) error {
	isDone := func() bool {
		info, err := os.Stat(donePath)
		return err == nil && info.Size() > 0
	}
	if isDone() {
		return nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			if isDone() {
				return nil
			}
			return fmt.Errorf("timed out after %s waiting for macOS benchmark window to finish", timeout)
		case <-ticker.C:
			if isDone() {
				return nil
			}
		}
	}
}

func closeDarwinWindow(osascript, closeScript, winID string) {
	if winID == "" {
		return
	}
	tctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	//nolint:gosec // osascript is resolved via exec.LookPath
	_ = exec.CommandContext(tctx, osascript, "-e", closeScript, "--", winID).Run()
}
