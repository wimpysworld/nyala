//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const detachedMainEnv = "NYALA_TEST_DETACHED_MAIN"

// TestDetachedInvocationHelper re-execs main inside a detached session with
// CLI arguments forwarded after "--".
func TestDetachedInvocationHelper(_ *testing.T) {
	if os.Getenv(detachedMainEnv) != "1" {
		return
	}
	sep := slices.Index(os.Args, "--")
	if sep < 0 {
		fmt.Fprintln(os.Stderr, "missing -- separator in helper args")
		os.Exit(2)
	}
	os.Args = append([]string{"nyala"}, os.Args[sep+1:]...)
	main()
	os.Exit(0)
}

// TestDetachedInvocationWithoutTTY catches hangs or leaked Chromium launches
// when Nyala starts in a detached session with no controlling terminal.
func TestDetachedInvocationWithoutTTY(t *testing.T) {
	dir := t.TempDir()
	markerPath := filepath.Join(dir, "browser-launched")
	browserScript := filepath.Join(dir, "fake-browser")
	script := fmt.Sprintf("#!/bin/sh\n: > %q\nexit 0\n", markerPath)
	if err := os.WriteFile(browserScript, []byte(script), 0o700); err != nil {
		t.Fatalf("write sentinel browser script: %v", err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, executable,
		"-test.run=^TestDetachedInvocationHelper$",
		"--",
		"--browser", browserScript,
		"https://example.com",
	)
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(os.Environ(),
		detachedMainEnv+"=1",
		"NYALA_REMOTE_DEBUGGING_URL=",
	)

	err = cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("detached invocation timed out: %v", ctx.Err())
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("detached invocation err = %v, want exit status 1\nstderr=%q", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "controlling terminal") {
		t.Errorf("stderr = %q, want a clear controlling-terminal error", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if _, statErr := os.Stat(markerPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("sentinel browser marker stat = %v, want browser never launched", statErr)
	}
}
