package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const defaultDarwinResolutionsSpec = "1280x720,1920x1200"

func defaultResolutionsForOS(goos string) string {
	if goos == "darwin" {
		return defaultDarwinResolutionsSpec
	}
	return defaultResolutionsSpec
}

func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func buildShellCommand(workDir string, argv []string) string {
	var b strings.Builder
	b.WriteString("cd ")
	b.WriteString(shellQuote(workDir))
	b.WriteString(" && exec env -u TERM_PROGRAM -u TERM_PROGRAM_VERSION -u KITTY_WINDOW_ID -u GHOSTTY_RESOURCES_DIR -u TMUX -u TMUX_PANE -u ZELLIJ -u HERDR_ENV -u HERDR_PANE_ID")
	for _, a := range argv {
		b.WriteByte(' ')
		b.WriteString(shellQuote(a))
	}
	return b.String()
}

func appleScriptQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func buildITerm2AppleScript(res resolution, shellCmd string) string {
	// Leave 25 pt for the macOS menu bar and 28 pt for iTerm2's window title bar.
	const menuBarY = 25
	const titleBarH = 28
	return fmt.Sprintf(`tell application "iTerm2"
	activate
	set w to (create window with default profile command %s)
	set bounds of w to {0, %d, %d, %d}
	return id of w
end tell
`, appleScriptQuote(shellCmd), menuBarY, res.W, menuBarY+res.H+titleBarH)
}

func buildGhosttyResizeAppleScript(title string, res resolution) string {
	const menuBarY = 25
	return fmt.Sprintf(`tell application "System Events"
	repeat 60 times
		if exists process "Ghostty" then
			tell process "Ghostty"
				repeat with w in windows
					if name of w is %s then
						set position of w to {0, %d}
						set size of w to {%d, %d}
						return "ok"
					end if
				end repeat
			end tell
		end if
		delay 0.05
	end repeat
end tell
`, appleScriptQuote(title), menuBarY, res.W, res.H)
}

func resolveDarwinGhosttyBin() (string, error) {
	if p, err := exec.LookPath("ghostty"); err == nil {
		return p, nil
	}
	const appBin = "/Applications/Ghostty.app/Contents/MacOS/ghostty"
	if _, err := os.Stat(appBin); err == nil {
		return appBin, nil
	}
	return "", fmt.Errorf("ghostty not found in PATH or %s", appBin)
}

func launchDarwinTerminal(ctx context.Context, termName string, res resolution, workDir string, childEnv, childArgs []string, donePath string) error {
	switch strings.ToLower(strings.TrimSpace(termName)) {
	case "iterm2":
		return launchDarwinITerm2(ctx, res, workDir, childArgs, donePath)
	case "ghostty":
		return launchDarwinGhostty(ctx, res, workDir, childEnv, childArgs)
	default:
		return fmt.Errorf("unsupported macOS launcher terminal %q (supported: iterm2, ghostty, current)", termName)
	}
}

func launchDarwinITerm2(ctx context.Context, res resolution, workDir string, childArgs []string, donePath string) error {
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		return fmt.Errorf("osascript not found: %w", err)
	}
	script := buildITerm2AppleScript(res, buildShellCommand(workDir, childArgs))
	//nolint:gosec // osascript is resolved via exec.LookPath
	out, err := exec.CommandContext(ctx, osascript, "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launch iTerm2 via osascript: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	winID := strings.TrimSpace(string(out))

	// Wait until the child writes donePath (written on both success and failure).
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info, statErr := os.Stat(donePath); statErr == nil && info.Size() > 0 {
			break
		}
		select {
		case <-ctx.Done():
			closeDarwinITerm2Window(osascript, winID)
			return ctx.Err()
		case <-ticker.C:
		}
	}
	closeDarwinITerm2Window(osascript, winID)
	return nil
}

func closeDarwinITerm2Window(osascript, winID string) {
	if winID == "" {
		return
	}
	tctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	closeScript := fmt.Sprintf(`tell application "iTerm2"
	try
		close (first window whose id is %s)
	end try
end tell`, winID)
	//nolint:gosec // osascript is resolved via exec.LookPath
	_ = exec.CommandContext(tctx, osascript, "-e", closeScript).Run()
}

func launchDarwinGhostty(ctx context.Context, res resolution, workDir string, childEnv, childArgs []string) error {
	bin, err := resolveDarwinGhosttyBin()
	if err != nil {
		return err
	}
	appID := benchAppID(res)
	args := append([]string{
		"--title=" + appID,
		"--working-directory=" + workDir,
		"--window-decoration=none",
		"--background-opacity=1",
		"--window-padding-x=0",
		"--window-padding-y=0",
		"--custom-shader=",
		"--confirm-close-surface=false",
		"-e",
	}, childArgs...)

	//nolint:gosec // bin is resolved from PATH or /Applications/Ghostty.app
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = workDir
	cmd.Env = childEnv
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start Ghostty: %w", err)
	}

	// Position and size the launched Ghostty window via System Events once mapped.
	resizeDone := make(chan struct{})
	go func() {
		defer close(resizeDone)
		osascript, err := exec.LookPath("osascript")
		if err != nil {
			return
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		//nolint:gosec // osascript is resolved via exec.LookPath
		_ = exec.CommandContext(rctx, osascript, "-e", buildGhosttyResizeAppleScript(appID, res)).Run()
	}()

	waitErr := cmd.Wait()
	<-resizeDone
	return waitErr
}
