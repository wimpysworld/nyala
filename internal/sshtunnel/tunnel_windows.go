//go:build windows

package sshtunnel

import (
	"context"
	"errors"
	"fmt"
	"os"
)

func startPlatform(ctx context.Context, target, socksAddr string, tty *os.File) (*Tunnel, error) {
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", os.DevNull, err)
	}
	defer devNull.Close()

	// Use a tunnel-scoped context rather than ctx because the caller cancels
	// ctx once Start returns; the child ssh -N process must outlive Start until
	// Tunnel.Close tears it down.
	procCtx, procCancel := context.WithCancel(context.Background())

	args := []string{
		"-N",
		"-D", socksAddr,
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"--", target,
	}
	cmd := commandFactory(procCtx, args)
	if tty != nil {
		cmd.Stdin = tty
	} else {
		cmd.Stdin = devNull
	}
	cmd.Stdout = devNull
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		procCancel()
		return nil, fmt.Errorf("start ssh tunnel to %s: %w", target, err)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	readyCtx, cancelReady := context.WithCancel(ctx)
	readyErrCh := make(chan error, 1)
	go func() {
		readyErrCh <- waitForSOCKS(readyCtx, socksAddr)
	}()

	stopChild := func() error {
		procCancel()
		var killErr error
		if cmd.Process != nil {
			if kerr := cmd.Process.Kill(); kerr != nil && !errors.Is(kerr, os.ErrProcessDone) {
				killErr = kerr
			}
		}
		<-waitDone
		return killErr
	}

	select {
	case err := <-readyErrCh:
		cancelReady()
		if err == nil {
			return &Tunnel{
				socksAddr: socksAddr,
				closeFn:   stopChild,
			}, nil
		}
		_ = stopChild()
		return nil, fmt.Errorf("wait for ssh SOCKS5 proxy on %s: %w", socksAddr, err)
	case err := <-waitDone:
		cancelReady()
		<-readyErrCh
		procCancel()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("start ssh tunnel to %s: %w", target, ctxErr)
		}
		if err == nil {
			return nil, fmt.Errorf("ssh tunnel to %s exited before opening SOCKS5 proxy on %s", target, socksAddr)
		}
		return nil, fmt.Errorf("start ssh tunnel to %s: %w", target, err)
	}
}
