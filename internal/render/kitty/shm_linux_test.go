//go:build linux

package kitty

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// shmPath converts a POSIX object name into its /dev/shm file path.
func shmPath(name string) string {
	return shmDir + strings.TrimPrefix(name, "/")
}

// listSHMEntries returns the /dev/shm entries created by this test process.
func listSHMEntries(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(fmt.Sprintf("%snyala-%d-*", shmDir, os.Getpid()))
	if err != nil {
		t.Fatalf("glob /dev/shm: %v", err)
	}
	return matches
}

// cleanSHMEntries removes any leftover objects so one failing test cannot
// pollute the next.
func cleanSHMEntries(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		for _, path := range listSHMEntries(t) {
			os.Remove(path)
		}
	})
}

// TestSHMWriterRoundTrip checks that Create exposes a writable mapping under a
// leading-slash name, stores the payload byte for byte, and closes idempotently.
func TestSHMWriterRoundTrip(t *testing.T) {
	cleanSHMEntries(t)
	w := NewSHMWriter()
	defer w.Close()

	payload := []byte("kitty t=s frame payload")
	obj, err := w.Create(1, len(payload))
	if err != nil {
		t.Fatalf("Create() = %v", err)
	}
	if !strings.HasPrefix(obj.Name(), "/") {
		t.Errorf("name %q missing the leading slash shm_open expects", obj.Name())
	}
	copy(obj.Data(), payload)
	if err := obj.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if obj.Data() != nil {
		t.Error("Data() non-nil after Close")
	}
	if err := obj.Close(); err != nil {
		t.Fatalf("second Close() = %v", err)
	}
	got, err := os.ReadFile(shmPath(obj.Name()))
	if err != nil {
		t.Fatalf("read mapped shm object: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("mapped object contents = %q, want %q", got, payload)
	}

	writtenName, err := w.Write(2, payload)
	if err != nil {
		t.Fatalf("Write() = %v", err)
	}
	if !strings.HasPrefix(writtenName, "/") {
		t.Errorf("Write() name %q missing leading slash", writtenName)
	}
	gotWritten, err := os.ReadFile(shmPath(writtenName))
	if err != nil {
		t.Fatalf("read written shm object: %v", err)
	}
	if !bytes.Equal(gotWritten, payload) {
		t.Errorf("written object contents = %q, want %q", gotWritten, payload)
	}
}

// TestSHMWriterNoLeaks checks that no /dev/shm entries survive the writer in
// either lifecycle: the terminal consumed and unlinked the object, or the
// terminal ignored it and the writer must unlink it on replacement or Close.
func TestSHMWriterNoLeaks(t *testing.T) {
	cleanSHMEntries(t)
	w := NewSHMWriter()

	// Terminal-consumed: Kitty unlinks the object after reading it.
	consumed, err := writeTestSHMFrame(w, 1, []byte("consumed"))
	if err != nil {
		t.Fatalf("writeTestSHMFrame() = %v", err)
	}
	if err := os.Remove(shmPath(consumed)); err != nil {
		t.Fatalf("simulate terminal unlink: %v", err)
	}

	// Terminal-ignored, replaced: the next frame under the same double-buffer
	// id must unlink the unconsumed predecessor.
	first, err := writeTestSHMFrame(w, 2, []byte("ignored, replaced"))
	if err != nil {
		t.Fatalf("writeTestSHMFrame() = %v", err)
	}
	if _, err := writeTestSHMFrame(w, 2, []byte("replacement")); err != nil {
		t.Fatalf("writeTestSHMFrame() = %v", err)
	}
	if _, err := os.Stat(shmPath(first)); !os.IsNotExist(err) {
		t.Errorf("replaced object %s still present, stat err %v", first, err)
	}

	// Terminal-ignored, left at shutdown: Close unlinks the survivors and
	// skips the consumed entry without error.
	if err := w.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if entries := listSHMEntries(t); len(entries) != 0 {
		t.Errorf("orphaned /dev/shm entries after Close: %v", entries)
	}
}

// TestSHMWriterNameCollision checks that two writer instances creating
// objects concurrently never produce the same name, the collision-safety the
// pid-plus-process-wide-sequence scheme guarantees within one process.
func TestSHMWriterNameCollision(t *testing.T) {
	cleanSHMEntries(t)
	const perWriter = 64
	writers := []*SHMWriter{NewSHMWriter(), NewSHMWriter()}
	names := make([][]string, len(writers))

	var wg sync.WaitGroup
	for i, w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWriter {
				// A fresh id per frame keeps every object alive, so a name
				// reuse would surface as an EEXIST creation failure too.
				name, err := writeTestSHMFrame(w, len(names[i])+1, []byte{0})
				if err != nil {
					t.Errorf("writeTestSHMFrame() = %v", err)
					return
				}
				names[i] = append(names[i], name)
			}
		}()
	}
	wg.Wait()

	seen := make(map[string]bool, 2*perWriter)
	for _, ws := range names {
		for _, name := range ws {
			if seen[name] {
				t.Errorf("duplicate object name %s across writers", name)
			}
			seen[name] = true
		}
	}
	if len(seen) != 2*perWriter {
		t.Errorf("unique names = %d, want %d", len(seen), 2*perWriter)
	}
	for _, w := range writers {
		if err := w.Close(); err != nil {
			t.Errorf("Close() = %v", err)
		}
	}
	if entries := listSHMEntries(t); len(entries) != 0 {
		t.Errorf("orphaned /dev/shm entries after Close: %v", entries)
	}
}

