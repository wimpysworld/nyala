package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultDarwinResolutionsSpec = "1280x720,1920x1200"
	darwinITerm2BundleID         = "com.googlecode.iterm2"
	darwinGhosttyBundleID        = "com.mitchellh.ghostty"
	darwinMenuBarHeight          = 25
	darwinTitleBarHeight         = 28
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

func buildLaunchScriptContent(workDir string, argv []string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("cd ")
	b.WriteString(shellQuote(workDir))
	b.WriteString(" || exit 1\n")
	for _, key := range []string{"PATH", "NYALA_BROWSER", "CHROME_PATH"} {
		if val := os.Getenv(key); val != "" {
			b.WriteString("export ")
			b.WriteString(key)
			b.WriteByte('=')
			b.WriteString(shellQuote(val))
			b.WriteByte('\n')
		}
	}
	b.WriteString("exec env -u TERM -u TERM_PROGRAM -u TERM_PROGRAM_VERSION -u KITTY_WINDOW_ID -u GHOSTTY_RESOURCES_DIR -u TMUX -u TMUX_PANE -u ZELLIJ -u ZELLIJ_SESSION_NAME -u ITERM_SESSION_ID -u LC_TERMINAL -u LC_TERMINAL_VERSION -u HERDR_ENV -u HERDR_PANE_ID")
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

// buildITerm2AppleScript uses iTerm2's bundle identifier so macOS resolves
// iTerm2's scripting dictionary regardless of whether the bundle is named
// iTerm.app or iTerm2.app or lives under ~/Applications.
func buildITerm2AppleScript(res resolution) string {
	return fmt.Sprintf(`on run argv
	set launchCmd to item 1 of argv
	tell application id %q
		activate
		set w to (create window with default profile command launchCmd)
		set bounds of w to {0, %d, %d, %d}
		return id of w
	end tell
end run
`, darwinITerm2BundleID, darwinMenuBarHeight, res.W, darwinMenuBarHeight+res.H+darwinTitleBarHeight)
}

func buildITerm2CloseAppleScript() string {
	return fmt.Sprintf(`on run argv
	set targetID to item 1 of argv
	tell application id %q
		try
			close (first window whose id is (targetID as integer))
		on error
			try
				close (first window whose id is targetID)
			end try
		end try
	end tell
end run
`, darwinITerm2BundleID)
}

// buildGhosttyLaunchAppleScript uses Ghostty 1.3+'s native AppleScript
// dictionary so macOS launches a new window without the `-e` confirmation modal.
func buildGhosttyLaunchAppleScript() string {
	return fmt.Sprintf(`on run argv
	set workDir to item 1 of argv
	set launchCmd to item 2 of argv
	tell application id %q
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
`, darwinGhosttyBundleID)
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
end tell
`, darwinMenuBarHeight, res.W, res.H+darwinTitleBarHeight)
}

func buildGhosttyCloseAppleScript() string {
	return fmt.Sprintf(`on run argv
	set targetID to item 1 of argv
	tell application id %q
		try
			close window (first window whose id is targetID)
		end try
	end tell
end run
`, darwinGhosttyBundleID)
}

func launchDarwinTerminal(ctx context.Context, termName string, res resolution, workDir string, childArgs []string, donePath string) error {
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		return fmt.Errorf("osascript not found: %w", err)
	}
	scriptPath, err := writeDarwinLaunchScript(filepath.Dir(donePath), workDir, childArgs)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(scriptPath) }()

	switch strings.ToLower(strings.TrimSpace(termName)) {
	case "iterm2":
		return launchDarwinITerm2(ctx, osascript, res, scriptPath, donePath)
	case "ghostty":
		return launchDarwinGhostty(ctx, osascript, res, workDir, scriptPath, donePath)
	default:
		return fmt.Errorf("unsupported macOS launcher terminal %q (supported: iterm2, ghostty, current)", termName)
	}
}

func launchDarwinITerm2(ctx context.Context, osascript string, res resolution, scriptPath, donePath string) error {
	//nolint:gosec // osascript is resolved via exec.LookPath
	out, err := exec.CommandContext(ctx, osascript, "-e", buildITerm2AppleScript(res), "--", scriptPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launch iTerm2 via osascript: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	winID := strings.TrimSpace(string(out))
	err = waitForDarwinDone(ctx, donePath)
	closeDarwinWindow(osascript, buildITerm2CloseAppleScript(), winID)
	return err
}

func launchDarwinGhostty(ctx context.Context, osascript string, res resolution, workDir, scriptPath, donePath string) error {
	//nolint:gosec // osascript is resolved via exec.LookPath
	out, err := exec.CommandContext(ctx, osascript, "-e", buildGhosttyLaunchAppleScript(), "--", workDir, scriptPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launch Ghostty via osascript: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	winID := strings.TrimSpace(string(out))

	// Resize the newly activated Ghostty window via System Events.
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	//nolint:gosec // osascript is resolved via exec.LookPath
	resizeOut, resizeErr := exec.CommandContext(rctx, osascript, "-e", buildGhosttyResizeAppleScript(res)).CombinedOutput()
	cancel()
	if resizeErr != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: Ghostty resize via System Events failed (grant Accessibility permission to your terminal): %s\n",
			strings.TrimSpace(string(resizeOut)))
	}

	err = waitForDarwinDone(ctx, donePath)
	closeDarwinWindow(osascript, buildGhosttyCloseAppleScript(), winID)
	return err
}

func waitForDarwinDone(ctx context.Context, donePath string) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info, statErr := os.Stat(donePath); statErr == nil && info.Size() > 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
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
