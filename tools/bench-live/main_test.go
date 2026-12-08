package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseFPSLine(t *testing.T) {
	line := `nyala fps: warmup_ms=516 in_frames=2609 in_mean=67.4 in_min=8.3 in_max=777.1 in_median=73.2 in_worst_gap_ms=121.2 in_decode_mean_ms=16.7 in_decode_max_ms=22.4 in_decode_drops=0 in_decode_latest_error="" out_frames=2511 wall=38.67s out_mean=64.9 out_median=75.1 out_min=8.0 out_max=169.1 out_worst_gap_ms=125.0 out_encode_mean_ms=1.1 out_encode_max_ms=7.1 out_write_mean_ms=0.0 out_write_max_ms=0.1 ack_rtt_mean_ms=1.3 ack_rtt_max_ms=12.6 out_bytes=1193743 out_bytes_per_s=30867.3`
	got, err := parseFPSLine(line)
	if err != nil {
		t.Fatalf("parseFPSLine() error = %v", err)
	}
	if got.WarmupMS != 516 || got.InFrames != 2609 || got.OutFrames != 2511 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if got.OutMeanFPS != 64.9 || got.OutMedianFPS != 75.1 || got.OutEncodeMeanMS != 1.1 || got.WallSeconds != 38.67 {
		t.Fatalf("unexpected rates/timings: %+v", got)
	}
	if _, err := parseFPSLine("nyala fps: warmup_ms=unavailable"); err == nil {
		t.Fatal("expected error for warmup_ms=unavailable")
	}
}

func TestParseTerminalProbe(t *testing.T) {
	raw := []byte("\x1b[6;26;13t\x1bP>|kitty(0.49.1)\x1b\\\x1b[?62;c")
	xt, cw, ch := parseTerminalProbe(raw)
	if xt != "kitty(0.49.1)" || cw != 13 || ch != 26 {
		t.Fatalf("parseTerminalProbe() = (%q, %d, %d), want (kitty(0.49.1), 13, 26)", xt, cw, ch)
	}
}

func TestParseMaxSixelFactor(t *testing.T) {
	log := "nyala timing: sixel direct frame_bytes=36362 downscale_factor=1\n" +
		"nyala timing: sixel direct frame_bytes=3276120 downscale_factor=1.25\n" +
		"nyala timing: sixel direct frame_bytes=2100000 downscale_factor=1.5\n"
	if got := parseMaxSixelFactor(log); got != 1.5 {
		t.Fatalf("parseMaxSixelFactor() = %g, want 1.5", got)
	}
}

func TestResolveWorkload(t *testing.T) {
	target, name, err := resolveWorkload("")
	if err != nil || name != "aquarium" || !strings.Contains(target, "webglsamples.org") {
		t.Fatalf("resolveWorkload(default) = (%q, %q, %v)", target, name, err)
	}
	target, name, err = resolveWorkload("aquarium")
	if err != nil || name != "aquarium" || !strings.Contains(target, "webglsamples.org") {
		t.Fatalf("resolveWorkload(aquarium) = (%q, %q, %v)", target, name, err)
	}
	abs, name, err := resolveWorkload("https://example.com")
	if err != nil || name != "https://example.com" || abs != "https://example.com" {
		t.Fatalf("resolveWorkload(url) = (%q, %q, %v)", abs, name, err)
	}
}

