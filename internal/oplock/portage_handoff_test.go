package oplock

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the installed Python implementation in a different process. POSIX
// record locks in two goroutines would both belong to this process.
func TestPortageLockHandoff(t *testing.T) {
	python, err := exec.LookPath("python3.14")
	if err != nil {
		t.Skip("Portage Python unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, python, "-c", "import portage.locks").Run(); err != nil {
		t.Skip("Portage unavailable")
	}
	dir := filepath.Join(t.TempDir(), "pkg")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	const script = `
from portage import locks
from portage.exception import TryAgain
import os, sys
try:
	lock = locks.lockdir(sys.argv[1], flags=os.O_NONBLOCK)
except TryAgain:
	print("busy")
else:
	print("locked", flush=True)
	sys.stdin.readline()
	locks.unlockdir(lock)
`
	probe := func(want string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, python, "-c", script, dir)
		var diagnostics bytes.Buffer
		cmd.Stderr = &diagnostics
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("Portage returned %q, want %q: %v %s", out, want, err, diagnostics.String())
		}
	}
	owner := exec.CommandContext(ctx, python, "-c", script, dir)
	in, err := owner.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	owner.Stderr = os.Stderr
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if owner.ProcessState == nil {
			in.Close()
			owner.Wait()
		}
	}()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("Portage acquisition: %q %v", line, err)
	}
	if l, err := TryAcquireVDB(dir); !errors.Is(err, ErrBusy) {
		l.Release()
		t.Fatalf("Arise did not see Portage VDB lock: %v", err)
	}
	// Force the narrow interval in which Portage removes the lock file
	// after a waiter has opened it but before that waiter owns the lock.
	type result struct {
		lock *Lock
		err  error
	}
	done := make(chan result, 1)
	go func() {
		l, err := AcquirePath(dir)
		done <- result{l, err}
	}()
	path := PortageLockPath(dir)
	for {
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		opened := false
		for _, fd := range fds {
			name, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
			if err == nil && name == path {
				opened = true
				break
			}
		}
		if opened {
			break
		}
		select {
		case r := <-done:
			r.lock.Release()
			t.Fatalf("waiter returned early: %v", r.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := owner.Wait(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		defer r.lock.Release()
		probe("busy")
		if err := r.lock.Release(); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	probe("locked")
}

func TestRecordPathIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world")
	lock, err := TryAcquirePath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := checkRecordPath(lock.file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lock.Path()); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordPath(lock.file); !errors.Is(err, ErrBusy) {
		t.Fatalf("removed file treated as current: %v", err)
	}
	if err := os.WriteFile(lock.Path(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordPath(lock.file); !errors.Is(err, ErrBusy) {
		t.Fatalf("recreated file treated as current: %v", err)
	}
}
