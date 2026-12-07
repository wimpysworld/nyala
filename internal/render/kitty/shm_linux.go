//go:build linux

package kitty

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// shmDir is the tmpfs directory backing POSIX shared-memory objects on Linux.
// golang.org/x/sys/unix exposes no ShmOpen wrapper for Linux because glibc's
// shm_open is open(2) on this directory with O_CLOEXEC and O_NOFOLLOW, so the
// writer opens the path directly and the module stays cgo-free.
const shmDir = "/dev/shm/"

func linuxSHMName(pid int, seq uint64) string {
	var buf [48]byte
	b := append(buf[:0], "/nyala-"...)
	b = strconv.AppendInt(b, int64(pid), 10)
	b = append(b, '-')
	b = strconv.AppendUint(b, seq, 10)
	return string(b)
}

// createSHMObject creates and maps one fresh object. O_EXCL on a pid-and-
// sequence name makes creation collision-safe: a stale entry from a crashed
// process that reused the pid yields EEXIST, and the loop moves to the next
// sequence number.
func createSHMObject(size int) (*SHMObject, error) {
	if size <= 0 {
		return nil, fmt.Errorf("kitty: shm object size %d, want positive", size)
	}
	pid := os.Getpid()
	for range 100 {
		name := linuxSHMName(pid, shmSeq.Add(1))
		fd, err := unix.Open(shmDir+name[1:],
			unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("kitty: create shm object %s: %w", name, err)
		}
		if err := unix.Ftruncate(fd, int64(size)); err != nil {
			err = fmt.Errorf("kitty: size shm object %s: %w", name, err)
			return nil, errors.Join(err, closeFD(fd, name), unlinkSHM(name))
		}
		data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			err = fmt.Errorf("kitty: map shm object %s: %w", name, err)
			return nil, errors.Join(err, closeFD(fd, name), unlinkSHM(name))
		}
		if err := closeFD(fd, name); err != nil {
			return nil, errors.Join(err, unix.Munmap(data), unlinkSHM(name))
		}
		return &SHMObject{name: name, data: data}, nil
	}
	return nil, errors.New("kitty: no free shm object name after 100 attempts")
}

// writeSHMObject creates one fresh /dev/shm file and writes data directly into
// tmpfs, avoiding per-frame ftruncate, mmap, minor page faults, and munmap TLB
// shootdowns on Linux.
func writeSHMObject(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("kitty: shm object size %d, want positive", len(data))
	}
	pid := os.Getpid()
	for range 100 {
		name := linuxSHMName(pid, shmSeq.Add(1))
		fd, err := unix.Open(shmDir+name[1:],
			unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("kitty: create shm object %s: %w", name, err)
		}
		rem := data
		for len(rem) > 0 {
			n, werr := unix.Write(fd, rem)
			if errors.Is(werr, unix.EINTR) {
				continue
			}
			if werr != nil {
				werr = fmt.Errorf("kitty: write shm object %s: %w", name, werr)
				return "", errors.Join(werr, closeFD(fd, name), unlinkSHM(name))
			}
			rem = rem[n:]
		}
		if err := closeFD(fd, name); err != nil {
			return "", errors.Join(err, unlinkSHM(name))
		}
		return name, nil
	}
	return "", errors.New("kitty: no free shm object name after 100 attempts")
}

// closeFD closes the object's file descriptor once the mapping no longer
// needs it, wrapping a failure with the object name.
func closeFD(fd int, name string) error {
	if err := unix.Close(fd); err != nil {
		return fmt.Errorf("kitty: close shm object %s: %w", name, err)
	}
	return nil
}

// unlinkSHM removes the named object from /dev/shm. ENOENT means the terminal
// already consumed and unlinked it, which is the expected happy path, so it is
// not an error.
func unlinkSHM(name string) error {
	err := unix.Unlink(shmDir + strings.TrimPrefix(name, "/"))
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return fmt.Errorf("kitty: unlink shm object %s: %w", name, err)
	}
	return nil
}
