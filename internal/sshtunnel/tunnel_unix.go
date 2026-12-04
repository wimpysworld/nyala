//go:build !windows

package sshtunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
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
		if exitErr != nil && controlSocketAlive(controlPath) {
			return fmt.Errorf("%w (control socket %s retained)", exitErr, controlPath)
		}
		removeErr := os.RemoveAll(controlDir)
		return errors.Join(exitErr, removeErr)
	}

	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		openErr := fmt.Errorf("open %s: %w", os.DevNull, err)
		if removeErr := os.RemoveAll(controlDir); removeErr != nil {
			return nil, errors.Join(openErr, removeErr)
		}
		return nil, openErr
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
		startErr := fmt.Errorf("start ssh tunnel to %s: %w", target, err)
		if ctxErr := ctx.Err(); ctxErr != nil {
			startErr = fmt.Errorf("start ssh tunnel to %s: %w", target, ctxErr)
		}
		if cleanupErr := cleanup(); cleanupErr != nil {
			return nil, errors.Join(startErr, cleanupErr)
		}
		return nil, startErr
	}

	readyCtx, cancelReady := context.WithTimeout(ctx, readyTimeout)
	err = waitForSOCKS(readyCtx, socksAddr)
	cancelReady()
	if err != nil {
		waitErr := fmt.Errorf("wait for ssh SOCKS5 proxy on %s: %w", socksAddr, err)
		if cleanupErr := cleanup(); cleanupErr != nil {
			return nil, errors.Join(waitErr, cleanupErr)
		}
		return nil, waitErr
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

// controlSocketAlive probes controlPath to tell a still-listening ControlMaster
// apart from a stale or absent socket file after -O exit fails.
func controlSocketAlive(controlPath string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), socksDialTimeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", controlPath)
	if err != nil {
		return errors.Is(err, context.DeadlineExceeded)
	}
	_ = conn.Close()
	return true
}
