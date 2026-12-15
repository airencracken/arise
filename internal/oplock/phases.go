package oplock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type PhaseMode uint8

const (
	// ExclusiveHook includes preflight and nofetch. Neither creates VDB paths.
	ExclusiveHook PhaseMode = iota
	// SharedBuild is for build-only jobs with a verified default pkg_setup.
	SharedBuild
	// Install covers the entire interval from setup through postinst.
	Install
)

// PMS 11.3 requires stable state across phases. Lock the VDB parent directory
// separately from Portage's record lock. Linux flock binds to the open file
// description, so two workers in the same process also exclude one another.
// Reading a directory requires no writable VDB or extra lock file.
type phaseGuard struct {
	mutation sync.Mutex
	dir      *os.File
	vdb      string
	mode     PhaseMode
}

type guardKey struct{}

// EnterPhases returns the context to use for the package's own commits.
// Acquire this before any commit mutex or Portage record lock.
func EnterPhases(ctx context.Context, vdb string, mode PhaseMode) (context.Context, func() error, error) {
	g, err := lockPhases(ctx, vdb, mode, true)
	if err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, guardKey{}, g), g.release, nil
}

func (g *phaseGuard) release() error {
	if !g.mutation.TryLock() {
		return ErrBusy
	}
	defer g.mutation.Unlock()
	return g.dir.Close()
}

func lockPhases(ctx context.Context, vdb string, mode PhaseMode, wait bool) (*phaseGuard, error) {
	parent := filepath.Dir(PortageLockPath(vdb))
	op := unix.LOCK_EX
	if mode == SharedBuild {
		op = unix.LOCK_SH
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir, err := lockParent(parent, op)
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
			if !wait {
				return nil, fmt.Errorf("operation lock: Portage VDB is busy (%s): %w", parent, ErrBusy)
			}
			if err := waitForLock(ctx); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("phase lock %s: %w", parent, err)
		}
		// If another installer created the parent while we waited, switch
		// to the same inode as new arrivals before starting any phase.
		if dir.Name() != parent {
			_, err = os.Stat(parent)
			if os.IsNotExist(err) && mode == Install {
				err = os.MkdirAll(parent, 0755)
			}
			if !os.IsNotExist(err) {
				if closeErr := dir.Close(); err != nil || closeErr != nil {
					return nil, errors.Join(err, closeErr)
				}
				continue
			}
		}
		return &phaseGuard{dir: dir, vdb: filepath.Clean(vdb), mode: mode}, nil
	}
}

// Even a read-only hook on an empty root must coordinate with the first
// install. Use the closest existing ancestor until the parent is created.
func lockParent(path string, op int) (*os.File, error) {
	for {
		fd, err := unix.Open(path, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		if errors.Is(err, unix.ENOENT) && filepath.Dir(path) != path {
			path = filepath.Dir(path)
			continue
		}
		if err != nil {
			return nil, err
		}
		dir := os.NewFile(uintptr(fd), path)
		if err := unix.Flock(fd, op|unix.LOCK_NB); err != nil {
			dir.Close()
			return nil, err
		}
		return dir, nil
	}
}

// TryAcquireVDBContext is the nonblocking mutation boundary for a guarded merge.
func TryAcquireVDBContext(ctx context.Context, vdb string) (*Lock, error) {
	return acquireVDB(ctx, vdb, false)
}

// AcquireVDBContext waits for the mutation boundary, honoring cancellation.
func AcquireVDBContext(ctx context.Context, vdb string) (*Lock, error) {
	return acquireVDB(ctx, vdb, true)
}

func acquireVDB(ctx context.Context, vdb string, wait bool) (*Lock, error) {
	path := PortageLockPath(vdb)
	g, _ := ctx.Value(guardKey{}).(*phaseGuard)
	if g != nil {
		if g.mode != Install || g.vdb != filepath.Clean(vdb) {
			return nil, fmt.Errorf("operation lock: phase guard cannot mutate %q", vdb)
		}
		// POSIX record locks belong to the process. Opening and closing a
		// second descriptor would drop the original mutation lock.
		if !g.mutation.TryLock() {
			return nil, ErrBusy
		}
		lock, err := g.acquire(ctx, path, wait)
		if err != nil {
			g.mutation.Unlock()
			return nil, err
		}
		lock.borrowed = g
		return lock, nil
	}
	// Standalone operations (including unmerge, config and repair) own both.
	g, err := lockPhases(ctx, vdb, Install, wait)
	if err != nil {
		return nil, err
	}
	lock, err := waitForVDB(ctx, path, wait)
	if err != nil {
		return nil, errors.Join(err, g.dir.Close())
	}
	lock.phases = g.dir
	return lock, nil
}

func (g *phaseGuard) acquire(ctx context.Context, path string, wait bool) (*Lock, error) {
	held, err := g.dir.Stat()
	if err != nil {
		return nil, fmt.Errorf("operation lock: expired phase guard: %w", err)
	}
	current, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if !os.SameFile(held, current) {
		return nil, fmt.Errorf("operation lock: VDB parent changed for %q", g.vdb)
	}
	return waitForVDB(ctx, path, wait)
}

func waitForVDB(ctx context.Context, path string, wait bool) (*Lock, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, err := tryAcquire(path)
		if !wait || !errors.Is(err, ErrBusy) {
			return lock, err
		}
		if err := waitForLock(ctx); err != nil {
			return nil, err
		}
	}
}

func waitForLock(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Millisecond):
		return nil
	}
}
