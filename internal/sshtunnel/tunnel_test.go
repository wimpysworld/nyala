package sshtunnel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestHelperSSHProcess acts as a cross-platform fake ssh executable for T3
// tests when NYALA_TEST_SSH_HELPER is set.
func TestHelperSSHProcess(t *testing.T) {
	mode := os.Getenv("NYALA_TEST_SSH_HELPER")
	switch mode {
	case "":
		return
	case "daemon":
		os.Exit(runFakeSSHDaemon())
	case "run":
		os.Exit(runFakeSSHCommand())
	default:
		os.Exit(2)
	}
}

func writeHelperFile(path, content string) {
	if path == "" {
		return
	}
	//nolint:gosec // Test-controlled temp path passed from installFakeSSH.
	_ = os.WriteFile(path, []byte(content), 0o600)
}

func runFakeSSHDaemon() int {
	socksAddr := os.Getenv("NYALA_TEST_SSH_SOCKS")
	ctlPath := os.Getenv("NYALA_TEST_SSH_CTL")
	readyFile := os.Getenv("NYALA_TEST_SSH_READY")
	exitedFile := os.Getenv("NYALA_TEST_SSH_EXITED")
	skipBind := os.Getenv("NYALA_TEST_SSH_SKIP_BIND") == "1"

	var lc net.ListenConfig
	ctlLn, err := lc.Listen(context.Background(), "unix", ctlPath)
	if err != nil {
		return 11
	}
	defer ctlLn.Close()

	var socksLn net.Listener
	if !skipBind && socksAddr != "" {
		socksLn, err = lc.Listen(context.Background(), "tcp", socksAddr)
		if err != nil {
			return 12
		}
		defer socksLn.Close()
		go func() {
			for {
				conn, err := socksLn.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
	}

	writeHelperFile(readyFile, "ready")

	for {
		conn, err := ctlLn.Accept()
		if err != nil {
			break
		}
		buf := make([]byte, 16)
		n, _ := conn.Read(buf)
		_ = conn.Close()
		if strings.HasPrefix(string(buf[:n]), "exit") {
			break
		}
	}
	if socksLn != nil {
		_ = socksLn.Close()
	}
	_ = ctlLn.Close()
	writeHelperFile(exitedFile, "exited")
	return 0
}

func runFakeSSHCommand() int {
	sshArgs := extractFakeSSHArgs(os.Args)
	if logPath := os.Getenv("NYALA_TEST_SSH_ARGV_LOG"); logPath != "" {
		if data, err := json.Marshal(sshArgs); err == nil {
			//nolint:gosec // Test-controlled temp path passed from installFakeSSH.
			f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err == nil {
				_, _ = f.Write(append(data, '\n'))
				_ = f.Close()
			}
		}
	}

	var (
		hasFork   bool
		ctlPath   string
		socksAddr string
		ctlCmd    string
	)
	for i := 0; i < len(sshArgs); i++ {
		if sshArgs[i] == "--" {
			break
		}
		switch sshArgs[i] {
		case "-f":
			hasFork = true
		case "-S":
			if i+1 < len(sshArgs) {
				i++
				ctlPath = sshArgs[i]
			}
		case "-D":
			if i+1 < len(sshArgs) {
				i++
				socksAddr = sshArgs[i]
			}
		case "-O":
			if i+1 < len(sshArgs) {
				i++
				ctlCmd = sshArgs[i]
			}
		}
	}

	behavior := os.Getenv("NYALA_TEST_SSH_BEHAVIOR")
	if ctlCmd == "exit" {
		if behavior == "hang-cancel-exit-fail" {
			return 22
		}
		dialer := &net.Dialer{Timeout: 2 * time.Second}
		conn, err := dialer.DialContext(context.Background(), "unix", ctlPath)
		if err != nil {
			return 21
		}
		_, _ = conn.Write([]byte("exit\n"))
		buf := make([]byte, 16)
		_, _ = conn.Read(buf)
		_ = conn.Close()
		return 0
	}

	switch behavior {
	case "fail-after-socket":
		writeHelperFile(ctlPath, "stale-socket")
		return 1
	case "hang-cancel", "hang-cancel-exit-fail":
		if hasFork && ctlPath != "" {
			return spawnFakeDaemon(socksAddr, ctlPath, true)
		}
		writeHelperFile(os.Getenv("NYALA_TEST_SSH_READY"), "ready")
		// Avoid select {}: it trips Go's all-goroutines-asleep deadlock panic (exit status 2) in the helper subprocess.
		time.Sleep(time.Minute)
		return 17
	default:
		if hasFork && ctlPath != "" {
			return spawnFakeDaemon(socksAddr, ctlPath, false)
		}
		var lc net.ListenConfig
		ln, err := lc.Listen(context.Background(), "tcp", socksAddr)
		if err != nil {
			return 13
		}
		defer ln.Close()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return 0
			}
			_ = conn.Close()
		}
	}
}