// TestSHMWriterRejectsEmptyPayload checks that a zero-size object is refused
// before any /dev/shm entry is created, because mmap cannot map zero bytes.
func TestSHMWriterRejectsEmptyPayload(t *testing.T) {
	cleanSHMEntries(t)
	w := NewSHMWriter()
	defer w.Close()
	if _, err := w.Create(1, 0); err == nil {
		t.Fatal("Create(1, 0) succeeded, want error")
	}
	if _, err := w.Write(1, nil); err == nil {
		t.Fatal("Write(1, nil) succeeded, want error")
	}
	if entries := listSHMEntries(t); len(entries) != 0 {
		t.Errorf("entries created for rejected payload: %v", entries)
	}
}

// TestSHMWriterPersistentDoubleBufferReuse verifies that Linux Write reuses two
// persistent mmap slots across frames on alternating double-buffer IDs even
// when the terminal unlinks each transmitted name, replaces slots cleanly on
// resize without leaking old anchors, and leaves zero /dev/shm entries on Close.
func TestSHMWriterPersistentDoubleBufferReuse(t *testing.T) {
	cleanSHMEntries(t)
	w := NewSHMWriter()

	frameA := bytes.Repeat([]byte{0x11, 0x22, 0x33, 0xff}, 1024)
	frameB := bytes.Repeat([]byte{0x44, 0x55, 0x66, 0xff}, 1024)
	frameA2 := bytes.Repeat([]byte{0x77, 0x88, 0x99, 0xff}, 1024)

	name1, err := w.Write(1, frameA)
	if err != nil {
		t.Fatalf("Write(1, frameA) = %v", err)
	}
	got1, err := os.ReadFile(shmPath(name1))
	if err != nil || !bytes.Equal(got1, frameA) {
		t.Fatalf("frameA mismatch: err=%v equal=%v", err, bytes.Equal(got1, frameA))
	}
	if err := os.Remove(shmPath(name1)); err != nil {
		t.Fatalf("simulate Kitty unlink name1: %v", err)
	}
	w.Ack(1)

	name2, err := w.Write(2, frameB)
	if err != nil {
		t.Fatalf("Write(2, frameB) = %v", err)
	}
	got2, err := os.ReadFile(shmPath(name2))
	if err != nil || !bytes.Equal(got2, frameB) {
		t.Fatalf("frameB mismatch: err=%v equal=%v", err, bytes.Equal(got2, frameB))
	}
	if err := os.Remove(shmPath(name2)); err != nil {
		t.Fatalf("simulate Kitty unlink name2: %v", err)
	}
	w.Ack(2)

	// Second write on ID 1 at the same size after Ack must reuse the existing anchor slot.
	anchorBefore := w.slots[1].anchorPath
	name3, err := w.Write(1, frameA2)
	if err != nil {
		t.Fatalf("Write(1, frameA2) = %v", err)
	}
	if w.slots[1].anchorPath != anchorBefore {
		t.Fatalf("same-size Write(1) replaced anchor %q with %q", anchorBefore, w.slots[1].anchorPath)
	}
	got3, err := os.ReadFile(shmPath(name3))
	if err != nil || !bytes.Equal(got3, frameA2) {
		t.Fatalf("frameA2 mismatch: err=%v equal=%v", err, bytes.Equal(got3, frameA2))
	}
	if err := os.Remove(shmPath(name3)); err != nil {
		t.Fatalf("simulate Kitty unlink name3: %v", err)
	}
	w.Ack(1)

	// Geometry resize on ID 1 must allocate a fresh anchor and unlink the old one.
	resized := bytes.Repeat([]byte{0xaa, 0xbb, 0xcc, 0xff}, 2048)
	name4, err := w.Write(1, resized)
	if err != nil {
		t.Fatalf("Write(1, resized) = %v", err)
	}
	if w.slots[1].anchorPath == anchorBefore {
		t.Fatal("resized Write(1) reused the old-size anchor")
	}
	if _, err := os.Stat(anchorBefore); !os.IsNotExist(err) {
		t.Errorf("old anchor %s survived resize: stat err=%v", anchorBefore, err)
	}
	got4, err := os.ReadFile(shmPath(name4))
	if err != nil || !bytes.Equal(got4, resized) {
		t.Fatalf("resized mismatch: err=%v equal=%v", err, bytes.Equal(got4, resized))
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if entries := listSHMEntries(t); len(entries) != 0 {
		t.Errorf("orphaned /dev/shm entries after Close: %v", entries)
	}
}

// TestSHMWriterUnackedFallbackPreservesOpenInode verifies that reusing an id
// before the terminal acknowledges the prior transmit never mutates the open
// backing inode in place (preventing mid-read tearing after ack timeout or on
// non-acking terminals), and that a subsequent Ack restores persistent reuse.
func TestSHMWriterUnackedFallbackPreservesOpenInode(t *testing.T) {
	cleanSHMEntries(t)
	w := NewSHMWriter()

	frame1 := bytes.Repeat([]byte{0x12, 0x34, 0x56, 0xff}, 1024)
	frame2 := bytes.Repeat([]byte{0xab, 0xcd, 0xef, 0xff}, 1024)
	frame3 := bytes.Repeat([]byte{0x99, 0x88, 0x77, 0xff}, 1024)

	name1, err := w.Write(1, frame1)
	if err != nil {
		t.Fatalf("Write(1, frame1) = %v", err)
	}
	// Simulate a slow terminal that opened and unlinked frame1's name but has
	// not finished reading from its open descriptor and has not sent OK.
	openFD, err := os.Open(shmPath(name1))
	if err != nil {
		t.Fatalf("open frame1: %v", err)
	}
	defer openFD.Close()
	if err := os.Remove(shmPath(name1)); err != nil {
		t.Fatalf("unlink frame1: %v", err)
	}

	// Without Ack(1), the next Write(1, frame2) must fall back to a fresh
	// immutable inode rather than mutating frame1's backing pages in place.
	name2, err := w.Write(1, frame2)
	if err != nil {
		t.Fatalf("Write(1, frame2) = %v", err)
	}
	if w.slots[1] != nil {
		t.Fatal("unacknowledged Write(1) kept persistent slot active")
	}
	got1 := make([]byte, len(frame1))
	if _, err := openFD.Read(got1); err != nil {
		t.Fatalf("read held open frame1 fd: %v", err)
	}
	if !bytes.Equal(got1, frame1) {
		t.Fatal("unacknowledged Write(1) mutated frame1's open inode in place")
	}
	got2, err := os.ReadFile(shmPath(name2))
	if err != nil || !bytes.Equal(got2, frame2) {
		t.Fatalf("frame2 mismatch: err=%v equal=%v", err, bytes.Equal(got2, frame2))
	}
	if err := os.Remove(shmPath(name2)); err != nil {
		t.Fatalf("unlink frame2: %v", err)
	}

	// Once the terminal acknowledges frame2, persistent slot reuse resumes.
	w.Ack(1)
	name3, err := w.Write(1, frame3)
	if err != nil {
		t.Fatalf("Write(1, frame3) = %v", err)
	}
	if w.slots[1] == nil {
		t.Fatal("Write(1) after Ack(1) did not re-arm persistent slot")
	}
	got3, err := os.ReadFile(shmPath(name3))
	if err != nil || !bytes.Equal(got3, frame3) {
		t.Fatalf("frame3 mismatch: err=%v equal=%v", err, bytes.Equal(got3, frame3))
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if entries := listSHMEntries(t); len(entries) != 0 {
		t.Errorf("orphaned /dev/shm entries after Close: %v", entries)
	}
}
