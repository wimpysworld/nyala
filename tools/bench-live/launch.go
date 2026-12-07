package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const defaultResolutionsSpec = "1280x720,1920x1200,2560x1440,3440x1440"

type resolution struct {
	W int `json:"w"`
	H int `json:"h"`
}

func (r resolution) String() string {
	return fmt.Sprintf("%dx%d", r.W, r.H)
}

type suiteReport struct {
	TimestampUTC      string        `json:"timestamp_utc"`
	GitCommit         string        `json:"git_commit"`
	GitDirty          bool          `json:"git_dirty"`
	OS                string        `json:"os"`
	Arch              string        `json:"arch"`
	CPU               string        `json:"cpu"`
	GoVersion         string        `json:"go_version"`
	BrowserVersion    string        `json:"browser_version,omitempty"`
	Workload          string        `json:"workload"`
	BackendFlag       string        `json:"backend_flag"`
	CapMode           string        `json:"cap_mode"`
	DurationRequested string        `json:"duration_requested"`
	Terminals         []string      `json:"terminals"`
	Resolutions       []string      `json:"resolutions"`
	Runs              []benchReport `json:"runs"`
}

// benchAppID returns a GTK-valid Wayland app_id encoding the target pixel
// geometry so MangoWM window rules match each terminal and size deterministically.
func benchAppID(res resolution) string {
	return fmt.Sprintf("nyala.bench.r%dx%d", res.W, res.H)
}

func parseResolution(spec string) (resolution, error) {
	ws, hs, ok := strings.Cut(strings.ToLower(strings.TrimSpace(spec)), "x")
	if !ok {
		return resolution{}, fmt.Errorf("invalid resolution %q (want WxH)", spec)
	}
	w, errW := strconv.Atoi(ws)
	h, errH := strconv.Atoi(hs)
	if errW != nil || errH != nil || w < 320 || h < 200 {
		return resolution{}, fmt.Errorf("invalid resolution %q (want WxH >= 320x200)", spec)
	}
	return resolution{W: w, H: h}, nil
}

func parseResolutions(spec string) ([]resolution, error) {
	if strings.TrimSpace(spec) == "" {
		spec = defaultResolutionsSpec
	}
	var out []resolution
	for part := range strings.SplitSeq(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		res, err := parseResolution(part)
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no valid resolutions in %q", spec)
	}
	return out, nil
}

