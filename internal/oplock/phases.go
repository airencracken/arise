package oplock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	vdb      string
	mode     PhaseMode
	parents  []phaseParent
}

type phaseParent struct {
	path   string
	opened string
	info   os.FileInfo
	dir    *os.File // nil for another path to an already locked inode
}

type guardKey struct{}

// EnterPhases protects the target VDB and the databases used by the
// package's build and lifecycle queries. Only the target may be mutated.
// Acquire this before any commit mutex or Portage record lock.
func EnterPhases(ctx context.Context, vdb string, mode PhaseMode, dependencies ...string) (context.Context, func() error, error) {
	g, err := lockPhases(ctx, vdb, mode, true, dependencies)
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
	var err error
	for _, p := range g.parents {
		if p.dir != nil {
			// A concurrent fork can hold the same open file description
			// until exec. Closing our descriptor alone can leave the
			// directory busy after this guard has returned.
			unlockErr := phaseFlock(p.dir, unix.LOCK_UN)
			err = errors.Join(err, unlockErr, p.dir.Close())
		}
	}
	g.parents = nil
	return err
}

func lockPhases(ctx context.Context, vdb string, mode PhaseMode, wait bool, dependencies []string) (*phaseGuard, error) {
	target := filepath.Dir(PortageLockPath(vdb))
	paths := []string{target}
	for _, dep := range dependencies {
		paths = append(paths, filepath.Dir(PortageLockPath(dep)))
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g := &phaseGuard{vdb: filepath.Clean(vdb), mode: mode}
		retry, err := g.tryParents(paths, target)
		if err == nil && !retry {
			return g, nil
		}
		// Never wait with a partial set, even with aliases or two packages
		// that use each other's target as their build host.
		if closeErr := g.release(); closeErr != nil {
			return nil, errors.Join(err, closeErr)
		}
		if retry {
			continue
		}
		if !wait || !errors.Is(err, ErrBusy) {
			return nil, err
		}
		if err := waitForLock(ctx); err != nil {
			return nil, err
		}
	}
}

func (g *phaseGuard) tryParents(paths []string, target string) (bool, error) {
	op := unix.LOCK_EX
	if g.mode == SharedBuild {
		op = unix.LOCK_SH
	}
	createTarget := false
	for _, path := range paths {
		dir, err := openParent(path)
		if err != nil {
			return false, fmt.Errorf("phase lock %s: %w", path, err)
		}
		if path == target && g.mode == Install && dir.Name() != target {
			createTarget = true
		}
		if err := g.addParent(path, dir, op); err != nil {
			return false, err
		}
	}
	if err := g.checkParents(true); err != nil {
		return false, err
	}
	if createTarget {
		// A first install on an empty target switches to the new parent
		// before any phases start. Never create a host or SDK directory.
		if err := os.MkdirAll(target, 0755); err != nil {
			return false, fmt.Errorf("phase lock %s: %w", target, err)
		}
		return true, nil
	}
	return false, nil
}

func phaseFlock(dir *os.File, op int) error {
	for {
		err := unix.Flock(int(dir.Fd()), op)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func (g *phaseGuard) addParent(path string, dir *os.File, op int) error {
	info, err := dir.Stat()
	if err != nil {
		return errors.Join(err, dir.Close())
	}
	for _, p := range g.parents {
		if os.SameFile(info, p.info) {
			g.parents = append(g.parents, phaseParent{path: path, opened: dir.Name(), info: info})
			return dir.Close()
		}
	}
	if err := phaseFlock(dir, op|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			err = fmt.Errorf("operation lock: Portage VDB is busy (%s): %w", path, ErrBusy)
		}
		return errors.Join(err, dir.Close())
	}
	g.parents = append(g.parents, phaseParent{path: path, opened: dir.Name(), info: info, dir: dir})
	return nil
}

// A read-only hook on an empty root still has to exclude its first installer.
func openParent(path string) (*os.File, error) {
	for {
		fd, err := unix.Open(path, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		if errors.Is(err, unix.ENOENT) && filepath.Dir(path) != path {
			path = filepath.Dir(path)
			continue
		}
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
}

func (g *phaseGuard) checkParents(acquiring bool) error {
	if len(g.parents) == 0 {
		return fmt.Errorf("operation lock: expired phase guard")
	}
	for _, p := range g.parents {
		path := p.path
		for {
			current, err := os.Stat(path)
			if os.IsNotExist(err) && filepath.Dir(path) != path {
				path = filepath.Dir(path)
				continue
			}
			if err != nil {
				return err
			}
			if !os.SameFile(p.info, current) {
				// Another first installer can create the missing directory
				// between openParent and flock. Drop the partial set and
				// retry only before exposing a guard, never at commit.
				if acquiring && path != p.opened && p.opened != p.path {
					if ancestor, err := os.Stat(p.opened); err == nil && os.SameFile(p.info, ancestor) {
						return ErrBusy
					}
				}
				return fmt.Errorf("operation lock: VDB parent changed for %q", p.path)
			}
			break
		}
	}
	return nil
}

// TryAcquireVDBContext is the nonblocking mutation boundary for a guarded merge.
func TryAcquireVDBContext(ctx context.Context, vdb string) (*Lock, error) {
	return acquireVDB(ctx, vdb, false)
}

// AcquireVDBContext waits for the mutation boundary, honoring cancellation.
func AcquireVDBContext(ctx context.Context, vdb string) (*Lock, error) {
	return acquireVDB(ctx, vdb, true)
}

func acquireVDB(ctx context.Context, vdb string, wait bool, dependencies ...string) (*Lock, error) {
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
	g, err := lockPhases(ctx, vdb, Install, wait, dependencies)
	if err != nil {
		return nil, err
	}
	lock, err := g.acquire(ctx, path, wait)
	if err != nil {
		return nil, errors.Join(err, g.release())
	}
	lock.phases = g
	return lock, nil
}

func (g *phaseGuard) acquire(ctx context.Context, path string, wait bool) (*Lock, error) {
	if err := g.checkParents(false); err != nil {
		return nil, err
	}
	lock, err := waitForVDB(ctx, path, wait)
	if err != nil {
		return nil, err
	}
	// A competing Portage process may have kept us waiting.
	if err := g.checkParents(false); err != nil {
		return nil, errors.Join(err, lock.Release())
	}
	return lock, nil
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
