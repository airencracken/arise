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