func resolveTerminalMatrix(terminalsSpec, backendFlag, goos string) []string {
	spec := strings.TrimSpace(terminalsSpec)
	if spec != "" && !strings.EqualFold(spec, "auto") {
		var out []string
		for part := range strings.SplitSeq(spec, ",") {
			if t := strings.ToLower(strings.TrimSpace(part)); t != "" {
				out = append(out, t)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if goos != "linux" {
		return []string{"current"}
	}
	switch strings.ToLower(strings.TrimSpace(backendFlag)) {
	case "kitty":
		return []string{"kitty", "ghostty"}
	case "block":
		return []string{"kitty", "ghostty", "alacritty"}
	case "sixel":
		return []string{"alacritty"}
	default:
		return []string{"current"}
	}
}

func terminalCommand(termName string, res resolution, workDir string, childArgs []string) (bin string, args []string, err error) {
	appID := benchAppID(res)
	switch strings.ToLower(strings.TrimSpace(termName)) {
	case "kitty":
		args = append([]string{
			"--app-id", appID,
			"--title", appID,
			"--single-instance=no",
			"--directory", workDir,
			"-o", "remember_window_size=no",
			"-o", fmt.Sprintf("initial_window_width=%d", res.W),
			"-o", fmt.Sprintf("initial_window_height=%d", res.H),
			"-o", "background_opacity=1.0",
			"-o", "window_padding_width=0",
			"-o", "hide_window_decorations=yes",
			"--",
		}, childArgs...)
		return "kitty", args, nil
	case "ghostty":
		args = append([]string{
			"--gtk-single-instance=false",
			"--class=" + appID,
			"--title=" + appID,
			"--working-directory=" + workDir,
			"--window-decoration=false",
			"--background-opacity=1",
			"--window-padding-x=0",
			"--window-padding-y=0",
			"--custom-shader=",
			"--confirm-close-surface=false",
			"-e",
		}, childArgs...)
		return "ghostty", args, nil
	case "alacritty":
		args = append([]string{
			"--class", appID,
			"--title", appID,
			"--working-directory", workDir,
			"-o", `window.decorations="None"`,
			"-o", "window.opacity=1.0",
			"-o", "window.padding.x=0",
			"-o", "window.padding.y=0",
			"-e",
		}, childArgs...)
		return "alacritty", args, nil
	default:
		return "", nil, fmt.Errorf("unsupported launcher terminal %q (supported: kitty, ghostty, alacritty, current)", termName)
	}
}

// cleanTerminalEnv strips inherited terminal and multiplexer markers so a
// launched terminal does not mis-identify itself as the outer terminal.
func cleanTerminalEnv(environ []string) []string {
	dropExact := map[string]bool{
		"TERM":                 true,
		"TERM_PROGRAM":         true,
		"TERM_PROGRAM_VERSION": true,
		"TMUX":                 true,
		"TMUX_PANE":            true,
		"ZELLIJ":               true,
		"ZELLIJ_SESSION_NAME":  true,
		"STY":                  true,
		"ITERM_SESSION_ID":     true,
		"LC_TERMINAL":          true,
		"LC_TERMINAL_VERSION":  true,
		"WEZTERM_PANE":         true,
		"WEZTERM_EXECUTABLE":   true,
	}
	dropPrefix := []string{"GHOSTTY_", "KITTY_", "ALACRITTY_", "HERDR_"}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || dropExact[k] {
			continue
		}
		skip := false
		for _, p := range dropPrefix {
			if strings.HasPrefix(k, p) {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, kv)
		}
	}
	return out
}

func checkExpectedGeometry(info terminalInfo, expect resolution) string {
	if expect.W <= 0 || expect.H <= 0 {
		return ""
	}
	tolW := max(info.CellW, 24)
	tolH := max(info.CellH, 48)
	dw := info.SurfaceW - expect.W
	if dw < 0 {
		dw = -dw
	}
	dh := info.SurfaceH - expect.H
	if dh < 0 {
		dh = -dh
	}
	if dw > tolW || dh > tolH {
		hint := fmt.Sprintf("check MangoWM window_rule for app_id %s and run `mmsg dispatch reload_config`", benchAppID(expect))
		if diag := queryMangoClientDiag(benchAppID(expect)); diag != "" {
			hint = diag
		}
		return fmt.Sprintf("measured surface %dx%d differs from requested %dx%d (%s)",
			info.SurfaceW, info.SurfaceH, expect.W, expect.H, hint)
	}
	return ""
}

func queryMangoClientDiag(wantAppID string) string {
	mmsgPath, err := exec.LookPath("mmsg")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	//nolint:gosec // mmsgPath is resolved via exec.LookPath("mmsg")
	out, err := exec.CommandContext(ctx, mmsgPath, "get", "all-clients").Output()
	if err != nil {
		return ""
	}
	var payload struct {
		Clients []struct {
			AppID      string `json:"app_id"`
			Title      string `json:"title"`
			IsFloating bool   `json:"is_floating"`
			Width      int    `json:"width"`
			Height     int    `json:"height"`
		} `json:"clients"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return ""
	}
	for _, c := range payload.Clients {
		if c.AppID == wantAppID || c.Title == wantAppID {
			return fmt.Sprintf("mango client app_id=%q title=%q is_floating=%t size=%dx%d; run `mmsg dispatch reload_config` if rules were just updated",
				c.AppID, c.Title, c.IsFloating, c.Width, c.Height)
		}
	}
	var seen []string
	for _, c := range payload.Clients {
		if c.AppID != "" {
			seen = append(seen, c.AppID)
		}
	}
	return fmt.Sprintf("no mango client had app_id=%q (visible app_ids: %s)", wantAppID, strings.Join(seen, ", "))
}

func formatMangoRules(resolutions []resolution) string {
	var b strings.Builder
	b.WriteString("# MangoWM 0.18 config.conf window_rule lines (verify with: mango -p -c <config>)\n")
	for _, res := range resolutions {
		fmt.Fprintf(&b, "window_rule=is_floating:1,width:%d,height:%d,focused_opacity:1.0,unfocused_opacity:1.0,no_border:1,no_shadow:1,no_blur:1,no_radius:1,no_animation:1,app_id:^%s$\n",
			res.W, res.H, strings.ReplaceAll(benchAppID(res), ".", "\\."))
	}
	return b.String()
}

type matrixOptions struct {
	binPath       string
	workload      string
	duration      time.Duration
	warmupTimeout time.Duration
	outDir        string
	label         string
	terminals     []string
	resolutions   []resolution
	extraFlags    []string
}

func runMatrix(ctx context.Context, opts matrixOptions) error {
	selfExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve bench-live executable: %w", err)
	}
	absBin, err := filepath.Abs(opts.binPath)
	if err != nil {
		return fmt.Errorf("resolve nyala binary: %w", err)
	}
	if _, err := os.Stat(absBin); err != nil {
		return fmt.Errorf("nyala binary missing at %s: %w", absBin, err)
	}
	absOutDir, err := filepath.Abs(opts.outDir)
	if err != nil {
		return fmt.Errorf("resolve output directory: %w", err)
	}
	if err := os.MkdirAll(absOutDir, 0o750); err != nil {
		return fmt.Errorf("create output directory %s: %w", absOutDir, err)
	}
	workDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	target, workloadName, err := resolveWorkload(opts.workload)
	if err != nil {
		return err
	}

	// Resolve all terminal binaries up front so a missing emulator fails fast.
	termPaths := make(map[string]string, len(opts.terminals))
	for _, termName := range opts.terminals {
		bin, _, err := terminalCommand(termName, opts.resolutions[0], workDir, nil)
		if err != nil {
			return err
		}
		path, err := exec.LookPath(bin)
		if err != nil {
			return fmt.Errorf("terminal %q not found in PATH: %w", bin, err)
		}
		termPaths[termName] = path
	}

	total := len(opts.terminals) * len(opts.resolutions)
	runs := make([]benchReport, 0, total)
	step := 0
	childEnv := cleanTerminalEnv(os.Environ())

	for _, termName := range opts.terminals {
		for _, res := range opts.resolutions {
			step++
			appID := benchAppID(res)
			fmt.Printf("[%d/%d] launching %s at %s (appid=%s)...\n", step, total, termName, res, appID)

			resFile, err := os.CreateTemp(absOutDir, "child-result-*.json")
			if err != nil {
				return fmt.Errorf("create child result file: %w", err)
			}
			resPath := resFile.Name()
			_ = resFile.Close()

			errFile, err := os.CreateTemp(absOutDir, "child-err-*.log")
			if err != nil {
				_ = os.Remove(resPath)
				return fmt.Errorf("create child error log: %w", err)
			}
			errPath := errFile.Name()
			_ = errFile.Close()

			childArgs := []string{
				selfExe,
				"-child",
				"-bin", absBin,
				"-workload", target,
				"-workload-name", workloadName,
				"-duration", opts.duration.String(),
				"-warmup-timeout", opts.warmupTimeout.String(),
				"-out-dir", absOutDir,
				"-expect-size", res.String(),
				"-result-json", resPath,
				"-error-log", errPath,
			}
			if opts.label != "" {
				childArgs = append(childArgs, "-label", opts.label)
			}
			if len(opts.extraFlags) > 0 {
				childArgs = append(childArgs, "--")
				childArgs = append(childArgs, opts.extraFlags...)
			}

			_, termArgs, err := terminalCommand(termName, res, workDir, childArgs)
			if err != nil {
				_ = os.Remove(resPath)
				_ = os.Remove(errPath)
				return err
			}

			//nolint:gosec // termPaths[termName] is resolved via exec.LookPath from an allow-listed terminal name
			cmd := exec.CommandContext(ctx, termPaths[termName], termArgs...)
			cmd.Dir = workDir
			cmd.Env = childEnv
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			runErr := cmd.Run()

			//nolint:gosec // resPath and errPath are created by os.CreateTemp inside absOutDir
			data, readErr := os.ReadFile(resPath)
			//nolint:gosec // errPath is created by os.CreateTemp inside absOutDir
			childErrBytes, _ := os.ReadFile(errPath)
			_ = os.Remove(resPath)
			_ = os.Remove(errPath)
			childErrText := strings.TrimSpace(string(childErrBytes))
			if runErr != nil {
				if childErrText != "" {
					return fmt.Errorf("[%d/%d] %s at %s failed: %w\nchild error: %s", step, total, termName, res, runErr, childErrText)
				}
				return fmt.Errorf("[%d/%d] %s at %s failed: %w", step, total, termName, res, runErr)
			}
			if readErr != nil {
				return fmt.Errorf("[%d/%d] %s at %s produced no result JSON: %w", step, total, termName, res, readErr)
			}
			if len(data) == 0 {
				if childErrText != "" {
					return fmt.Errorf("[%d/%d] %s at %s child failed: %s", step, total, termName, res, childErrText)
				}
				return fmt.Errorf("[%d/%d] %s at %s produced empty result JSON", step, total, termName, res)
			}

			var rep benchReport
			if err := json.Unmarshal(data, &rep); err != nil {
				return fmt.Errorf("[%d/%d] decode child result: %w", step, total, err)
			}
			runs = append(runs, rep)
			fmt.Printf("[%d/%d] %s @ %dx%d -> %.1f fps mean (%.1f median, decode %.1f ms, encode %.1f ms, write %.1f ms)\n",
				step, total, rep.Terminal.Label, rep.Terminal.SurfaceW, rep.Terminal.SurfaceH,
				rep.FPS.OutMeanFPS, rep.FPS.OutMedianFPS,
				rep.FPS.InDecodeMeanMS, rep.FPS.OutEncodeMeanMS, rep.FPS.OutWriteMeanMS)
			if rep.GeometryWarning != "" {
				fmt.Fprintf(os.Stderr, "  WARNING: %s\n", rep.GeometryWarning)
			}
		}
	}

	commit, dirty := gitHeadInfo(ctx)
	backendFlag := detectFlagValue(opts.extraFlags, "--backend", "auto")
	capMode := "default (60 fps)"
	if hasFlag(opts.extraFlags, "--disable-frame-rate-limit") {
		capMode = "uncapped"
	}
	resStrings := make([]string, len(opts.resolutions))
	for i, r := range opts.resolutions {
		resStrings[i] = r.String()
	}

	now := time.Now().UTC()
	suite := suiteReport{
		TimestampUTC:      now.Format(time.RFC3339),
		GitCommit:         commit,
		GitDirty:          dirty,
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		CPU:               hostCPUModel(ctx),
		GoVersion:         runtime.Version(),
		BrowserVersion:    detectBrowserVersion(ctx, opts.extraFlags),
		Workload:          opts.workload,
		BackendFlag:       backendFlag,
		CapMode:           capMode,
		DurationRequested: opts.duration.String(),
		Terminals:         opts.terminals,
		Resolutions:       resStrings,
		Runs:              runs,
	}

	stem := buildSuiteStem(now, opts.workload, backendFlag, opts.label)
	jsonPath := filepath.Join(absOutDir, stem+".json")
	mdPath := filepath.Join(absOutDir, stem+".md")

	encoded, err := json.MarshalIndent(suite, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal suite report: %w", err)
	}
	encoded = append(encoded, '\n')
	//nolint:gosec // jsonPath uses sanitised stem inside absOutDir
	if err := os.WriteFile(jsonPath, encoded, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", jsonPath, err)
	}
	md := formatSuiteMarkdown(suite)
	//nolint:gosec // mdPath uses sanitised stem inside absOutDir
	if err := os.WriteFile(mdPath, []byte(md), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", mdPath, err)
	}

	fmt.Printf("\nbench-live suite complete:\n  JSON: %s\n  MD:   %s\n\n%s\n", jsonPath, mdPath, md)
	return nil
}

func buildSuiteStem(t time.Time, workload, backend, label string) string {
	parts := []string{
		t.Format("20060102-150405Z"),
		"suite",
		slugify(workload),
		slugify(backend),
	}
	if label != "" {
		parts = append(parts, slugify(label))
	}
	return strings.Join(parts, "-")
}

func formatSuiteMarkdown(s suiteReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Nyala Live Benchmark Suite (%s)\n\n", s.TimestampUTC)
	fmt.Fprintf(&b, "- Commit: `%s` (dirty=%t)\n", s.GitCommit, s.GitDirty)
	fmt.Fprintf(&b, "- Host: `%s/%s`, CPU: %s, Go: `%s`\n", s.OS, s.Arch, s.CPU, s.GoVersion)
	if s.BrowserVersion != "" {
		fmt.Fprintf(&b, "- Browser: `%s`\n", s.BrowserVersion)
	}
	fmt.Fprintf(&b, "- Workload: `%s`, backend: `%s`, cap: `%s`, duration: `%s`\n",
		s.Workload, s.BackendFlag, s.CapMode, s.DurationRequested)
	fmt.Fprintf(&b, "- Matrix: terminals=`%s`, resolutions=`%s`\n\n",
		strings.Join(s.Terminals, ","), strings.Join(s.Resolutions, ","))

	b.WriteString("| Workload | Surface | Backend | Terminal | Cap | In FPS | Out Mean | Out Median | Decode / Encode / Write | Frames Drawn |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range s.Runs {
		b.WriteString(r.MarkdownSummaryRow)
		b.WriteByte('\n')
	}

	var warnings []string
	for _, r := range s.Runs {
		if r.GeometryWarning != "" {
			warnings = append(warnings, fmt.Sprintf("- `%s`: %s", r.Terminal.Label, r.GeometryWarning))
		}
	}
	if len(warnings) > 0 {
		b.WriteString("\n## Geometry warnings\n\n")
		for _, w := range warnings {
			b.WriteString(w)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
