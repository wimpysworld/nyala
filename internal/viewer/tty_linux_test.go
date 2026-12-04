//go:build linux

package viewer

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/wimpysworld/nyala/internal/render"
)

const redirectedTTYEnv = "NYALA_TEST_REDIRECTED_TTY"

// TestRedirectedStdinWithControllingTTYHelper runs inside a child session with
// a PTY as its controlling terminal, piped stdin, and captured stdout. It exits
// directly so Go's testing harness never writes PASS to captured stdout.
func TestRedirectedStdinWithControllingTTYHelper(_ *testing.T) {
	if os.Getenv(redirectedTTYEnv) != "1" {
		return
	}
	tty, closeTTY, err := OpenTTY(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "OpenTTY: %v\n", err)
		os.Exit(2)
	}
	if tty == os.Stdin {
		fmt.Fprintln(os.Stderr, "OpenTTY returned piped stdin instead of /dev/tty")
		os.Exit(3)
	}
	frames := make(chan render.Frame, 1)
	frames <- render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 2, 2))}
	streamErr := Stream(&fakeEngine{frames: frames}, "https://example.com", tty, "auto", "block", "auto", "auto", "dev")
	closeErr := closeTTY()
	if streamErr != nil {
		fmt.Fprintf(os.Stderr, "Stream: %v\n", streamErr)
		os.Exit(4)
	}
	if closeErr != nil {
		fmt.Fprintf(os.Stderr, "closeTTY: %v\n", closeErr)
		os.Exit(5)
	}
	os.Exit(0)
}

// TestRedirectedStdinWithControllingTTY catches startup rejection, unrestored
// termios, or leaked quit summaries on captured stdout when Nyala runs with
// piped stdin under a controlling terminal.
func TestRedirectedStdinWithControllingTTY(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open PTY master: %v", err)
	}
	defer func() { _ = master.Close() }()

	ptn, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("get PTY number: %v", err)
	}
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlock PTY: %v", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptn), os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open PTY slave: %v", err)
	}
	slaveClosed := false
	defer func() {
		if !slaveClosed {
			_ = slave.Close()
		}
	}()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatalf("set PTY size: %v", err)
	}

	beforeTermios, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatalf("read initial termios: %v", err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRedirectedStdinWithControllingTTYHelper$")
	cmd.Stdin = strings.NewReader("piped input\n")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.ExtraFiles = []*os.File{slave}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    3,
	}
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"TERM=xterm-256color",
		redirectedTTYEnv + "=1",
		"NYALA_FPS_TIMING=1",
	}

	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}

	var ttyBuf bytes.Buffer
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		buf := make([]byte, 4096)
		repliedDA1 := false
		sentQuit := false
		for {
			n, rerr := master.Read(buf)
			if n > 0 {
				ttyBuf.Write(buf[:n])
				if !repliedDA1 && bytes.Contains(ttyBuf.Bytes(), []byte("\x1b[c")) {
					repliedDA1 = true
					_, _ = master.WriteString("\x1b[?62c")
				}
				if !sentQuit && bytes.Contains(ttyBuf.Bytes(), []byte(barGlyphHTTPS)) {
					sentQuit = true
					_, _ = master.Write([]byte{0x11}) // Ctrl+Q
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	afterTermios, termiosErr := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	_ = slave.Close()
	slaveClosed = true
	<-drainDone

	if waitErr != nil {
		t.Fatalf("child exited with error: %v\nstderr=%q\ntty=%q", waitErr, stderr.String(), ttyBuf.String())
	}
	if termiosErr != nil {
		t.Fatalf("read restored termios: %v", termiosErr)
	}
	if stdout.Len() != 0 {
		t.Errorf("captured stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(ttyBuf.String(), "nyala fps:") {
		t.Errorf("controlling TTY output missing fps summary: %q", ttyBuf.String())
	}
	if afterTermios.Lflag != beforeTermios.Lflag || afterTermios.Iflag != beforeTermios.Iflag {
		t.Errorf("termios not restored: got Lflag=%#x Iflag=%#x, want Lflag=%#x Iflag=%#x",
			afterTermios.Lflag, afterTermios.Iflag, beforeTermios.Lflag, beforeTermios.Iflag)
	}
}