func spawnFakeDaemon(socksAddr, ctlPath string, skipBind bool) int {
	readyFile := os.Getenv("NYALA_TEST_SSH_READY")
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return 14
	}
	defer devNull.Close()

	//nolint:gosec // Re-executes the Go test binary in hermetic unit tests.
	cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestHelperSSHProcess$")
	env := append(os.Environ(),
		"NYALA_TEST_SSH_HELPER=daemon",
		"NYALA_TEST_SSH_SOCKS="+socksAddr,
		"NYALA_TEST_SSH_CTL="+ctlPath,
	)
	if skipBind {
		env = append(env, "NYALA_TEST_SSH_SKIP_BIND=1")
	}
	cmd.Env = env
	cmd.Stdin = devNull
	cmd.Stdout = devNull
	cmd.Stderr = devNull
	if err := cmd.Start(); err != nil {
		return 15
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		//nolint:gosec // Test-controlled temp path passed from installFakeSSH.
		if _, err := os.Stat(readyFile); err == nil {
			return 0
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	return 16
}

func extractFakeSSHArgs(argv []string) []string {
	idx := slices.Index(argv, "--")
	if idx < 0 || idx+1 >= len(argv) {
		return nil
	}
	return argv[idx+1:]
}

type fakeSSHFixture struct {
	argvLog    string
	readyFile  string
	exitedFile string
}

func installFakeSSH(t *testing.T, behavior string) fakeSSHFixture {
	t.Helper()
	dir := t.TempDir()
	fix := fakeSSHFixture{
		argvLog:    filepath.Join(dir, "argv.jsonl"),
		readyFile:  filepath.Join(dir, "daemon.ready"),
		exitedFile: filepath.Join(dir, "daemon.exited"),
	}
	prev := commandFactory
	commandFactory = func(ctx context.Context, args []string) *exec.Cmd {
		cmdArgs := append([]string{"-test.run=^TestHelperSSHProcess$", "--"}, args...)
		//nolint:gosec // Invokes the compiled test binary in hermetic unit tests.
		cmd := exec.CommandContext(ctx, os.Args[0], cmdArgs...)
		cmd.Env = append(os.Environ(),
			"NYALA_TEST_SSH_HELPER=run",
			"NYALA_TEST_SSH_BEHAVIOR="+behavior,
			"NYALA_TEST_SSH_ARGV_LOG="+fix.argvLog,
			"NYALA_TEST_SSH_READY="+fix.readyFile,
			"NYALA_TEST_SSH_EXITED="+fix.exitedFile,
		)
		return cmd
	}
	t.Cleanup(func() { commandFactory = prev })
	return fix
}

func readArgvLog(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open argv log: %v", err)
	}
	defer f.Close()
	var calls [][]string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var args []string
		if err := json.Unmarshal(sc.Bytes(), &args); err != nil {
			t.Fatalf("unmarshal argv line %q: %v", sc.Text(), err)
		}
		calls = append(calls, args)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan argv log: %v", err)
	}
	return calls
}

