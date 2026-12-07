// Command bench-live runs a reproducible, fixed-duration live benchmark of the
// production Nyala binary directly on an interactive host terminal with no PTY
// proxy, then writes structured JSON and Markdown results.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const aquariumURL = "https://webglsamples.org/aquarium/aquarium.html"

type ttyPair struct {
	in    *os.File
	out   *os.File
	owned bool
}

func (p ttyPair) Close() error {
	if p.owned && p.in != nil {
		return p.in.Close()
	}
	return nil
}

type terminalInfo struct {
	Cols        int    `json:"cols"`
	Rows        int    `json:"rows"`
	CellW       int    `json:"cell_w"`
	CellH       int    `json:"cell_h"`
	SurfaceW    int    `json:"surface_w"`
	SurfaceH    int    `json:"surface_h"`
	XTVersion   string `json:"xtversion,omitempty"`
	TermProgram string `json:"term_program,omitempty"`
	TermVersion string `json:"term_program_version,omitempty"`
	Term        string `json:"term,omitempty"`
	Label       string `json:"label"`
}

type fpsMetrics struct {
	WarmupMS          float64 `json:"warmup_ms"`
	InFrames          int     `json:"in_frames"`
	InMeanFPS         float64 `json:"in_mean_fps"`
	InMedianFPS       float64 `json:"in_median_fps"`
	InMinFPS          float64 `json:"in_min_fps"`
	InMaxFPS          float64 `json:"in_max_fps"`
	InWorstGapMS      float64 `json:"in_worst_gap_ms"`
	InDecodeMeanMS    float64 `json:"in_decode_mean_ms"`
	InDecodeMaxMS     float64 `json:"in_decode_max_ms"`
	InDecodeDrops     int     `json:"in_decode_drops"`
	OutFrames         int     `json:"out_frames"`
	WallSeconds       float64 `json:"wall_s"`
	OutMeanFPS        float64 `json:"out_mean_fps"`
	OutMedianFPS      float64 `json:"out_median_fps"`
	OutMinFPS         float64 `json:"out_min_fps"`
	OutMaxFPS         float64 `json:"out_max_fps"`
	OutWorstGapMS     float64 `json:"out_worst_gap_ms"`
	OutEncodeMeanMS   float64 `json:"out_encode_mean_ms"`
	OutEncodeMaxMS    float64 `json:"out_encode_max_ms"`
	OutWriteMeanMS    float64 `json:"out_write_mean_ms"`
	OutWriteMaxMS     float64 `json:"out_write_max_ms"`
	AckRTTMeanMS      float64 `json:"ack_rtt_mean_ms"`
	AckRTTMaxMS       float64 `json:"ack_rtt_max_ms"`
	OutBytes          int64   `json:"out_bytes"`
	OutBytesPerSecond float64 `json:"out_bytes_per_s"`
	RawLine           string  `json:"raw_line"`
}

