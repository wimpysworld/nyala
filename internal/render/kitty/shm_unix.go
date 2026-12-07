//go:build linux || darwin

package kitty

import (
	"errors"
	"fmt"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// shmSeq numbers shared-memory objects across every SHMWriter in the process.
// One process-wide counter keeps names unique when two writers run at once,
// and the pid in the name keeps them unique across concurrent Nyala instances.
var shmSeq atomic.Uint64

// SHMObject is one writable POSIX shared-memory object holding a Kitty t=s
// frame payload. The caller fills Data, closes the object to release the
// mapping, and sends Name in the escape payload. The SHMWriter that created
// the object owns its unlinking.
type SHMObject struct {
	name  string
	data  []byte
	close func() error
}

// Name returns the POSIX object name for the Kitty escape payload, in the
// leading-slash form shm_open expects, for example /nyala-1234-7.
func (o *SHMObject) Name() string { return o.name }

// Data returns the writable mapping of the object. A frame encoder decodes
// base64 straight into this slice, so the payload lands in shared memory
// without an intermediate heap buffer. It is nil after Close.
func (o *SHMObject) Data() []byte { return o.data }

// Close releases the mapping. It does not unlink the object; the terminal
// unlinks objects it consumes and the SHMWriter unlinks the rest. Close is
// idempotent.
func (o *SHMObject) Close() error {
	if o.data == nil {
		return nil
	}
	data := o.data
	o.data = nil
	var err error
	if o.close != nil {
		err = o.close()
	} else {
		err = unix.Munmap(data)
	}
	if err != nil {
		return fmt.Errorf("kitty: unmap shm object %s: %w", o.name, err)
	}
	return nil
}

// SHMWriter creates uniquely named POSIX shared-memory objects for the Kitty
// t=s transport, one object per frame. Kitty unlinks each object it consumes,
// so the writer tracks the newest object per double-buffer image id and
// unlinks only objects the terminal never consumed: an object replaced before
// consumption, or one still tracked at Close. It is not safe for concurrent
// use; the viewer drives it from one goroutine.
type SHMWriter struct {
	last map[int]string
	shmSlots
}

// NewSHMWriter returns a writer with no tracked objects.
func NewSHMWriter() *SHMWriter {
	return &SHMWriter{last: map[int]string{}}
}

// Create makes a new size-byte object for the given double-buffer image id and
// returns it mapped for writing. The previous object tracked under the same id
// is unlinked if the terminal has not already consumed it. Size must be
// positive. A creation failure leaves nothing behind.
func (w *SHMWriter) Create(id, size int) (*SHMObject, error) {
	obj, err := createSHMObject(size)
	if err != nil {
		return nil, err
	}
	if prev, ok := w.last[id]; ok {
		if err := unlinkSHM(prev); err != nil {
			return nil, errors.Join(err, obj.Close(), unlinkSHM(obj.name))
		}
	}
	w.last[id] = obj.name
	return obj, nil
}

// Write publishes data into a POSIX shared-memory object for the given
// double-buffer image id, unlinks any unconsumed predecessor tracked under id,
// and returns the new POSIX object name. Data must be non-empty. A write
// failure leaves nothing behind.
func (w *SHMWriter) Write(id int, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("kitty: shm object size %d, want positive", len(data))
	}
	if name, ok, err := w.writePersistent(id, data); ok || err != nil {
		return name, err
	}
	name, err := writeSHMObject(data)
	if err != nil {
		return "", err
	}
	if prev, ok := w.last[id]; ok {
		if err := unlinkSHM(prev); err != nil {
			return "", errors.Join(err, unlinkSHM(name))
		}
	}
	w.last[id] = name
	return name, nil
}

// Ack records that the terminal has finished reading and acknowledged the
// latest transmitted shared-memory object for image id, allowing its
// persistent backing slot (when supported) to be reused safely on the next
// Write for id.
func (w *SHMWriter) Ack(id int) {
	w.ackSlot(id)
}

// Close unlinks every tracked object the terminal never consumed, releases any
// persistent mappings, and clears the tracking so no orphaned shared-memory
// entries outlive the session. Objects the terminal already unlinked are
// skipped silently.
func (w *SHMWriter) Close() error {
	var errs []error
	for id, name := range w.last {
		if err := unlinkSHM(name); err != nil {
			errs = append(errs, err)
		}
		delete(w.last, id)
	}
	if err := w.closeSlots(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
