// Package oplock coordinates package-state mutations with Portage.
package oplock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/airencracken/gentooling"
	"golang.org/x/sys/unix"
)

type Lock struct {
	borrowed *phaseGuard
	phases   *phaseGuard
	file     *os.File
	path     string
}

var ErrBusy = errors.New("operation lock is busy")

// PortageLockPath mirrors portage.locks.lockdir: a directory lock is stored in
// its parent as .<basename>.portage_lockfile.
func PortageLockPath(directory string) string {
	return gentooling.PortageStateLockPath(directory)
}

// TryAcquireVDB acquires Portage's VDB mutation lock without waiting.
// Additional databases are protected against phase interference only.
func TryAcquireVDB(vdbDirectory string, dependencies ...string) (*Lock, error) {
	return acquireVDB(context.Background(), vdbDirectory, false, dependencies...)
}

// AcquireVDB waits for Portage's VDB mutation lock. Live package transactions
// use this so independent package-manager processes queue instead of failing
// merely because another transaction is currently committing package state.
func AcquireVDB(vdbDirectory string) (*Lock, error) {
	return AcquireVDBContext(context.Background(), vdbDirectory)
}

// TryAcquirePath acquires Portage's sibling lock for a mutable state path,
// such as /var/lib/portage/world.
func TryAcquirePath(path string) (*Lock, error) {
	return tryAcquire(PortageLockPath(path))
}

// AcquirePath waits for the sibling lock protecting a mutable state path.
// Callers that perform read-modify-write updates should use this instead of
// TryAcquirePath so concurrent writers cannot lose one another's changes.
func AcquirePath(path string) (*Lock, error) {
	path = PortageLockPath(path)
	for {
		lock, err := acquireRecord(path, unix.F_SETLKW)
		if !errors.Is(err, ErrBusy) {
			return lock, err
		}
	}
}

func tryAcquire(path string) (*Lock, error) {
	return acquireRecord(path, unix.F_SETLK)
}

func acquireRecord(path string, command int) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("operation lock: create parent: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o660)
	if err != nil {
		return nil, fmt.Errorf("operation lock: open %s: %w", path, err)
	}
	flock := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0, Start: 0, Len: 0}
	if err := unix.FcntlFlock(file.Fd(), command, &flock); err != nil {
		file.Close()
		if command == unix.F_SETLK && (errors.Is(err, unix.EACCES) || errors.Is(err, unix.EAGAIN)) {
			return nil, fmt.Errorf("operation lock: Portage VDB is busy (%s): %w", path, errors.Join(ErrBusy, err))
		}
		return nil, fmt.Errorf("operation lock: acquire %s: %w", path, err)
	}
	// Portage can unlink its lock file while another process already has
	// the old inode open. Compare only after acquiring the record lock.
	if err := checkRecordPath(file); err != nil {
		file.Close()
		return nil, err
	}
	return &Lock{file: file, path: path}, nil
}

func checkRecordPath(file *os.File) error {
	held, err := file.Stat()
	if err != nil {
		return err
	}
	current, err := os.Stat(file.Name())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err != nil || !os.SameFile(current, held) {
		return fmt.Errorf("operation lock: lock file changed (%s): %w", file.Name(), ErrBusy)
	}
	return nil
}

func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	flock := unix.Flock_t{Type: unix.F_UNLCK, Whence: 0, Start: 0, Len: 0}
	err := unix.FcntlFlock(l.file.Fd(), unix.F_SETLK, &flock)
	closeErr := l.file.Close()
	if l.phases != nil {
		closeErr = errors.Join(closeErr, l.phases.release())
		l.phases = nil
	}
	if l.borrowed != nil {
		l.borrowed.mutation.Unlock()
		l.borrowed = nil
	}
	l.file = nil
	if err != nil {
		return fmt.Errorf("operation lock: unlock %s: %w", l.path, err)
	}
	if closeErr != nil {
		return fmt.Errorf("operation lock: close %s: %w", l.path, closeErr)
	}
	return nil
}
