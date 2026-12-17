package oplock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPMSPhaseLock(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode PhaseMode
	}{
		{"install", Install}, {"build", SharedBuild}, {"hook", ExclusiveHook},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vdb := filepath.Join(t.TempDir(), "var/db/pkg")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			guard, release, err := EnterPhases(ctx, vdb, tc.mode)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if release != nil {
					release()
				}
			}()
			if _, err := os.Stat(PortageLockPath(vdb)); !os.IsNotExist(err) {
				t.Fatalf("created operation lock: %v", err)
			}
			if tc.mode != Install {
				if _, err := os.Stat(filepath.Dir(vdb)); !os.IsNotExist(err) {
					t.Fatalf("created VDB parent: %v", err)
				}
			}
			// The Portage mutation lock alone is process scoped. Check an
			// independent descriptor and a real competing Arise process.
			if lock, err := TryAcquireVDB(vdb); !errors.Is(err, ErrBusy) {
				lock.Release()
				t.Fatalf("same-process contender: %v", err)
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVDBLockHelper$")
			cmd.Env = append(os.Environ(), "ARISE_LOCK_HELPER=1", "ARISE_LOCK_VDB="+vdb)
			if data, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(data), "Portage VDB is busy") {
				t.Fatalf("child contender: %v %s", err, data)
			}
			if tc.mode == SharedBuild {
				_, done, err := EnterPhases(ctx, vdb, SharedBuild)
				if err != nil {
					t.Fatal(err)
				}
				if err := done(); err != nil {
					t.Fatal(err)
				}
			}
			wait, stop := context.WithTimeout(ctx, 60*time.Millisecond)
			defer stop()
			if lock, err := AcquireVDBContext(wait, vdb); !errors.Is(err, context.DeadlineExceeded) {
				lock.Release()
				t.Fatalf("waiting contender: %v", err)
			}
			if lock, err := TryAcquireVDBContext(guard, vdb+"-other"); err == nil {
				lock.Release()
				t.Fatal("guard borrowed for another VDB")
			}
			for i := 0; i < 2; i++ {
				// A single install may need both early blocker removal and a
				// second locked validation immediately before the image merge.
				lock, err := TryAcquireVDBContext(guard, vdb)
				if (err == nil) != (tc.mode == Install) {
					t.Fatalf("own mutation: %v", err)
				}
				if lock != nil {
					if duplicate, err := TryAcquireVDBContext(guard, vdb); !errors.Is(err, ErrBusy) {
						duplicate.Release()
						lock.Release()
						t.Fatalf("reentered process-scoped lock: %v", err)
					}
					if err := release(); !errors.Is(err, ErrBusy) {
						lock.Release()
						t.Fatalf("released during mutation: %v", err)
					}
				}
				if err := lock.Release(); err != nil {
					t.Fatal(err)
				}
			}
			other, err := TryAcquireVDB(filepath.Join(t.TempDir(), "other/var/db/pkg"))
			if err != nil {
				t.Fatal(err)
			}
			if err := other.Release(); err != nil {
				t.Fatal(err)
			}
			if err := release(); err != nil {
				t.Fatal(err)
			}
			release = nil
			if lock, err := TryAcquireVDBContext(guard, vdb); err == nil {
				lock.Release()
				t.Fatal("accepted stale guard")
			}
			lock, err := TryAcquireVDB(vdb)
			if err != nil {
				t.Fatal(err)
			}
			if err := lock.Release(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPMSChangedPhaseRoot(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "db")
	vdb := filepath.Join(parent, "pkg")
	guard, release, err := EnterPhases(t.Context(), vdb, Install)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.Rename(parent, parent+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if lock, err := TryAcquireVDBContext(guard, vdb); err == nil || !strings.Contains(err.Error(), "parent changed") {
		lock.Release()
		t.Fatalf("redirected VDB accepted: %v", err)
	}
}

func TestPMSPhaseDependencies(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "a", "pkg")
	host := filepath.Join(base, "b", "pkg")
	alias := filepath.Join(base, "c", "pkg")
	for _, db := range []string{target, host} {
		if err := os.MkdirAll(db, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Dir(host), filepath.Dir(alias)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// Different spellings of one host must not deadlock, nor grant a
	// package's commit routine permission to write to its dependencies.
	guard, done, err := EnterPhases(ctx, target, Install, host, target, alias)
	if err != nil {
		t.Fatal(err)
	}
	if lock, err := TryAcquireVDBContext(guard, host); err == nil {
		lock.Release()
		t.Fatal("borrowed target lock for build host")
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVDBLockHelper$")
	cmd.Env = append(os.Environ(), "ARISE_LOCK_HELPER=1", "ARISE_LOCK_VDB="+alias)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "Portage VDB is busy") {
		t.Fatalf("host writer: %v %s", err, out)
	}
	if err := os.Rename(filepath.Dir(alias), filepath.Join(base, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(alias), 0755); err != nil {
		t.Fatal(err)
	}
	if lock, err := TryAcquireVDBContext(guard, target); err == nil || !strings.Contains(err.Error(), "parent changed") {
		lock.Release()
		t.Fatalf("accepted redirected dependency: %v", err)
	}
	if err := done(); err != nil {
		t.Fatal(err)
	}

	// Shared builds can see both roots concurrently in either order.
	_, releaseA, err := EnterPhases(ctx, target, SharedBuild, host)
	if err != nil {
		t.Fatal(err)
	}
	_, releaseB, err := EnterPhases(ctx, host, SharedBuild, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := releaseA(); err != nil {
		t.Fatal(err)
	}
	if lock, err := TryAcquireVDB(target); !errors.Is(err, ErrBusy) {
		lock.Release()
		t.Fatalf("lost shared dependency guard: %v", err)
	}
	if err := releaseB(); err != nil {
		t.Fatal(err)
	}

	// Failure at the last directory must not hold an earlier directory.
	holder, err := TryAcquireVDB(host)
	if err != nil {
		t.Fatal(err)
	}
	wait, stop := context.WithTimeout(ctx, 80*time.Millisecond)
	defer stop()
	if _, release, err := EnterPhases(wait, target, Install, host); !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		t.Fatalf("queued acquisition: %v", err)
	}
	if lock, err := TryAcquireVDB(target, host); !errors.Is(err, ErrBusy) {
		lock.Release()
		t.Fatalf("standalone hook ignored host writer: %v", err)
	}
	if lock, err := TryAcquireVDB(target); err != nil {
		t.Fatalf("partial acquisition leaked: %v", err)
	} else if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := holder.Release(); err != nil {
		t.Fatal(err)
	}
	hook, err := TryAcquireVDB(target, host)
	if err != nil {
		t.Fatal(err)
	}
	if contender, err := TryAcquireVDB(host); !errors.Is(err, ErrBusy) {
		contender.Release()
		t.Fatalf("standalone hook failed to protect host: %v", err)
	}
	if err := hook.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestPMSPhaseMissingDependencies(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "root", "var/db/pkg")
	host := filepath.Join(base, "host", "var/db/pkg")
	sdk := filepath.Join(base, "sdk", "var/db/pkg")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	guard, done, err := EnterPhases(ctx, target, Install, host, sdk)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for _, path := range []string{host, sdk} {
		if lock, err := TryAcquireVDB(path); !errors.Is(err, ErrBusy) {
			lock.Release()
			t.Errorf("first writer at %s: %v", path, err)
		}
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Errorf("created dependency directory for %s: %v", path, err)
		}
	}
	lock, err := TryAcquireVDBContext(guard, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

// Reproduce a first install creating the VDB parent after a second
// process discovered its nearest ancestor but before it acquired flock.
func TestPMSPhaseParentCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "var/db")
	dir, err := openParent(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0755); err != nil {
		dir.Close()
		t.Fatal(err)
	}
	g := &phaseGuard{}
	if err := g.addParent(path, dir, unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer g.release()
	if err := g.checkParents(true); !errors.Is(err, ErrBusy) {
		t.Fatalf("initial acquisition must retry: %v", err)
	}
	if err := g.checkParents(false); err == nil || errors.Is(err, ErrBusy) {
		t.Fatalf("commit must fail permanently: %v", err)
	}
}

// A concurrent fork duplicates the open file description until exec
// processes O_CLOEXEC. Hold that duplicate across release deterministically.
func TestPhaseReleaseAcrossFork(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode PhaseMode
	}{{"install", Install}, {"build", SharedBuild}, {"hook", ExclusiveHook}} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			target := filepath.Join(base, "target/var/db/pkg")
			host := filepath.Join(base, "host/var/db/pkg")
			for _, db := range []string{target, host} {
				if err := os.MkdirAll(db, 0755); err != nil {
					t.Fatal(err)
				}
			}
			g, err := lockPhases(t.Context(), target, tc.mode, false, []string{host})
			if err != nil {
				t.Fatal(err)
			}
			defer g.release()
			for _, p := range g.parents {
				fd, err := unix.FcntlInt(p.dir.Fd(), unix.F_DUPFD_CLOEXEC, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(fd)
			}
			for _, db := range []string{target, host} {
				if lock, err := TryAcquireVDB(db); !errors.Is(err, ErrBusy) {
					if lock != nil {
						lock.Release()
					}
					t.Fatalf("expected busy database before release: %s: %v", db, err)
				}
			}
			if err := g.release(); err != nil {
				t.Fatal(err)
			}
			for _, db := range []string{target, host} {
				lock, err := TryAcquireVDB(db)
				if err != nil {
					t.Errorf("released database %s: %v", db, err)
					continue
				}
				if err := lock.Release(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
