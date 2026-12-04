// Package sshtunnel manages an OpenSSH dynamic SOCKS5 port-forwarding tunnel
// bound to a free loopback port on 127.0.0.1. On Unix it runs a per-session
// ControlMaster and closes it with -O exit; on Windows it manages a child ssh
// process directly.
package sshtunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	socksPollInterval = 25 * time.Millisecond
	socksDialTimeout  = 200 * time.Millisecond
)

// commandFactory constructs the ssh exec.Cmd. Production runs "ssh" from PATH;
// tests replace it with the test binary to exercise process lifecycle
// hermetically across platforms.
var commandFactory = defaultSSHCommand

func defaultSSHCommand(ctx context.Context, args []string) *exec.Cmd {
	//nolint:gosec // target is validated by ValidateTarget and separated with "--".
	return exec.CommandContext(ctx, "ssh", args...)
}

// Tunnel represents an active SSH dynamic SOCKS5 tunnel. Call Close to stop the
// tunnel and remove any control socket directory; Close is safe to call more
// than once.
type Tunnel struct {
	socksAddr string

	closeOnce sync.Once
	closeErr  error
	closeFn   func() error
}

// ValidateTarget checks that target is a safe SSH destination (host, user@host,
// or SSH config alias). It rejects empty values, leading hyphens, whitespace,
// control characters, invalid UTF-8, path separators, dot segments, multiple @
// signs, empty user or host components, and a host part starting with a hyphen.
func ValidateTarget(target string) error {
	if target == "" {
		return errors.New("ssh target cannot be empty")
	}
	if !utf8.ValidString(target) {
		return errors.New("ssh target must be valid UTF-8")
	}
	if strings.HasPrefix(target, "-") {
		return errors.New("ssh target cannot start with '-'")
	}
	if target == "." || target == ".." {
		return errors.New("ssh target cannot be '.' or '..'")
	}
	for _, r := range target {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("ssh target cannot contain whitespace or control characters")
		}
		if r == '/' || r == '\\' {
			return errors.New("ssh target cannot contain path separators")
		}
	}
	if strings.Count(target, "@") > 1 {
		return errors.New("ssh target cannot contain more than one '@'")
	}
	if user, host, hasAt := strings.Cut(target, "@"); hasAt {
		if user == "" || host == "" {
			return errors.New("ssh target requires both user and host around '@'")
		}
		if strings.HasPrefix(host, "-") {
			return errors.New("ssh target host cannot start with '-'")
		}
		if host == "." || host == ".." {
			return errors.New("ssh target host cannot be '.' or '..'")
		}
	}
	return nil
}

// Start allocates a free loopback TCP port on 127.0.0.1, launches an OpenSSH
// dynamic SOCKS5 tunnel to target, and waits until the local SOCKS5 port
// accepts TCP connections. When tty is non-nil it is wired to ssh stdin so
// interactive passphrase, password, and host-key prompts work before the
// viewer enters raw mode.
func Start(ctx context.Context, target string, tty *os.File) (*Tunnel, error) {
	if err := ValidateTarget(target); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	socksAddr, err := reserveLoopbackAddr(ctx)
	if err != nil {
		return nil, err
	}
	return startPlatform(ctx, target, socksAddr, tty)
}

// SOCKSAddr returns the loopback host:port address of the local SOCKS5 proxy,
// or an empty string for a nil Tunnel.
func (t *Tunnel) SOCKSAddr() string {
	if t == nil {
		return ""
	}
	return t.socksAddr
}

// Close tears down the SSH tunnel and removes any temporary control socket
// directory. It is idempotent and safe to call on a nil Tunnel.
func (t *Tunnel) Close() error {
	if t == nil {
		return nil
	}
	t.closeOnce.Do(func() {
		if t.closeFn != nil {
			t.closeErr = t.closeFn()
		}
	})
	return t.closeErr
}

// reserveLoopbackAddr binds an ephemeral TCP listener on 127.0.0.1:0, records
// the assigned address, and closes the listener so ssh can bind the port.
func reserveLoopbackAddr(ctx context.Context) (string, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("allocate loopback port for ssh tunnel: %w", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		return "", fmt.Errorf("release loopback port %s: %w", addr, err)
	}
	return addr, nil
}

// waitForSOCKS polls addr with TCP dials until a connection succeeds or ctx
// ends.
func waitForSOCKS(ctx context.Context, addr string) error {
	dialer := &net.Dialer{Timeout: socksDialTimeout}
	ticker := time.NewTicker(socksPollInterval)
	defer ticker.Stop()
	for {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
