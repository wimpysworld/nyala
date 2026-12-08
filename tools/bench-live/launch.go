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

func parseResolutions(spec, goos string) ([]resolution, error) {
	if s := strings.TrimSpace(spec); s == "" || strings.EqualFold(s, "auto") {
		spec = defaultResolutionsForOS(goos)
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
	return resolveTerminalMatrixWithDarwinKitty(terminalsSpec, backendFlag, goos, darwinITerm2SupportsKitty())
}

func resolveTerminalMatrixWithDarwinKitty(terminalsSpec, backendFlag, goos string, darwinITerm2Kitty bool) []string {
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
	if goos == "darwin" {
		switch strings.ToLower(strings.TrimSpace(backendFlag)) {
		case "iterm2":
			return []string{"iterm2"}
		case "kitty":
			if darwinITerm2Kitty {
				return []string{"ghostty", "iterm2"}
			}
			return []string{"ghostty"}
		case "block":
			return []string{"iterm2", "ghostty", "alacritty"}
		case "sixel":
			return []string{"iterm2", "alacritty"}
		default:
			return []string{"current"}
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
	return checkExpectedGeometryForOS(info, expect, runtime.GOOS)
}

func checkExpectedGeometryForOS(info terminalInfo, expect resolution, goos string) string {
	if expect.W <= 0 || expect.H <= 0 {
		return ""
	}
	minTolW := 24
	if goos == "darwin" {
		minTolW = 32
	}
	tolW := max(info.CellW, minTolW)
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
		var hint string
		if goos == "darwin" {
			hint = "check macOS window bounds or Accessibility permission for terminal resizing"
		} else {
			hint = fmt.Sprintf("check MangoWM window_rule for app_id %s and run `mmsg dispatch reload_config`", benchAppID(expect))
			if diag := queryMangoClientDiag(benchAppID(expect)); diag != "" {
				hint = diag
			}
		}
		return fmt.Sprintf("measured surface %dx%d differs from requested %dx%d (%s)",
			info.SurfaceW, info.SurfaceH, expect.W, expect.H, hint)
	}
	return ""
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

type matrixRun struct {
	Terminal   string
	Backend    string
	Resolution resolution
	ExtraFlags []string
}

type matrixOptions struct {
	binPath       string
	workload      string
	duration      time.Duration
	warmupTimeout time.Duration
	outDir        string
	label         string
	backendFlag   string
	terminalsSpec string
	resolutions   []resolution
	extraFlags    []string
}

func stripFlag(args []string, name string) []string {
	prefix := name + "="
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == name {
			if name == "--backend" && i+1 < len(args) {
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, prefix) {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func filterTerminals(defaults []string, spec string) []string {
	spec = strings.TrimSpace(spec)
	if spec == "" || strings.EqualFold(spec, "auto") {
		return defaults
	}
	allowed := map[string]bool{}
	for part := range strings.SplitSeq(spec, ",") {
		if t := strings.ToLower(strings.TrimSpace(part)); t != "" {
			allowed[t] = true
		}
	}
	var out []string
	for _, d := range defaults {
		if allowed[d] {
			out = append(out, d)
		}
	}
	return out
}

func detectCurrentAllBackends(environ []string) []string {
	var termProg, lcTerm, kittyID, ghosttyDir string
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "TERM_PROGRAM":
			termProg = v
		case "LC_TERMINAL":
			lcTerm = v
		case "KITTY_WINDOW_ID":
			kittyID = v
		case "GHOSTTY_RESOURCES_DIR":
			ghosttyDir = v
		}
	}
	switch {
	case termProg == "iTerm.app" || termProg == "WarpTerminal" || strings.Contains(lcTerm, "iTerm2"):
		return []string{"iterm2", "block"}
	case kittyID != "" || termProg == "ghostty" || ghosttyDir != "":
		return []string{"kitty", "block"}
	default:
		return []string{"block"}
	}
}

func buildAllPlan(goos, terminalsSpec string, resolutions []resolution, baseExtra, environ []string) []matrixRun {
	return buildAllPlanWithDarwinKitty(goos, terminalsSpec, resolutions, baseExtra, environ, darwinITerm2SupportsKitty())
}

func buildAllPlanWithDarwinKitty(goos, terminalsSpec string, resolutions []resolution, baseExtra, environ []string, darwinITerm2Kitty bool) []matrixRun {
	cleanBase := stripFlag(stripFlag(baseExtra, "--backend"), "--disable-frame-rate-limit")
	makeFlags := func(backend string, uncapped bool) []string {
		f := make([]string, 0, len(cleanBase)+2)
		f = append(f, "--backend="+backend)
		if uncapped {
			f = append(f, "--disable-frame-rate-limit")
		}
		return append(f, cleanBase...)
	}

	if strings.EqualFold(strings.TrimSpace(terminalsSpec), "current") || (goos != "linux" && goos != "darwin") {
		backends := detectCurrentAllBackends(environ)
		plan := make([]matrixRun, 0, len(backends))
		for _, b := range backends {
			plan = append(plan, matrixRun{
				Terminal:   "current",
				Backend:    b,
				ExtraFlags: makeFlags(b, b != "sixel"),
			})
		}
		return plan
	}

	type leg struct {
		backend   string
		uncapped  bool
		terminals []string
	}
	var legs []leg
	if goos == "darwin" {
		kittyTerms := []string{"ghostty"}
		if darwinITerm2Kitty {
			kittyTerms = append(kittyTerms, "iterm2")
		}
		legs = []leg{
			{backend: "iterm2", uncapped: true, terminals: filterTerminals([]string{"iterm2"}, terminalsSpec)},
			{backend: "kitty", uncapped: true, terminals: filterTerminals(kittyTerms, terminalsSpec)},
			{backend: "block", uncapped: true, terminals: filterTerminals([]string{"iterm2", "ghostty", "alacritty"}, terminalsSpec)},
			{backend: "sixel", uncapped: false, terminals: filterTerminals([]string{"iterm2", "alacritty"}, terminalsSpec)},
		}
	} else {
		legs = []leg{
			{backend: "kitty", uncapped: true, terminals: filterTerminals([]string{"kitty", "ghostty"}, terminalsSpec)},
			{backend: "block", uncapped: true, terminals: filterTerminals([]string{"kitty", "ghostty", "alacritty"}, terminalsSpec)},
			{backend: "sixel", uncapped: false, terminals: filterTerminals([]string{"alacritty"}, terminalsSpec)},
		}
	}
	var plan []matrixRun
	for _, l := range legs {
		flags := makeFlags(l.backend, l.uncapped)
		for _, termName := range l.terminals {
			for _, res := range resolutions {
				plan = append(plan, matrixRun{
					Terminal:   termName,
					Backend:    l.backend,
					Resolution: res,
					ExtraFlags: flags,
				})
			}
		}
	}
	return plan
}

func buildSingleBackendPlan(opts matrixOptions) []matrixRun {
	terminals := resolveTerminalMatrix(opts.terminalsSpec, opts.backendFlag, runtime.GOOS)
	var plan []matrixRun
	for _, termName := range terminals {
		if termName == "current" {
			plan = append(plan, matrixRun{
				Terminal:   "current",
				Backend:    opts.backendFlag,
				ExtraFlags: opts.extraFlags,
			})
			continue
		}
		for _, res := range opts.resolutions {
			plan = append(plan, matrixRun{
				Terminal:   termName,
				Backend:    opts.backendFlag,
				Resolution: res,
				ExtraFlags: opts.extraFlags,
			})
		}
	}
	return plan
}

func runMatrix(ctx context.Context, opts matrixOptions, plan []matrixRun) error {
	if len(plan) == 0 {
		return fmt.Errorf("no benchmark runs matched backend=%q terminals=%q", opts.backendFlag, opts.terminalsSpec)
	}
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

	// Resolve all launched terminal binaries up front so a missing emulator fails fast.
	termPaths := map[string]string{}
	seenTerms := map[string]bool{}
	var termList []string
	seenRes := map[string]bool{}
	var resStrings []string
	for _, item := range plan {
		if !seenTerms[item.Terminal] {
			seenTerms[item.Terminal] = true
			termList = append(termList, item.Terminal)
		}
		if item.Resolution.W > 0 {
			rs := item.Resolution.String()
			if !seenRes[rs] {
				seenRes[rs] = true
				resStrings = append(resStrings, rs)
			}
		}
		if item.Terminal == "current" {
			continue
		}
		if runtime.GOOS == "darwin" {
			if _, ok := termPaths[item.Terminal]; ok {
				continue
			}
			if _, err := exec.LookPath("osascript"); err != nil {
				return fmt.Errorf("osascript required to launch %s on macOS: %w", item.Terminal, err)
			}
			appPath, err := resolveDarwinTerminalApp(item.Terminal)
			if err != nil {
				return err
			}
			termPaths[item.Terminal] = appPath
			continue
		}
		if _, ok := termPaths[item.Terminal]; ok {
			continue
		}
		bin, _, err := terminalCommand(item.Terminal, item.Resolution, workDir, nil)
		if err != nil {
			return err
		}
		path, err := exec.LookPath(bin)
		if err != nil {
			return fmt.Errorf("terminal %q not found in PATH: %w", bin, err)
		}
		termPaths[item.Terminal] = path
	}

	total := len(plan)
	runs := make([]benchReport, 0, total)
	childEnv := cleanTerminalEnv(os.Environ())

	for i, item := range plan {
		step := i + 1
		var rep benchReport
		if item.Terminal == "current" {
			fmt.Printf("[%d/%d] running %s in current terminal...\n", step, total, item.Backend)
			rep, err = executeDirectRun(ctx, directRunOptions{
				binPath:       absBin,
				target:        target,
				workloadName:  workloadName,
				duration:      opts.duration,
				warmupTimeout: opts.warmupTimeout,
				outDir:        absOutDir,
				label:         opts.label,
				extraFlags:    item.ExtraFlags,
				quiet:         true,
			})
			if err != nil {
				return fmt.Errorf("[%d/%d] %s in current terminal failed: %w", step, total, item.Backend, err)
			}
		} else {
			appID := benchAppID(item.Resolution)
			fmt.Printf("[%d/%d] launching %s (%s) at %s (appid=%s)...\n", step, total, item.Terminal, item.Backend, item.Resolution, appID)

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

			doneFile, err := os.CreateTemp(absOutDir, "child-done-*")
			if err != nil {
				_ = os.Remove(resPath)
				_ = os.Remove(errPath)
				return fmt.Errorf("create child done sentinel: %w", err)
			}
			donePath := doneFile.Name()
			_ = doneFile.Close()

			childArgs := []string{
				selfExe,
				"-child",
				"-bin", absBin,
				"-workload", target,
				"-workload-name", workloadName,
				"-duration", opts.duration.String(),
				"-warmup-timeout", opts.warmupTimeout.String(),
				"-out-dir", absOutDir,
				"-expect-size", item.Resolution.String(),
				"-result-json", resPath,
				"-error-log", errPath,
				"-done-file", donePath,
			}
			if opts.label != "" {
				childArgs = append(childArgs, "-label", opts.label)
			}
			if len(item.ExtraFlags) > 0 {
				childArgs = append(childArgs, "--")
				childArgs = append(childArgs, item.ExtraFlags...)
			}

			var runErr error
			if runtime.GOOS == "darwin" {
				waitTimeout := max(opts.warmupTimeout, 0) + opts.duration + 30*time.Second
				runErr = launchDarwinTerminal(ctx, item.Terminal, termPaths[item.Terminal], item.Resolution, workDir, childArgs, donePath, waitTimeout)
			} else {
				_, termArgs, cerr := terminalCommand(item.Terminal, item.Resolution, workDir, childArgs)
				if cerr != nil {
					_ = os.Remove(resPath)
					_ = os.Remove(errPath)
					_ = os.Remove(donePath)
					return cerr
				}
				//nolint:gosec // termPaths[item.Terminal] is resolved via exec.LookPath from an allow-listed terminal name
				cmd := exec.CommandContext(ctx, termPaths[item.Terminal], termArgs...)
				cmd.Dir = workDir
				cmd.Env = childEnv
				cmd.Stdout = os.Stdout
				cmd.Stderr = os.Stderr
				if startErr := cmd.Start(); startErr != nil {
					runErr = startErr
				} else {
					procDone := make(chan struct{})
					mangoDone := make(chan struct{})
					go func() {
						defer close(mangoDone)
						enforceMangoGeometry(ctx, appID, item.Resolution, procDone)
					}()
					runErr = cmd.Wait()
					close(procDone)
					<-mangoDone
				}
			}

			//nolint:gosec // resPath and errPath are created by os.CreateTemp inside absOutDir
			data, readErr := os.ReadFile(resPath)
			//nolint:gosec // errPath is created by os.CreateTemp inside absOutDir
			childErrBytes, _ := os.ReadFile(errPath)
			_ = os.Remove(resPath)
			_ = os.Remove(errPath)
			_ = os.Remove(donePath)
			childErrText := strings.TrimSpace(string(childErrBytes))
			if runErr != nil {
				if childErrText != "" {
					return fmt.Errorf("[%d/%d] %s (%s) at %s failed: %w\nchild error: %s", step, total, item.Terminal, item.Backend, item.Resolution, runErr, childErrText)
				}
				return fmt.Errorf("[%d/%d] %s (%s) at %s failed: %w", step, total, item.Terminal, item.Backend, item.Resolution, runErr)
			}
			if readErr != nil {
				return fmt.Errorf("[%d/%d] %s (%s) at %s produced no result JSON: %w", step, total, item.Terminal, item.Backend, item.Resolution, readErr)
			}
			if len(data) == 0 {
				if childErrText != "" {
					return fmt.Errorf("[%d/%d] %s (%s) at %s child failed: %s", step, total, item.Terminal, item.Backend, item.Resolution, childErrText)
				}
				return fmt.Errorf("[%d/%d] %s (%s) at %s produced empty result JSON", step, total, item.Terminal, item.Backend, item.Resolution)
			}
			if err := json.Unmarshal(data, &rep); err != nil {
				return fmt.Errorf("[%d/%d] decode child result: %w", step, total, err)
			}
		}

		runs = append(runs, rep)
		fmt.Printf("[%d/%d] %s [%s] @ %dx%d (%dx%d @ %dx%dpx) -> %.1f fps mean (%.1f median, decode %.1f ms, encode %.1f ms, write %.1f ms)\n",
			step, total, rep.Terminal.Label, rep.BackendFlag,
			rep.Terminal.SurfaceW, rep.Terminal.SurfaceH,
			rep.Terminal.Cols, rep.Terminal.Rows, rep.Terminal.CellW, rep.Terminal.CellH,
			rep.FPS.OutMeanFPS, rep.FPS.OutMedianFPS,
			rep.FPS.InDecodeMeanMS, rep.FPS.OutEncodeMeanMS, rep.FPS.OutWriteMeanMS)
		if rep.GeometryWarning != "" {
			fmt.Fprintf(os.Stderr, "  WARNING: %s\n", rep.GeometryWarning)
		}
	}

	commit, dirty := gitHeadInfo(ctx)
	capMode := "default (60 fps)"
	if opts.backendFlag == "all" {
		capMode = "per-backend (kitty/block/iterm2 uncapped, sixel default 60 fps)"
	} else if isUncapped(opts.extraFlags) {
		capMode = "uncapped"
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
		Workload:          workloadName,
		BackendFlag:       opts.backendFlag,
		CapMode:           capMode,
		DurationRequested: opts.duration.String(),
		Terminals:         termList,
		Resolutions:       resStrings,
		Runs:              runs,
	}

	stem := buildSuiteStem(now, workloadName, opts.backendFlag, opts.label)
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

	b.WriteString("| Workload | Surface | Backend | Terminal | Cap | In FPS | Out Mean | Out Median | Decode / Encode / Write | Output Frames |\n")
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