type benchReport struct {
	TimestampUTC       string       `json:"timestamp_utc"`
	GitCommit          string       `json:"git_commit"`
	GitDirty           bool         `json:"git_dirty"`
	OS                 string       `json:"os"`
	Arch               string       `json:"arch"`
	CPU                string       `json:"cpu"`
	GoVersion          string       `json:"go_version"`
	BrowserVersion     string       `json:"browser_version,omitempty"`
	Workload           string       `json:"workload"`
	Target             string       `json:"target"`
	BackendFlag        string       `json:"backend_flag"`
	CapMode            string       `json:"cap_mode"`
	ExtraFlags         []string     `json:"extra_flags,omitempty"`
	Label              string       `json:"label,omitempty"`
	DurationRequested  string       `json:"duration_requested"`
	RequestedSurface   string       `json:"requested_surface,omitempty"`
	GeometryWarning    string       `json:"geometry_warning,omitempty"`
	Terminal           terminalInfo `json:"terminal"`
	SixelMaxDownscale  float64      `json:"sixel_max_downscale_factor,omitempty"`
	SixelMotionAdapted bool         `json:"sixel_motion_adapted,omitempty"`
	FPS                fpsMetrics   `json:"fps"`
	MarkdownSummaryRow string       `json:"markdown_row"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "bench-live: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("bench-live", flag.ContinueOnError)
	binPath := fs.String("bin", "./nyala", "path to nyala binary")
	workload := fs.String("workload", "aquarium", "workload: aquarium or URL/path")
	workloadNameFlag := fs.String("workload-name", "", "internal: display name for resolved workload")
	duration := fs.Duration("duration", 30*time.Second, "measurement duration after first frame")
	warmupTimeout := fs.Duration("warmup-timeout", 20*time.Second, "maximum wait for first frame")
	outDir := fs.String("out-dir", "testdata/benchmarks", "directory for JSON and Markdown reports")
	label := fs.String("label", "", "optional tag included in report filename and metadata")
	terminalsSpec := fs.String("terminals", "auto", "comma-separated terminals (kitty,ghostty,alacritty,iterm2,current, or auto)")
	resolutionsSpec := fs.String("resolutions", "auto", "comma-separated WxH window resolutions (default: 1280x720,1920x1200,2560x1440,3440x1440 on Linux; 1280x720,1920x1200 on macOS)")
	printMango := fs.Bool("print-mango-rules", false, "print MangoWM window rules for the selected resolutions and exit")
	childMode := fs.Bool("child", false, "internal: run directly inside a launched terminal window")
	expectSize := fs.String("expect-size", "", "internal: expected WxH pixel surface for geometry validation")
	resultJSONPath := fs.String("result-json", "", "internal: write report JSON to this path for matrix aggregation")
	errorLogPath := fs.String("error-log", "", "internal: write fatal child error text to this path")
	doneFilePath := fs.String("done-file", "", "internal: write completion sentinel when child finishes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *doneFilePath != "" {
		defer func() {
			//nolint:gosec // doneFilePath is created by the parent orchestrator inside outDir
			_ = os.WriteFile(*doneFilePath, []byte("done\n"), 0o644)
		}()
	}
	reportErr := func(err error) error {
		if err != nil && *errorLogPath != "" {
			//nolint:gosec // errorLogPath is created by the parent orchestrator inside outDir
			_ = os.WriteFile(*errorLogPath, []byte(err.Error()+"\n"), 0o644)
		}
		return err
	}
	resolutions, err := parseResolutions(*resolutionsSpec, runtime.GOOS)
	if err != nil {
		return err
	}
	if *printMango {
		fmt.Print(formatMangoRules(resolutions))
		return nil
	}
	if *duration <= 0 {
		return fmt.Errorf("duration must be positive, got %s", *duration)
	}
	extraFlags := fs.Args()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	backendFlag := detectFlagValue(extraFlags, "--backend", "auto")
	if !*childMode {
		opts := matrixOptions{
			binPath:       *binPath,
			workload:      *workload,
			duration:      *duration,
			warmupTimeout: *warmupTimeout,
			outDir:        *outDir,
			label:         *label,
			backendFlag:   backendFlag,
			terminalsSpec: *terminalsSpec,
			resolutions:   resolutions,
			extraFlags:    extraFlags,
		}
		if strings.EqualFold(backendFlag, "all") {
			plan := buildAllPlan(runtime.GOOS, *terminalsSpec, resolutions, extraFlags, os.Environ())
			return runMatrix(ctx, opts, plan)
		}
		plan := buildSingleBackendPlan(opts)
		if len(plan) > 1 || (len(plan) == 1 && plan[0].Terminal != "current") {
			return runMatrix(ctx, opts, plan)
		}
	}

	var expect resolution
	if strings.TrimSpace(*expectSize) != "" {
		expect, err = parseResolution(*expectSize)
		if err != nil {
			return reportErr(err)
		}
	}

	target, workloadName, err := resolveWorkload(*workload)
	if err != nil {
		return reportErr(err)
	}
	if strings.TrimSpace(*workloadNameFlag) != "" {
		workloadName = strings.TrimSpace(*workloadNameFlag)
	}

	_, err = executeDirectRun(ctx, directRunOptions{
		binPath:        *binPath,
		target:         target,
		workloadName:   workloadName,
		duration:       *duration,
		warmupTimeout:  *warmupTimeout,
		outDir:         *outDir,
		label:          *label,
		extraFlags:     extraFlags,
		waitSettle:     *childMode,
		expect:         expect,
		expectSizeText: strings.TrimSpace(*expectSize),
		resultJSONPath: *resultJSONPath,
		quiet:          *childMode,
	})
	return reportErr(err)
}

type directRunOptions struct {
	binPath        string
	target         string
	workloadName   string
	duration       time.Duration
	warmupTimeout  time.Duration
	outDir         string
	label          string
	extraFlags     []string
	waitSettle     bool
	expect         resolution
	expectSizeText string
	resultJSONPath string
	quiet          bool
}

func executeDirectRun(ctx context.Context, opts directRunOptions) (benchReport, error) {
	tty, info, err := openAndProbeTTY(opts.waitSettle, opts.expect)
	if err != nil {
		return benchReport{}, err
	}
	defer func() { _ = tty.Close() }()

	if err := os.MkdirAll(opts.outDir, 0o750); err != nil {
		return benchReport{}, fmt.Errorf("create output directory %s: %w", opts.outDir, err)
	}

	rawLog, err := os.CreateTemp(opts.outDir, "raw-*.log")
	if err != nil {
		return benchReport{}, fmt.Errorf("create temporary log: %w", err)
	}
	rawPath := rawLog.Name()
	_ = rawLog.Close()
	defer func() { _ = os.Remove(rawPath) }()

	nyalaArgs := make([]string, 0, len(opts.extraFlags)+2)
	nyalaArgs = append(nyalaArgs, "--private")
	nyalaArgs = append(nyalaArgs, opts.extraFlags...)
	nyalaArgs = append(nyalaArgs, opts.target)

	if err := runNyalaTimed(ctx, tty, opts.binPath, nyalaArgs, rawPath, opts.warmupTimeout, opts.duration); err != nil {
		return benchReport{}, err
	}

	//nolint:gosec // rawPath is created by os.CreateTemp inside outDir
	rawBytes, err := os.ReadFile(rawPath)
	if err != nil {
		return benchReport{}, fmt.Errorf("read raw benchmark log: %w", err)
	}
	rawText := string(rawBytes)
	fps, err := parseFPSLog(rawText)
	if err != nil {
		return benchReport{}, fmt.Errorf("%w\nraw stderr log:\n%s", err, rawText)
	}

	maxFactor := parseMaxSixelFactor(rawText)
	commit, dirty := gitHeadInfo(ctx)
	backendFlag := detectFlagValue(opts.extraFlags, "--backend", "auto")
	capMode := "default (60 fps)"
	if isUncapped(opts.extraFlags) {
		capMode = "uncapped"
	}

	now := time.Now().UTC()
	report := benchReport{
		TimestampUTC:       now.Format(time.RFC3339),
		GitCommit:          commit,
		GitDirty:           dirty,
		OS:                 runtime.GOOS,
		Arch:               runtime.GOARCH,
		CPU:                hostCPUModel(ctx),
		GoVersion:          runtime.Version(),
		BrowserVersion:     detectBrowserVersion(ctx, opts.extraFlags),
		Workload:           opts.workloadName,
		Target:             opts.target,
		BackendFlag:        backendFlag,
		CapMode:            capMode,
		ExtraFlags:         opts.extraFlags,
		Label:              opts.label,
		DurationRequested:  opts.duration.String(),
		RequestedSurface:   opts.expectSizeText,
		GeometryWarning:    checkExpectedGeometry(info, opts.expect),
		Terminal:           info,
		SixelMaxDownscale:  maxFactor,
		SixelMotionAdapted: maxFactor > 1.0,
		FPS:                fps,
	}
	report.MarkdownSummaryRow = formatMarkdownRow(report)

	stem := buildReportStem(now, info.Label, backendFlag, info.SurfaceW, info.SurfaceH, opts.label)
	jsonPath := filepath.Join(opts.outDir, stem+".json")
	mdPath := filepath.Join(opts.outDir, stem+".md")

	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return benchReport{}, fmt.Errorf("marshal report: %w", err)
	}
	encoded = append(encoded, '\n')
	//nolint:gosec // output path is constructed from sanitised report stem inside outDir
	if err := os.WriteFile(jsonPath, encoded, 0o644); err != nil {
		return benchReport{}, fmt.Errorf("write %s: %w", jsonPath, err)
	}
	//nolint:gosec // output path is constructed from sanitised report stem inside outDir
	if err := os.WriteFile(mdPath, []byte(formatMarkdownReport(report)), 0o644); err != nil {
		return benchReport{}, fmt.Errorf("write %s: %w", mdPath, err)
	}
	if opts.resultJSONPath != "" {
		//nolint:gosec // resultJSONPath is provided by the parent orchestrator inside outDir
		if err := os.WriteFile(opts.resultJSONPath, encoded, 0o644); err != nil {
			return benchReport{}, fmt.Errorf("write %s: %w", opts.resultJSONPath, err)
		}
	}

	if !opts.quiet {
		fmt.Printf("\nbench-live report written:\n  JSON: %s\n  MD:   %s\n\n%s\n", jsonPath, mdPath, formatMarkdownReport(report))
	}
	return report, nil
}

func resolveWorkload(arg string) (target, name string, err error) {
	switch strings.TrimSpace(arg) {
	case "", "aquarium":
		return aquariumURL, "aquarium", nil
	default:
		if _, err := os.Stat(arg); err == nil {
			abs, err := filepath.Abs(arg)
			if err != nil {
				return "", "", err
			}
			return abs, filepath.Base(abs), nil
		}
		return arg, arg, nil
	}
}

func parseFPSLog(logText string) (fpsMetrics, error) {
	for line := range strings.SplitSeq(logText, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "nyala fps:") {
			return parseFPSLine(trimmed)
		}
	}
	return fpsMetrics{}, errors.New("no 'nyala fps:' summary line found in benchmark log")
}

func parseFPSLine(line string) (fpsMetrics, error) {
	body, ok := strings.CutPrefix(strings.TrimSpace(line), "nyala fps:")
	if !ok {
		return fpsMetrics{}, fmt.Errorf("unexpected fps line: %q", line)
	}
	m := fpsMetrics{RawLine: strings.TrimSpace(line)}
	if strings.Contains(body, "warmup_ms=unavailable") {
		return m, errors.New("nyala fps summary reported warmup_ms=unavailable (no frames counted)")
	}
	for field := range strings.FieldsSeq(body) {
		k, v, hasEq := strings.Cut(field, "=")
		if !hasEq {
			continue
		}
		switch k {
		case "warmup_ms":
			m.WarmupMS, _ = strconv.ParseFloat(v, 64)
		case "in_frames":
			m.InFrames, _ = strconv.Atoi(v)
		case "in_mean":
			m.InMeanFPS, _ = strconv.ParseFloat(v, 64)
		case "in_median":
			m.InMedianFPS, _ = strconv.ParseFloat(v, 64)
		case "in_min":
			m.InMinFPS, _ = strconv.ParseFloat(v, 64)
		case "in_max":
			m.InMaxFPS, _ = strconv.ParseFloat(v, 64)
		case "in_worst_gap_ms":
			m.InWorstGapMS, _ = strconv.ParseFloat(v, 64)
		case "in_decode_mean_ms":
			m.InDecodeMeanMS, _ = strconv.ParseFloat(v, 64)
		case "in_decode_max_ms":
			m.InDecodeMaxMS, _ = strconv.ParseFloat(v, 64)
		case "in_decode_drops":
			m.InDecodeDrops, _ = strconv.Atoi(v)
		case "out_frames":
			m.OutFrames, _ = strconv.Atoi(v)
		case "wall":
			m.WallSeconds, _ = strconv.ParseFloat(strings.TrimSuffix(v, "s"), 64)
		case "out_mean":
			m.OutMeanFPS, _ = strconv.ParseFloat(v, 64)
		case "out_median":
			m.OutMedianFPS, _ = strconv.ParseFloat(v, 64)
		case "out_min":
			m.OutMinFPS, _ = strconv.ParseFloat(v, 64)
		case "out_max":
			m.OutMaxFPS, _ = strconv.ParseFloat(v, 64)
		case "out_worst_gap_ms":
			m.OutWorstGapMS, _ = strconv.ParseFloat(v, 64)
		case "out_encode_mean_ms":
			m.OutEncodeMeanMS, _ = strconv.ParseFloat(v, 64)
		case "out_encode_max_ms":
			m.OutEncodeMaxMS, _ = strconv.ParseFloat(v, 64)
		case "out_write_mean_ms":
			m.OutWriteMeanMS, _ = strconv.ParseFloat(v, 64)
		case "out_write_max_ms":
			m.OutWriteMaxMS, _ = strconv.ParseFloat(v, 64)
		case "ack_rtt_mean_ms":
			m.AckRTTMeanMS, _ = strconv.ParseFloat(v, 64)
		case "ack_rtt_max_ms":
			m.AckRTTMaxMS, _ = strconv.ParseFloat(v, 64)
		case "out_bytes":
			m.OutBytes, _ = strconv.ParseInt(v, 10, 64)
		case "out_bytes_per_s":
			m.OutBytesPerSecond, _ = strconv.ParseFloat(v, 64)
		}
	}
	if m.OutFrames <= 0 || m.WallSeconds <= 0 {
		return m, fmt.Errorf("incomplete fps summary: %q", line)
	}
	return m, nil
}

func parseMaxSixelFactor(logText string) float64 {
	maxFactor := 0.0
	for line := range strings.SplitSeq(logText, "\n") {
		if !strings.Contains(line, "downscale_factor=") {
			continue
		}
		for field := range strings.FieldsSeq(line) {
			if val, ok := strings.CutPrefix(field, "downscale_factor="); ok {
				if f, err := strconv.ParseFloat(val, 64); err == nil && f > maxFactor {
					maxFactor = f
				}
			}
		}
	}
	return maxFactor
}

func parseTerminalProbe(raw []byte) (xtversion string, cellW, cellH int) {
	if idx := bytes.Index(raw, []byte("\x1bP>|")); idx >= 0 {
		rest := raw[idx+4:]
		if end := bytes.Index(rest, []byte("\x1b\\")); end >= 0 {
			xtversion = strings.TrimSpace(string(rest[:end]))
		}
	}
	if idx := bytes.Index(raw, []byte("\x1b[6;")); idx >= 0 {
		rest := raw[idx+4:]
		if end := bytes.IndexByte(rest, 't'); end >= 0 {
			parts := strings.Split(string(rest[:end]), ";")
			if len(parts) == 2 {
				h, errH := strconv.Atoi(parts[0])
				w, errW := strconv.Atoi(parts[1])
				if errH == nil && errW == nil && w > 0 && h > 0 {
					cellW, cellH = w, h
				}
			}
		}
	}
	return xtversion, cellW, cellH
}

func resolveTerminalLabel(info terminalInfo) string {
	switch {
	case info.XTVersion != "":
		return info.XTVersion
	case info.TermProgram != "" && info.TermVersion != "":
		return info.TermProgram + " " + info.TermVersion
	case info.TermProgram != "":
		return info.TermProgram
	case info.Term != "":
		return info.Term
	default:
		return "unknown"
	}
}

func parseCellPxEnv(val string) (w, h int, ok bool) {
	ws, hs, found := strings.Cut(strings.TrimSpace(val), "x")
	if !found {
		return 0, 0, false
	}
	w, errW := strconv.Atoi(ws)
	h, errH := strconv.Atoi(hs)
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func gitHeadInfo(ctx context.Context) (string, bool) {
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	commit := "unknown"
	if out, err := exec.CommandContext(tctx, "git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		commit = strings.TrimSpace(string(out))
	}
	dirty := false
	if out, err := exec.CommandContext(tctx, "git", "status", "--porcelain").Output(); err == nil && len(bytes.TrimSpace(out)) > 0 {
		dirty = true
	}
	return commit, dirty
}

func detectBrowserVersion(ctx context.Context, extraFlags []string) string {
	candidates := []string{}
	if b := detectFlagValue(extraFlags, "--browser", ""); b != "" {
		candidates = append(candidates, b)
	}
	for _, env := range []string{"NYALA_BROWSER", "CHROME_PATH"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			candidates = append(candidates, v)
		}
	}
	candidates = append(candidates, "chromium", "google-chrome", "chromium-browser")
	for _, bin := range candidates {
		path, err := exec.LookPath(bin)
		if err != nil {
			continue
		}
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		//nolint:gosec // candidate comes from explicit browser flag or standard Chromium binary name
		out, err := exec.CommandContext(tctx, path, "--version").Output()
		cancel()
		if err == nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				return s
			}
		}
	}
	return ""
}

func detectFlagValue(args []string, name, fallback string) string {
	prefix := name + "="
	for i, arg := range args {
		if v, ok := strings.CutPrefix(arg, prefix); ok {
			return v
		}
		if arg == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return fallback
}

func isUncapped(args []string) bool {
	for _, arg := range args {
		if arg == "--disable-frame-rate-limit" || strings.HasPrefix(arg, "--disable-frame-rate-limit=") {
			return true
		}
	}
	return false
}

func formatMarkdownRow(r benchReport) string {
	deliveredPct := 0.0
	if r.FPS.InFrames > 0 {
		deliveredPct = 100.0 * float64(r.FPS.OutFrames) / float64(r.FPS.InFrames)
		if math.IsNaN(deliveredPct) || math.IsInf(deliveredPct, 0) {
			deliveredPct = 0
		}
	}
	backendDesc := r.BackendFlag
	if r.SixelMotionAdapted {
		backendDesc = fmt.Sprintf("%s (motion-adapted up to %gx)", backendDesc, r.SixelMaxDownscale)
	}
	surface := fmt.Sprintf("%dx%d (%dx%d @ %dx%dpx)",
		r.Terminal.SurfaceW, r.Terminal.SurfaceH,
		r.Terminal.Cols, r.Terminal.Rows,
		r.Terminal.CellW, r.Terminal.CellH)
	return fmt.Sprintf("| %s | %s | %s | %s | %s | %.1f | %.1f | %.1f | %.1f ms / %.1f ms / %.1f ms | %d of %d (%.1f%%) |",
		r.Workload,
		surface,
		backendDesc,
		r.Terminal.Label,
		r.CapMode,
		r.FPS.InMeanFPS,
		r.FPS.OutMeanFPS,
		r.FPS.OutMedianFPS,
		r.FPS.InDecodeMeanMS,
		r.FPS.OutEncodeMeanMS,
		r.FPS.OutWriteMeanMS,
		r.FPS.OutFrames,
		r.FPS.InFrames,
		deliveredPct)
}

func formatMarkdownReport(r benchReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Nyala Live Benchmark (%s)\n\n", r.TimestampUTC)
	fmt.Fprintf(&b, "- Commit: `%s` (dirty=%t)\n", r.GitCommit, r.GitDirty)
	fmt.Fprintf(&b, "- Host: `%s/%s`, CPU: %s, Go: `%s`\n", r.OS, r.Arch, r.CPU, r.GoVersion)
	if r.BrowserVersion != "" {
		fmt.Fprintf(&b, "- Browser: `%s`\n", r.BrowserVersion)
	}
	fmt.Fprintf(&b, "- Terminal: `%s` (`%dx%d` cells, `%dx%d` px/cell, `%dx%d` px surface)\n",
		r.Terminal.Label, r.Terminal.Cols, r.Terminal.Rows, r.Terminal.CellW, r.Terminal.CellH, r.Terminal.SurfaceW, r.Terminal.SurfaceH)
	fmt.Fprintf(&b, "- Workload: `%s` (`%s`), backend: `%s`, cap: `%s`, wall: `%.2fs`\n",
		r.Workload, r.Target, r.BackendFlag, r.CapMode, r.FPS.WallSeconds)
	if r.SixelMotionAdapted {
		fmt.Fprintf(&b, "- Sixel motion adaptation: active (max downscale factor `%gx`, full 256 colours)\n", r.SixelMaxDownscale)
	}
	if r.GeometryWarning != "" {
		fmt.Fprintf(&b, "- Geometry warning: %s\n", r.GeometryWarning)
	}
	b.WriteString("\n| Workload | Surface | Backend | Terminal | Cap | In FPS | Out Mean | Out Median | Decode / Encode / Write | Output Frames |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|\n")
	b.WriteString(r.MarkdownSummaryRow)
	b.WriteString("\n")
	return b.String()
}

func buildReportStem(t time.Time, termLabel, backend string, surfW, surfH int, label string) string {
	parts := []string{
		t.Format("20060102-150405Z"),
		slugify(termLabel),
		slugify(backend),
		fmt.Sprintf("%dx%d", surfW, surfH),
	}
	if label != "" {
		parts = append(parts, slugify(label))
	}
	return strings.Join(parts, "-")
}

func slugify(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "unknown"
	}
	return out
}