func TestResolveTerminalMatrix(t *testing.T) {
	gotKitty := resolveTerminalMatrix("auto", "kitty", "linux")
	if strings.Join(gotKitty, ",") != "kitty,ghostty" {
		t.Fatalf("linux kitty matrix = %v, want [kitty ghostty]", gotKitty)
	}
	gotBlock := resolveTerminalMatrix("auto", "block", "linux")
	if strings.Join(gotBlock, ",") != "kitty,ghostty,alacritty" {
		t.Fatalf("linux block matrix = %v, want [kitty ghostty alacritty]", gotBlock)
	}
	gotSixel := resolveTerminalMatrix("auto", "sixel", "linux")
	if strings.Join(gotSixel, ",") != "alacritty" {
		t.Fatalf("linux sixel matrix = %v, want [alacritty]", gotSixel)
	}
	gotDarwinKitty := resolveTerminalMatrixWithDarwinKitty("auto", "kitty", "darwin", false)
	if strings.Join(gotDarwinKitty, ",") != "ghostty" {
		t.Fatalf("darwin kitty matrix (iTerm2 < 3.7.3) = %v, want [ghostty]", gotDarwinKitty)
	}
	gotDarwinKitty373 := resolveTerminalMatrixWithDarwinKitty("auto", "kitty", "darwin", true)
	if strings.Join(gotDarwinKitty373, ",") != "ghostty,iterm2" {
		t.Fatalf("darwin kitty matrix (iTerm2 >= 3.7.3) = %v, want [ghostty iterm2]", gotDarwinKitty373)
	}
	gotDarwinITerm := resolveTerminalMatrix("auto", "iterm2", "darwin")
	if strings.Join(gotDarwinITerm, ",") != "iterm2" {
		t.Fatalf("darwin iterm2 matrix = %v, want [iterm2]", gotDarwinITerm)
	}
	gotDarwinBlock := resolveTerminalMatrix("auto", "block", "darwin")
	if strings.Join(gotDarwinBlock, ",") != "iterm2,ghostty,alacritty" {
		t.Fatalf("darwin block matrix = %v, want [iterm2 ghostty alacritty]", gotDarwinBlock)
	}
	gotDarwinSixel := resolveTerminalMatrix("auto", "sixel", "darwin")
	if strings.Join(gotDarwinSixel, ",") != "iterm2,alacritty" {
		t.Fatalf("darwin sixel matrix = %v, want [iterm2 alacritty]", gotDarwinSixel)
	}
}

func TestTerminalCommandAndMangoRules(t *testing.T) {
	res := resolution{W: 1920, H: 1200}
	appID := benchAppID(res)
	if appID != "nyala.bench.r1920x1200" {
		t.Fatalf("benchAppID = %q, want nyala.bench.r1920x1200", appID)
	}
	bin, args, err := terminalCommand("ghostty", res, "/work/nyala", []string{"/bin/bench-live", "-child"})
	if err != nil || bin != "ghostty" {
		t.Fatalf("terminalCommand(ghostty) = (%q, %v, %v)", bin, args, err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--gtk-single-instance=false", "--class=nyala.bench.r1920x1200", "--working-directory=/work/nyala", "--custom-shader=", "--background-opacity=1", "--window-decoration=false"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("ghostty args missing %q: %s", want, joined)
		}
	}
	cleaned := cleanTerminalEnv([]string{"PATH=/usr/bin", "TERM_PROGRAM=ghostty", "GHOSTTY_RESOURCES_DIR=/tmp", "KITTY_WINDOW_ID=1", "HOME=/home/u"})
	if strings.Join(cleaned, ",") != "PATH=/usr/bin,HOME=/home/u" {
		t.Fatalf("cleanTerminalEnv = %v", cleaned)
	}
	rules := formatMangoRules([]resolution{{1280, 720}, {1920, 1200}})
	for _, want := range []string{"window_rule=is_floating:1,width:1280,height:720", "window_rule=is_floating:1,width:1920,height:1200", "no_border:1,no_shadow:1,no_blur:1,no_radius:1,no_animation:1", `app_id:^nyala\.bench\.r1920x1200$`} {
		if !strings.Contains(rules, want) {
			t.Fatalf("mango rules missing %q:\n%s", want, rules)
		}
	}
}

