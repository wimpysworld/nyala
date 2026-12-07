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

// maxPersistentSHMSlots matches Kitty's double-buffer image ID pair so steady
// live frames reuse two resident mmap slots without accumulating mappings for
// arbitrary IDs.
const maxPersistentSHMSlots = 2

// persistentSHMSlot holds one resident tmpfs mapping and its backing /dev/shm
// anchor path. Because Kitty unlinks each transmitted SHM name upon opening
// it, each frame copies pixels into data and exposes the same inode via a
// fresh hard link (unix.Link). When Kitty unlinks the frame link, the anchor
// keeps nlink == 1 so the tmpfs pages stay allocated and resident across
// frames. Geometry changes allocate a new anchor inode and unmap/unlink the
// old one rather than truncating in place, preventing SIGBUS in any lagging
// reader.
type persistentSHMSlot struct {
	anchorName string
	anchorPath string
	data       []byte
	inFlight   bool
}

func (s *persistentSHMSlot) close() error {
	var errs []error
	if s.data != nil {
		if err := unix.Munmap(s.data); err != nil {
			errs = append(errs, fmt.Errorf("kitty: unmap persistent shm slot %s: %w", s.anchorName, err))
		}
		s.data = nil
	}
	if s.anchorName != "" {
		if err := unlinkSHM(s.anchorName); err != nil {
			errs = append(errs, err)
		}
		s.anchorName = ""
		s.anchorPath = ""
	}
	s.inFlight = false
	return errors.Join(errs...)
}

type shmSlots struct {
	slots        map[int]*persistentSHMSlot
	unacked      map[int]bool
	linkDisabled bool
}

func linuxSHMAnchorName(pid int, seq uint64) string {
	var buf [48]byte
	b := append(buf[:0], "/nyala-"...)
	b = strconv.AppendInt(b, int64(pid), 10)
	b = append(b, "-s-"...)
	b = strconv.AppendUint(b, seq, 10)
	return string(b)
}

func openPersistentSHMSlot(size int) (*persistentSHMSlot, error) {
	pid := os.Getpid()
	for range 100 {
		name := linuxSHMAnchorName(pid, shmSeq.Add(1))
		path := shmDir + name[1:]
		fd, err := unix.Open(path,
			unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("kitty: create persistent shm slot %s: %w", name, err)
		}
		// Pre-allocate backing tmpfs blocks with fallocate so /dev/shm
		// exhaustion surfaces as a recoverable ENOSPC error here rather than
		// raising SIGBUS during a later copy into the mapping. Fall back to
		// ftruncate only when the filesystem reports fallocate unsupported.
		if err := unix.Fallocate(fd, 0, 0, int64(size)); err != nil {
			if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS) {
				err = unix.Ftruncate(fd, int64(size))
			}
			if err != nil {
				err = fmt.Errorf("kitty: size persistent shm slot %s: %w", name, err)
				return nil, errors.Join(err, closeFD(fd, name), unlinkSHM(name))
			}
		}
		data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			err = fmt.Errorf("kitty: map persistent shm slot %s: %w", name, err)
			return nil, errors.Join(err, closeFD(fd, name), unlinkSHM(name))
		}
		if err := closeFD(fd, name); err != nil {
			return nil, errors.Join(err, unix.Munmap(data), unlinkSHM(name))
		}
		return &persistentSHMSlot{
			anchorName: name,
			anchorPath: path,
			data:       data,
		}, nil
	}
	return nil, errors.New("kitty: no free persistent shm slot name after 100 attempts")
}

func linuxSHMPath(pid int, seq uint64) string {
	var buf [64]byte
	b := append(buf[:0], shmDir...)
	b = append(b, "nyala-"...)
	b = strconv.AppendInt(b, int64(pid), 10)
	b = append(b, '-')
	b = strconv.AppendUint(b, seq, 10)
	return string(b)
}

