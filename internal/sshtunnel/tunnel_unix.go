//go:build !windows

package sshtunnel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	// maxControlPathLen keeps <controlDir>/ctl well under macOS's 104-byte
	// sun_path limit, leaving room for OpenSSH's temporary bind suffix.
	maxControlPathLen = 80
	readyTimeout      = 5 * time.Second
	exitTimeout       = 5 * time.Second
)

func startPlatform(ctx context.Context, target, socksAddr string, tty *os.File) (*Tunnel, error) {
	controlDir, controlPath, err := createControlDir()
	if err != nil {
		return nil, err
	}

	cleanup := func() error {
		var exitErr error
		if _, statErr := os.Lstat(controlPath); statErr == nil {
			exitCtx, cancelExit := context.WithTimeout(context.Background(), exitTimeout)
			defer cancelExit()
			exitArgs := []string{"-S", controlPath, "-O", "exit", "--", target}
			exitCmd := commandFactory(exitCtx, exitArgs)
			if out, err := exitCmd.CombinedOutput(); err != nil {
				exitErr = fmt.Errorf("stop ssh tunnel to %s: %w (%s)", target, err, string(out))
			}
		}
		removeErr := os.RemoveAll(controlDir)
		return errors.Join(exitErr, removeErr)
	}

	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		_ = os.RemoveAll(controlDir)
		return nil, fmt.Errorf("open %s: %w", os.DevNull, err)
	}
	defer devNull.Close()

	args := []string{
		"-f", "-N", "-M",
		"-S", controlPath,
		"-D", socksAddr,
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"--", target,
	}
	cmd := commandFactory(ctx, args)
	if tty != nil {
		cmd.Stdin = tty
	} else {
		cmd.Stdin = devNull
	}
	cmd.Stdout = devNull
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		_ = cleanup()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("start ssh tunnel to %s: %w", target, ctxErr)
		}
		return nil, fmt.Errorf("start ssh tunnel to %s: %w", target, err)
	}

	readyCtx, cancelReady := context.WithTimeout(ctx, readyTimeout)
	err = waitForSOCKS(readyCtx, socksAddr)
	cancelReady()
	if err != nil {
		_ = cleanup()
		return nil, fmt.Errorf("wait for ssh SOCKS5 proxy on %s: %w", socksAddr, err)
	}

	return &Tunnel{
		socksAddr: socksAddr,
		closeFn:   cleanup,
	}, nil
}

func createControlDir() (dir, sock string, err error) {
	base := os.TempDir()
	dir, err = os.MkdirTemp(base, "nyala-ssh-")
	if err != nil {
		return "", "", fmt.Errorf("create ssh control directory: %w", err)
	}
	sock = filepath.Join(dir, "ctl")
	if len(sock) > maxControlPathLen && base != "/tmp" {
		_ = os.RemoveAll(dir)
		dir, err = os.MkdirTemp("/tmp", "nyala-ssh-")
		if err != nil {
			return "", "", fmt.Errorf("create ssh control directory in /tmp: %w", err)
		}
		sock = filepath.Join(dir, "ctl")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", fmt.Errorf("chmod ssh control directory: %w", err)
	}
	return dir, sock, nil
}