func TestBuildAllPlan(t *testing.T) {
	res := []resolution{{1280, 720}, {1920, 1200}, {2560, 1440}, {3440, 1440}}
	linuxPlan := buildAllPlan("linux", "auto", res, []string{"--backend=all"}, nil)
	if len(linuxPlan) != 24 {
		t.Fatalf("linux backend=all plan len = %d, want 24", len(linuxPlan))
	}
	for _, run := range linuxPlan {
		uncapped := isUncapped(run.ExtraFlags)
		if run.Backend == "sixel" && uncapped {
			t.Fatalf("sixel run must keep default 60 fps cap, got flags %v", run.ExtraFlags)
		}
		if (run.Backend == "kitty" || run.Backend == "block") && !uncapped {
			t.Fatalf("%s run must set --disable-frame-rate-limit, got flags %v", run.Backend, run.ExtraFlags)
		}
	}

	macRes := []resolution{{1280, 720}, {1920, 1200}}
	macPlan := buildAllPlanWithDarwinKitty("darwin", "auto", macRes, []string{"--backend=all"}, nil, false)
	if len(macPlan) != 14 {
		t.Fatalf("darwin backend=all plan len (iTerm2 < 3.7.3) = %d, want 14", len(macPlan))
	}
	for _, run := range macPlan {
		if run.Terminal != "iterm2" && run.Terminal != "ghostty" && run.Terminal != "alacritty" {
			t.Fatalf("unexpected darwin terminal %q in %+v", run.Terminal, run)
		}
		if run.Terminal == "iterm2" && run.Backend == "kitty" {
			t.Fatalf("darwin plan must exclude iTerm2 kitty when iTerm2 < 3.7.3")
		}
		uncapped := isUncapped(run.ExtraFlags)
		if run.Backend == "sixel" && uncapped {
			t.Fatalf("darwin sixel run must keep default 60 fps cap, got %v", run.ExtraFlags)
		}
		if run.Backend != "sixel" && !uncapped {
			t.Fatalf("darwin %s run must be uncapped, got %v", run.Backend, run.ExtraFlags)
		}
	}
	macPlan373 := buildAllPlanWithDarwinKitty("darwin", "auto", macRes, []string{"--backend=all"}, nil, true)
	if len(macPlan373) != 16 {
		t.Fatalf("darwin backend=all plan len (iTerm2 >= 3.7.3) = %d, want 16", len(macPlan373))
	}
	alacrittyResize := buildAlacrittyResizeAppleScript(resolution{1920, 1200})
	if !strings.Contains(alacrittyResize, `{"Alacritty", "alacritty"}`) || !strings.Contains(alacrittyResize, "{1920, 1228}") || !strings.Contains(alacrittyResize, `return "not-found"`) {
		t.Fatalf("unexpected Alacritty resize AppleScript:\n%s", alacrittyResize)
	}
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"3.6.10", false},
		{"3.7.2", false},
		{"3.7.3", true},
		{"3.7.10beta2", true},
		{"4.0", true},
		{"", false},
	} {
		if got := versionAtLeast(tc.v, 3, 7, 3); got != tc.want {
			t.Fatalf("versionAtLeast(%q, 3, 7, 3) = %v, want %v", tc.v, got, tc.want)
		}
	}
	itermScript := buildITerm2AppleScript("/nix/store/abc-iterm2/Applications/iTerm2.app", resolution{1920, 1200})
	if !strings.Contains(itermScript, `tell application "/nix/store/abc-iterm2/Applications/iTerm2.app"`) || !strings.Contains(itermScript, "{0, 25, 1920, 1253}") {
		t.Fatalf("unexpected iTerm2 AppleScript:\n%s", itermScript)
	}
	ghosttyLaunch := buildGhosttyLaunchAppleScript("/Applications/Ghostty.app")
	if !strings.Contains(ghosttyLaunch, `tell application "/Applications/Ghostty.app"`) || !strings.Contains(ghosttyLaunch, "new window with configuration cfg") {
		t.Fatalf("unexpected Ghostty launch AppleScript:\n%s", ghosttyLaunch)
	}
	ghosttyResize := buildGhosttyResizeAppleScript(resolution{1920, 1200})
	if !strings.Contains(ghosttyResize, `tell process "Ghostty"`) || !strings.Contains(ghosttyResize, "{1920, 1228}") || !strings.Contains(ghosttyResize, `return "not-found"`) {
		t.Fatalf("unexpected Ghostty resize AppleScript:\n%s", ghosttyResize)
	}
	launchSH := buildLaunchScriptContent("/tmp/work", []string{"/bin/bench-live", "-child"})
	if !strings.HasPrefix(launchSH, "#!/bin/sh\n") || !strings.Contains(launchSH, "exec env -u TMUX ") {
		t.Fatalf("unexpected launch script:\n%s", launchSH)
	}
	for _, keep := range []string{"-u TERM ", "-u TERM_PROGRAM ", "-u ITERM_SESSION_ID "} {
		if strings.Contains(launchSH, keep) {
			t.Fatalf("macOS launch script must not unset newly spawned terminal env (%s):\n%s", keep, launchSH)
		}
	}
}

