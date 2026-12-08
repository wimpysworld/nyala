//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"

	cterm "github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

func openTTY() (ttyPair, error) {
	// Prefer the inherited PTY (os.Stdin/os.Stdout, e.g. /dev/ttysNNN on macOS)
	// over /dev/tty: on Darwin, poll(2) on /dev/tty returns POLLNVAL, which
	// causes nyala's key reader to treat stdin as closed immediately.
	if cterm.IsTerminal(os.Stdin.Fd()) && cterm.IsTerminal(os.Stdout.Fd()) {
		return ttyPair{in: os.Stdin, out: os.Stdout, owned: false}, nil
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return ttyPair{}, fmt.Errorf("open /dev/tty (run in an interactive host terminal): %w", err)
	}
	if !cterm.IsTerminal(tty.Fd()) {
		_ = tty.Close()
		return ttyPair{}, errors.New("/dev/tty is not an interactive terminal")
	}
	return ttyPair{in: tty, out: tty, owned: true}, nil
}

func openAndProbeTTY(waitSettle bool, expect resolution) (ttyPair, terminalInfo, error) {
	tty, err := openTTY()
	if err != nil {
		return ttyPair{}, terminalInfo{}, err
	}
	fd := int(tty.in.Fd())

	ws, err := readSettledWinsize(fd, waitSettle, expect)
	if err != nil {
		_ = tty.Close()
		return ttyPair{}, terminalInfo{}, fmt.Errorf("read terminal size: %w", err)
	}
	if ws.Col == 0 || ws.Row == 0 {
		_ = tty.Close()
		return ttyPair{}, terminalInfo{}, fmt.Errorf("read terminal size: terminal reported zero dimensions (%dx%d)", ws.Col, ws.Row)
	}

	info := terminalInfo{
		Cols:        int(ws.Col),
		Rows:        int(ws.Row),
		TermProgram: os.Getenv("TERM_PROGRAM"),
		TermVersion: os.Getenv("TERM_PROGRAM_VERSION"),
		Term:        os.Getenv("TERM"),
	}
	if ws.Xpixel > 0 && ws.Ypixel > 0 {
		info.CellW = int(ws.Xpixel) / info.Cols
		info.CellH = int(ws.Ypixel) / info.Rows
	}

	// Probe XTVERSION and CSI 16t behind a DA1 fence before launching Nyala.
	if oldState, err := cterm.MakeRaw(tty.in.Fd()); err == nil {
		_, _ = tty.out.WriteString("\x1b[16t\x1b[>0q\x1b[c")
		raw := readProbeUntilDA1(fd, 250*time.Millisecond)
		_ = cterm.Restore(tty.in.Fd(), oldState)

		xt, cw, ch := parseTerminalProbe(raw)
		info.XTVersion = xt
		if cw > 0 && ch > 0 {
			info.CellW, info.CellH = cw, ch
		}
	}

	if cw, ch, ok := parseCellPxEnv(os.Getenv("NYALA_CELL_PX")); ok {
		info.CellW, info.CellH = cw, ch
	}
	if info.CellW <= 0 || info.CellH <= 0 {
		info.CellW, info.CellH = 8, 16
	}
	info.SurfaceW = info.Cols * info.CellW
	info.SurfaceH = info.Rows * info.CellH
	info.Label = resolveTerminalLabel(info)
	return tty, info, nil
}

// readSettledWinsize reads TIOCGWINSZ, waiting briefly when spawned inside a
// fresh terminal window so tiling compositors like MangoWM finish applying
// floating size rules before the benchmark probes geometry.
func readSettledWinsize(fd int, waitSettle bool, expect resolution) (*unix.Winsize, error) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || !waitSettle {
		return ws, err
	}
	start := time.Now()
	deadline := start.Add(4000 * time.Millisecond)
	prev := *ws
	stable := 0
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		cur, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
		if err != nil || cur.Col == 0 || cur.Row == 0 {
			stable = 0
			continue
		}
		ws = cur
		if *cur == prev {
			stable++
		} else {
			prev = *cur
			stable = 0
		}
		if expect.W > 0 && expect.H > 0 && cur.Xpixel > 0 && cur.Ypixel > 0 {
			dw := int(cur.Xpixel) - expect.W
			if dw < 0 {
				dw = -dw
			}
			dh := int(cur.Ypixel) - expect.H
			if dh < 0 {
				dh = -dh
			}
			if dw <= 32 && dh <= 48 && stable >= 3 && time.Since(start) >= 250*time.Millisecond {
				return cur, nil
			}
		} else if time.Since(start) >= 800*time.Millisecond && stable >= 4 {
			return cur, nil
		}
	}
	return ws, nil
}

func readProbeUntilDA1(fd int, timeout time.Duration) []byte {
	deadline := time.Now().Add(timeout)
	var buf []byte
	tmp := make([]byte, 512)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return buf
		}
		ms := int(rem.Milliseconds())
		if ms <= 0 {
			ms = 1
		}
		//nolint:gosec // fd is an open /dev/tty descriptor
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, ms)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return buf
		}
		if n == 0 {
			return buf
		}
		nr, rerr := unix.Read(fd, tmp)
		if nr > 0 {
			buf = append(buf, tmp[:nr]...)
			if hasDA1Reply(buf) {
				return buf
			}
		}
		if rerr != nil {
			return buf
		}
	}
}

