package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	defaultDarwinResolutionsSpec = "1280x720,1920x1200"
	darwinITerm2BundleID         = "com.googlecode.iterm2"
	darwinGhosttyBundleID        = "com.mitchellh.ghostty"
	darwinMenuBarHeight          = 25
	darwinTitleBarHeight         = 28
	darwinLSRegisterPath         = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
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
	default:
		return "", fmt.Errorf("unsupported macOS launcher terminal %q (supported: iterm2, ghostty, current)", termName)
	}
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

	registerDarwinApp(ctx, appPath)

	switch strings.ToLower(strings.TrimSpace(termName)) {
	case "iterm2":
		return launchDarwinITerm2(ctx, osascript, appPath, res, scriptPath, donePath, waitTimeout)
	case "ghostty":
		return launchDarwinGhostty(ctx, osascript, appPath, res, workDir, scriptPath, donePath, waitTimeout)
	default:
		return fmt.Errorf("unsupported macOS launcher terminal %q (supported: iterm2, ghostty, current)", termName)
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