func TestBuildLaunchScriptForwardsEnv(t *testing.T) {
	t.Setenv("NYALA_CELL_PX", "10x20")
	t.Setenv("NYALA_PROFILE", "/tmp/it's a profile")
	t.Setenv("NYALA_REMOTE_DEBUGGING_URL", "http://127.0.0.1:9222")
	t.Setenv("XDG_DATA_HOME", "/tmp/xdg-data")
	t.Setenv("CHROME_PATH", "/usr/bin/chromium")
	t.Setenv("UNRELATED_BENCH_VAR", "ignore-me")

	launchSH := buildLaunchScriptContent("/tmp/work", []string{"/bin/bench-live", "-child"})
	for _, want := range []string{
		"export CHROME_PATH='/usr/bin/chromium'\n",
		"export NYALA_CELL_PX='10x20'\n",
		`export NYALA_PROFILE='/tmp/it'\''s a profile'` + "\n",
		"export XDG_DATA_HOME='/tmp/xdg-data'\n",
		" -u NYALA_REMOTE_DEBUGGING_URL ",
	} {
		if !strings.Contains(launchSH, want) {
			t.Fatalf("launch script missing %q:\n%s", want, launchSH)
		}
	}
	if strings.Contains(launchSH, "export NYALA_REMOTE_DEBUGGING_URL=") || strings.Contains(launchSH, "http://127.0.0.1:9222") {
		t.Fatalf("launch script must not export NYALA_REMOTE_DEBUGGING_URL:\n%s", launchSH)
	}
	if strings.Contains(launchSH, "UNRELATED_BENCH_VAR") {
		t.Fatalf("launch script must not export unrelated env vars:\n%s", launchSH)
	}
}

func TestComputeMangoPlacement(t *testing.T) {
	mon := mangoMonitor{Name: "DP-1", Active: true, X: 0, Y: 0, Width: 3440, Height: 1440}

	tx, ty, needFloat, needOverlay, needResize := computeMangoPlacement(
		mangoClient{ID: 1, IsFloating: true, Width: 1280, Height: 720},
		mon,
		resolution{1280, 720},
	)
	if tx != 1080 || ty != 360 || needFloat || needOverlay || needResize {
		t.Fatalf("1280x720 exact match got (%d,%d float=%t overlay=%t resize=%t)", tx, ty, needFloat, needOverlay, needResize)
	}

	tx, ty, needFloat, needOverlay, needResize = computeMangoPlacement(
		mangoClient{ID: 2, IsFloating: true, Width: 2560, Height: 1250, X: 440, Y: 95},
		mon,
		resolution{2560, 1440},
	)
	if tx != 440 || ty != 0 || needFloat || !needOverlay || !needResize {
		t.Fatalf("2560x1440 clamped got (%d,%d float=%t overlay=%t resize=%t)", tx, ty, needFloat, needOverlay, needResize)
	}

	tx, ty, needFloat, needOverlay, needResize = computeMangoPlacement(
		mangoClient{ID: 3, IsFloating: true, Width: 3096, Height: 1250, X: 172, Y: 95},
		mon,
		resolution{3440, 1440},
	)
	if tx != 0 || ty != 0 || needFloat || !needOverlay || !needResize {
		t.Fatalf("3440x1440 clamped got (%d,%d float=%t overlay=%t resize=%t)", tx, ty, needFloat, needOverlay, needResize)
	}
}