// writePersistent copies data into a persistent mmap slot for id and exposes
// it under a fresh unique /dev/shm hard link. It returns ok == false when the
// previous transmit for id has not yet been acknowledged (preventing in-place
// mutation while a slow or non-acking terminal may still read the old inode),
// when id exceeds the double-buffer slot cap, or when hard-linking is
// disallowed by the environment, allowing Write to fall back cleanly to an
// immutable writeSHMObject.
func (w *SHMWriter) writePersistent(id int, data []byte) (name string, ok bool, err error) {
	if w.linkDisabled || w.unacked[id] {
		return "", false, nil
	}
	slot := w.slots[id]
	if slot != nil && slot.inFlight {
		// The terminal has not acknowledged the previous transmit on this id.
		// Release Nyala's mapping and anchor link (leaving any open terminal fd
		// on the old unmodified inode intact) and fall back to a fresh immutable
		// object until Ack(id) clears unacked[id].
		if cerr := slot.close(); cerr != nil {
			return "", true, cerr
		}
		delete(w.slots, id)
		if w.unacked == nil {
			w.unacked = make(map[int]bool, maxPersistentSHMSlots)
		}
		w.unacked[id] = true
		return "", false, nil
	}
	if slot == nil && len(w.slots) >= maxPersistentSHMSlots {
		return "", false, nil
	}
	if prev, hasPrev := w.last[id]; hasPrev {
		if uerr := unlinkSHM(prev); uerr != nil {
			return "", true, uerr
		}
		delete(w.last, id)
	}
	if slot == nil || len(slot.data) != len(data) {
		fresh, serr := openPersistentSHMSlot(len(data))
		if serr != nil {
			return "", true, serr
		}
		if slot != nil {
			if cerr := slot.close(); cerr != nil {
				return "", true, errors.Join(cerr, fresh.close())
			}
		}
		if w.slots == nil {
			w.slots = make(map[int]*persistentSHMSlot, maxPersistentSHMSlots)
		}
		w.slots[id] = fresh
		slot = fresh
	}
	copy(slot.data, data)

	pid := os.Getpid()
	for range 100 {
		path := linuxSHMPath(pid, shmSeq.Add(1))
		lerr := unix.Link(slot.anchorPath, path)
		if errors.Is(lerr, unix.EEXIST) {
			continue
		}
		if lerr != nil {
			if isHardLinkUnsupported(lerr) {
				// Hard-linking in /dev/shm is permanently unavailable (for
				// example under a restrictive seccomp profile). Tear down
				// persistent slots and let Write fall back to writeSHMObject.
				w.linkDisabled = true
				if cerr := w.closeSlots(); cerr != nil {
					return "", true, cerr
				}
				return "", false, nil
			}
			// Transient link error (such as ENOSPC or an externally removed
			// anchor): drop this slot and fall back for this frame without
			// disabling persistent slots permanently.
			cerr := slot.close()
			delete(w.slots, id)
			if cerr != nil {
				return "", true, errors.Join(fmt.Errorf("kitty: link shm object %s: %w", path, lerr), cerr)
			}
			return "", false, nil
		}
		cand := path[len(shmDir)-1:]
		slot.inFlight = true
		w.last[id] = cand
		return cand, true, nil
	}
	return "", true, errors.New("kitty: no free shm object link name after 100 attempts")
}

func isHardLinkUnsupported(err error) bool {
	return errors.Is(err, unix.EPERM) ||
		errors.Is(err, unix.EACCES) ||
		errors.Is(err, unix.EOPNOTSUPP) ||
		errors.Is(err, unix.EXDEV) ||
		errors.Is(err, unix.ENOSYS) ||
		errors.Is(err, unix.EROFS)
}

func (w *SHMWriter) ackSlot(id int) {
	delete(w.unacked, id)
	if slot := w.slots[id]; slot != nil {
		slot.inFlight = false
	}
}

func (w *SHMWriter) closeSlots() error {
	var errs []error
	for id, slot := range w.slots {
		if err := slot.close(); err != nil {
			errs = append(errs, err)
		}
		delete(w.slots, id)
	}
	clear(w.unacked)
	return errors.Join(errs...)
}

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
