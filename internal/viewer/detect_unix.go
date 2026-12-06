//go:build !windows

package viewer

import (
	"math"
	"time"

	"golang.org/x/sys/unix"
)

// readUntil reads bytes from the tty fd with unix.Poll until stop reports that
// the expected reply is complete or the cumulative probeTimeout deadline passes.
// It uses Poll rather than SetReadDeadline because SetReadDeadline returns
// ErrNoDeadline on stdin.
func readUntil(fd int, stop func([]byte) bool) []byte {
	if fd < 0 || fd > math.MaxInt32 {
		return nil
	}
	pollFD := int32(fd)
	deadline := time.Now().Add(probeTimeout)
	var buf []byte
	chunk := make([]byte, 256)
	for time.Now().Before(deadline) {
		wait := min(time.Until(deadline), probePollTimeout)
		fds := []unix.PollFd{{Fd: pollFD, Events: unix.POLLIN}}
		n, err := unix.Poll(fds, int(wait.Milliseconds()))
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return buf
		}
		if n == 0 {
			continue
		}
		rn, rerr := unix.Read(fd, chunk)
		if rn > 0 {
			buf = append(buf, chunk[:rn]...)
			if stop(buf) {
				return buf
			}
		}
		if rerr != nil {
			return buf
		}
	}
	return buf
}