func TestRunNyalaTimedWarmupTimeout(t *testing.T) {
	if os.Getenv("BENCH_LIVE_WARMUP_HELPER") == "1" {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		select {
		case <-sig:
			os.Exit(0)
		case <-time.After(5 * time.Second):
			os.Exit(2)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("runNyalaTimed requires Unix")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v", err)
	}
	t.Setenv("BENCH_LIVE_WARMUP_HELPER", "1")
	logPath := filepath.Join(t.TempDir(), "raw.log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile(%s) = %v", logPath, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err = runNyalaTimed(ctx, ttyPair{}, exe, []string{"-test.run=^TestRunNyalaTimedWarmupTimeout$"}, logPath, 50*time.Millisecond, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out after 50ms waiting for first frame") {
		t.Fatalf("runNyalaTimed() error = %v, want warmup timeout error", err)
	}
}

func TestRunNyalaTimedStripsRemoteDebuggingURL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runNyalaTimed requires Unix")
	}

	t.Setenv("NYALA_REMOTE_DEBUGGING_URL", "http://127.0.0.1:9222")
	logPath := filepath.Join(t.TempDir(), "raw.log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile(%s) = %v", logPath, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	args := []string{"-c", `test -z "${NYALA_REMOTE_DEBUGGING_URL+x}" && test "$NYALA_FPS_TIMING" = "1" && test "$NYALA_DEBUG_TIMING" = "1"`}
	if err := runNyalaTimed(ctx, ttyPair{}, "/bin/sh", args, logPath, 2*time.Second, 200*time.Millisecond); err != nil {
		t.Fatalf("runNyalaTimed() error = %v, want NYALA_REMOTE_DEBUGGING_URL stripped and timing vars set", err)
	}
}

func TestWaitForDarwinDoneTimeout(t *testing.T) {
	donePath := filepath.Join(t.TempDir(), "child-done")
	if err := os.WriteFile(donePath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile(%s) = %v", donePath, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	err := waitForDarwinDone(ctx, donePath, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out after 50ms waiting for macOS benchmark window to finish") {
		t.Fatalf("waitForDarwinDone() error = %v, want timeout error", err)
	}
}

func TestCheckExpectedGeometryForOS(t *testing.T) {
	// Cell-rounded macOS surfaces within 32x48px (such as iTerm2 scrollbar padding)
	// must not emit a geometry warning.
	if got := checkExpectedGeometryForOS(terminalInfo{CellW: 10, CellH: 20, SurfaceW: 1250, SurfaceH: 700}, resolution{W: 1280, H: 720}, "darwin"); got != "" {
		t.Fatalf("darwin within tolerance warning = %q, want empty", got)
	}
	// Larger macOS mismatches must not mention MangoWM or mmsg.
	gotDarwin := checkExpectedGeometryForOS(terminalInfo{CellW: 10, CellH: 20, SurfaceW: 800, SurfaceH: 600}, resolution{W: 1280, H: 720}, "darwin")
	if gotDarwin == "" || strings.Contains(gotDarwin, "MangoWM") || strings.Contains(gotDarwin, "mmsg") {
		t.Fatalf("darwin mismatch warning = %q, want macOS hint without MangoWM/mmsg", gotDarwin)
	}
	// Linux keeps the 24px width floor so 25-32px MangoWM mismatches still warn.
	gotLinux := checkExpectedGeometryForOS(terminalInfo{CellW: 10, CellH: 20, SurfaceW: 1252, SurfaceH: 720}, resolution{W: 1280, H: 720}, "linux")
	if gotLinux == "" || strings.Contains(gotLinux, "macOS") {
		t.Fatalf("linux 28px mismatch warning = %q, want MangoWM geometry warning", gotLinux)
	}
}

func TestRunNyalaTimedIncludesStderrOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runNyalaTimed requires Unix")
	}

	logPath := filepath.Join(t.TempDir(), "raw.log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile(%s) = %v", logPath, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	args := []string{"-c", `echo "fatal boom from nyala" >&2; exit 1`}
	err := runNyalaTimed(ctx, ttyPair{}, "/bin/sh", args, logPath, 2*time.Second, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "fatal boom from nyala") {
		t.Fatalf("runNyalaTimed() error = %v, want stderr message preserved", err)
	}
}