func hasDA1Reply(buf []byte) bool {
	for i := 0; i < len(buf); i++ {
		idx := bytes.Index(buf[i:], []byte("\x1b[?"))
		if idx < 0 {
			return false
		}
		j := i + idx + 3
		digits := false
		for j < len(buf) && ((buf[j] >= '0' && buf[j] <= '9') || buf[j] == ';') {
			if buf[j] >= '0' && buf[j] <= '9' {
				digits = true
			}
			j++
		}
		if digits && j < len(buf) && buf[j] == 'c' {
			return true
		}
		i += idx + 2
	}
	return false
}

func runNyalaTimed(ctx context.Context, tty ttyPair, binPath string, nyalaArgs []string, rawLogPath string, warmupTimeout, duration time.Duration) error {
	//nolint:gosec // rawLogPath is created by os.CreateTemp inside outDir
	logFile, err := os.OpenFile(rawLogPath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open raw log: %w", err)
	}
	defer func() { _ = logFile.Close() }()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	//nolint:gosec // binPath is the configured local nyala executable
	cmd := exec.CommandContext(runCtx, binPath, nyalaArgs...)
	cmd.Cancel = func() error {
		return cmd.Process.Signal(os.Interrupt)
	}
	cmd.WaitDelay = 3 * time.Second
	cmd.Stdin = tty.in
	cmd.Stdout = tty.out
	cmd.Stderr = logFile
	baseEnv := os.Environ()
	env := make([]string, 0, len(baseEnv)+2)
	for _, kv := range baseEnv {
		if key, _, ok := strings.Cut(kv, "="); ok && key == "NYALA_REMOTE_DEBUGGING_URL" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "NYALA_FPS_TIMING=1", "NYALA_DEBUG_TIMING=1")
	cmd.Env = env

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", binPath, err)
	}

	waitDone := make(chan error, 1)
	childDone := make(chan struct{})
	go func() {
		err := cmd.Wait()
		close(childDone)
		waitDone <- err
	}()

	// Wait for first frame emitted within warmupTimeout, then measure for
	// duration, then send SIGUSR1 so Nyala exits cleanly and writes its fps
	// summary. On warmup timeout, cancel the run (SIGINT + WaitDelay) so Nyala
	// shuts down cleanly and the run fails rather than accepting a short window.
	var warmupErr error
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		ready, err := waitForFirstFrame(ctx, childDone, rawLogPath, warmupTimeout)
		if err != nil {
			warmupErr = err
			cancelRun()
			return
		}
		if !ready {
			return
		}
		timer := time.NewTimer(duration)
		defer timer.Stop()
		select {
		case <-childDone:
		case <-ctx.Done():
		case <-timer.C:
			_ = cmd.Process.Signal(syscall.SIGUSR1)
		}
	}()

	waitErr := <-waitDone
	<-watcherDone
	_ = logFile.Close()
	if warmupErr != nil {
		return attachRawStderr(warmupErr, rawLogPath)
	}
	if waitErr != nil {
		return attachRawStderr(fmt.Errorf("nyala exited with error: %w", waitErr), rawLogPath)
	}
	return nil
}

func attachRawStderr(err error, rawLogPath string) error {
	//nolint:gosec // rawLogPath is created by os.CreateTemp inside outDir
	rawBytes, readErr := os.ReadFile(rawLogPath)
	if readErr != nil {
		return err
	}
	rawText := strings.TrimSpace(string(rawBytes))
	if rawText == "" {
		return err
	}
	return fmt.Errorf("%w\nraw stderr log:\n%s", err, rawText)
}

func waitForFirstFrame(ctx context.Context, childDone <-chan struct{}, rawLogPath string, timeout time.Duration) (bool, error) {
	hasFirstFrame := func() bool {
		//nolint:gosec // rawLogPath is created by os.CreateTemp inside outDir
		data, err := os.ReadFile(rawLogPath)
		return err == nil && bytes.Contains(data, []byte("nyala timing: first frame emitted"))
	}
	if hasFirstFrame() {
		return true, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-childDone:
			return false, nil
		case <-ctx.Done():
			return false, nil
		case <-timer.C:
			if hasFirstFrame() {
				return true, nil
			}
			select {
			case <-childDone:
				return false, nil
			case <-ctx.Done():
				return false, nil
			default:
				return false, fmt.Errorf("timed out after %s waiting for first frame", timeout)
			}
		case <-ticker.C:
			if hasFirstFrame() {
				return true, nil
			}
		}
	}
}

func hostCPUModel(ctx context.Context) string {
	switch runtime.GOOS {
	case "linux":
		data, err := os.ReadFile("/proc/cpuinfo")
		if err != nil {
			return "unknown"
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.HasPrefix(line, "model name") {
				if _, val, ok := strings.Cut(line, ":"); ok {
					return strings.TrimSpace(val)
				}
			}
		}
	case "darwin":
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(tctx, "sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				return s
			}
		}
	}
	return "unknown"
}
