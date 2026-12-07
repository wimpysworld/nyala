//go:build darwin

package kitty

import (
	"errors"
	"fmt"
	"os"

	"github.com/wimpysworld/nyala/internal/posixshm"
	"golang.org/x/sys/unix"
)

func createSHMObject(size int) (*SHMObject, error) {
	if size <= 0 {
		return nil, fmt.Errorf("kitty: shm object size %d, want positive", size)
	}
	for range 100 {
		name := darwinSHMName(os.Getpid(), shmSeq.Add(1))
		if err := posixshm.ValidateName(name); err != nil {
			return nil, fmt.Errorf("kitty: guard shm object name %s: %w", name, err)
		}
		mapped, err := posixshm.Create(name, size)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("kitty: create shm object %s: %w", name, err)
		}
		return &SHMObject{
			name:  mapped.Name(),
			data:  mapped.Data(),
			close: mapped.Close,
		}, nil
	}
	return nil, errors.New("kitty: no free shm object name after 100 attempts")
}

func writeSHMObject(data []byte) (string, error) {
	obj, err := createSHMObject(len(data))
	if err != nil {
		return "", err
	}
	copy(obj.Data(), data)
	if err := obj.Close(); err != nil {
		return "", errors.Join(err, unlinkSHM(obj.Name()))
	}
	return obj.Name(), nil
}

type shmSlots struct{}

func (w *SHMWriter) writePersistent(int, []byte) (string, bool, error) {
	return "", false, nil
}

func (w *SHMWriter) closeSlots() error {
	return nil
}

func (w *SHMWriter) ackSlot(int) {}

func unlinkSHM(name string) error {
	if err := posixshm.Unlink(name); err != nil {
		return fmt.Errorf("kitty: unlink shm object %s: %w", name, err)
	}
	return nil
}