func flagValue(args []string, flag string) string {
	for i := range len(args) - 1 {
		if args[i] == "--" {
			return ""
		}
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func assertTCPClosed(t *testing.T, addr string) {
	t.Helper()
	dialer := &net.Dialer{Timeout: 100 * time.Millisecond}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := dialer.DialContext(context.Background(), "tcp", addr)
		if err != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("SOCKS5 port %s still accepts TCP connections after Close", addr)
}

// TestTunnelLifecycleAndTeardown covers T3: normal start, argv ordering with
// "--" before target, TCP readiness, and idempotent teardown with zero leaked
// background processes or leftover control socket directories.
func TestTunnelLifecycleAndTeardown(t *testing.T) {
	fix := installFakeSSH(t, "normal")
	const target = "alice@dev.example.com"

	tunnel, err := Start(context.Background(), target, nil)
	if err != nil {
		t.Fatalf("Start(%q): %v", target, err)
	}
	addr := tunnel.SOCKSAddr()
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("SOCKSAddr() = %q, want 127.0.0.1:<port>", addr)
	}

	calls := readArgvLog(t, fix.argvLog)
	if len(calls) != 1 {
		t.Fatalf("ssh invocations after Start = %d, want 1", len(calls))
	}
	startArgs := calls[0]

	// Verify "--" immediately precedes target so target cannot inject options.
	if n := len(startArgs); n < 2 || startArgs[n-2] != "--" || startArgs[n-1] != target {
		t.Fatalf("start argv tail = %v, want [\"--\", %q]", startArgs, target)
	}
	if got := flagValue(startArgs, "-D"); got != addr {
		t.Errorf("-D = %q, want %q", got, addr)
	}

	var controlDir, controlPath string
	if runtime.GOOS != "windows" {
		controlPath = flagValue(startArgs, "-S")
		if controlPath == "" {
			t.Fatalf("start argv %v missing -S control path", startArgs)
		}
		controlDir = filepath.Dir(controlPath)
		info, err := os.Stat(controlDir)
		if err != nil {
			t.Fatalf("stat controlDir %q: %v", controlDir, err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("controlDir mode = %04o, want 0700", perm)
		}
		wantStart := []string{
			"-f", "-N", "-M",
			"-S", controlPath,
			"-D", addr,
			"-o", "ExitOnForwardFailure=yes",
			"-o", "ServerAliveInterval=15",
			"-o", "ServerAliveCountMax=3",
			"--", target,
		}
		if !slices.Equal(startArgs, wantStart) {
			t.Errorf("start argv = %v, want %v", startArgs, wantStart)
		}
	} else {
		wantStart := []string{
			"-N",
			"-D", addr,
			"-o", "ExitOnForwardFailure=yes",
			"-o", "ServerAliveInterval=15",
			"-o", "ServerAliveCountMax=3",
			"--", target,
		}
		if !slices.Equal(startArgs, wantStart) {
			t.Errorf("start argv = %v, want %v", startArgs, wantStart)
		}
	}

	if err := tunnel.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	// Close must be idempotent so both defer and signal handlers can invoke it.
	if err := tunnel.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	assertTCPClosed(t, addr)

	if runtime.GOOS != "windows" {
		waitForFile(t, fix.exitedFile, 2*time.Second)
		if _, err := os.Lstat(controlDir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("controlDir %q still exists after Close: stat err = %v", controlDir, err)
		}
		calls = readArgvLog(t, fix.argvLog)
		if len(calls) != 2 {
			t.Fatalf("ssh invocations after two Close calls = %d, want 2 (start + one exit)", len(calls))
		}
		wantExit := []string{"-S", controlPath, "-O", "exit", "--", target}
		if !slices.Equal(calls[1], wantExit) {
			t.Errorf("exit argv = %v, want %v", calls[1], wantExit)
		}
	}
}

// TestTunnelStartupFailureCleansUpControlDir covers T3: a failed ssh startup
// after creating the control socket must still remove the control directory.
func TestTunnelStartupFailureCleansUpControlDir(t *testing.T) {
	fix := installFakeSSH(t, "fail-after-socket")

	tunnel, err := Start(context.Background(), "devbox", nil)
	if err == nil {
		_ = tunnel.Close()
		t.Fatal("Start with failing ssh = nil, want error")
	}

	calls := readArgvLog(t, fix.argvLog)
	if len(calls) == 0 {
		t.Fatal("expected at least one ssh invocation")
	}
	if runtime.GOOS != "windows" {
		controlPath := flagValue(calls[0], "-S")
		if controlPath == "" {
			t.Fatalf("start argv %v missing -S control path", calls[0])
		}
		controlDir := filepath.Dir(controlPath)
		if _, statErr := os.Lstat(controlDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("controlDir %q leaked after startup failure: stat err = %v", controlDir, statErr)
		}
	}
}

// TestTunnelContextCancellationTearsDownProcessAndControlDir covers T3:
// cancelling ctx while waiting for SOCKS5 readiness must terminate the tunnel
// process and remove the control directory.
func TestTunnelContextCancellationTearsDownProcessAndControlDir(t *testing.T) {
	fix := installFakeSSH(t, "hang-cancel")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(fix.readyFile); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	tunnel, err := Start(ctx, "devbox", nil)
	if err == nil {
		_ = tunnel.Close()
		t.Fatal("Start with cancelled context = nil, want error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Start error = %v, want context.Canceled", err)
	}

	if runtime.GOOS != "windows" {
		waitForFile(t, fix.exitedFile, 2*time.Second)
		calls := readArgvLog(t, fix.argvLog)
		if len(calls) < 2 {
			t.Fatalf("ssh invocations = %d, want start + exit rollback", len(calls))
		}
		controlPath := flagValue(calls[0], "-S")
		controlDir := filepath.Dir(controlPath)
		if _, statErr := os.Lstat(controlDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("controlDir %q leaked after context cancellation: stat err = %v", controlDir, statErr)
		}
	}
}

// TestTunnelStartupCleanupFailurePreservesErrorAndLiveSocket verifies that when
// rollback -O exit fails while the Unix ControlMaster is still listening, Start
// reports the cleanup error alongside the startup error and retains the live
// control socket instead of deleting the only handle to the running master.
func TestTunnelStartupCleanupFailurePreservesErrorAndLiveSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix ControlMaster only")
	}

	fix := installFakeSSH(t, "hang-cancel-exit-fail")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(fix.readyFile); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	tunnel, err := Start(ctx, "devbox", nil)
	if err == nil {
		_ = tunnel.Close()
		t.Fatal("Start with cancelled context and failing -O exit = nil, want error")
	}

	calls := readArgvLog(t, fix.argvLog)
	if len(calls) < 2 {
		t.Fatalf("ssh invocations = %d, want start + exit rollback", len(calls))
	}
	controlPath := flagValue(calls[0], "-S")
	if controlPath == "" {
		t.Fatalf("start argv %v missing -S control path", calls[0])
	}
	controlDir := filepath.Dir(controlPath)
	t.Cleanup(func() {
		dialer := &net.Dialer{Timeout: 2 * time.Second}
		if conn, dialErr := dialer.DialContext(context.Background(), "unix", controlPath); dialErr == nil {
			_, _ = conn.Write([]byte("exit\n"))
			_ = conn.Close()
			waitForFile(t, fix.exitedFile, 2*time.Second)
		}
		_ = os.RemoveAll(controlDir)
	})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Start error = %v, want context.Canceled", err)
	}
	if !strings.Contains(err.Error(), "stop ssh tunnel to devbox") {
		t.Errorf("Start error = %q, want rollback -O exit failure included", err)
	}
	if _, statErr := os.Lstat(controlPath); statErr != nil {
		t.Errorf("live controlPath %q was removed despite failed -O exit: %v", controlPath, statErr)
	}
	if _, statErr := os.Stat(fix.exitedFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("daemon exited unexpectedly before manual shutdown: stat err = %v", statErr)
	}
}
