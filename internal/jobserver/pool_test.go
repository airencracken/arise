package jobserver

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func tokens(t *testing.T, l *Lease, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		n, err := unix.IoctlGetInt(l.fd, unix.TIOCINQ)
		if err != nil {
			t.Fatal(err)
		}
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d spare slots, want %d", n, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func acquire(t *testing.T, p *Pool, base, opts string) *Lease {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	l, err := p.Acquire(ctx, base, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}

func TestShareAndReturn(t *testing.T) {
	base := t.TempDir()
	p, _ := New(6)
	a := acquire(t, p, base, "-j8")
	tokens(t, a, 5)
	b := acquire(t, p, base, "--jobs 2")
	tokens(t, b, 1)
	tokens(t, a, 3)
	c := acquire(t, p, base, "-l4 -j 1")
	tokens(t, c, 0)
	tokens(t, a, 2)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	tokens(t, a, 4)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	tokens(t, a, 5)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(base); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestCancellationWithBorrowedSlots(t *testing.T) {
	base := t.TempDir()
	p, _ := New(2)
	a := acquire(t, p, base, "")
	var buf [1]byte
	if n, err := unix.Read(a.fd, buf[:]); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if l, err := p.Acquire(ctx, base, "", false); l != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(l, err)
	}
	if _, err := unix.Write(a.fd, buf[:]); err != nil {
		t.Fatal(err)
	}
	b := acquire(t, p, base, "")
	tokens(t, a, 0)
	tokens(t, b, 0)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	tokens(t, a, 1)
	if _, err := unix.Read(a.fd, buf[:]); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel2()
	if _, err := p.Acquire(ctx2, base, "", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	tokens(t, acquire(t, p, base, ""), 1)
}

func TestLimits(t *testing.T) {
	for opts, want := range map[string]int{"": 6, "-j1": 1, "-j 2 -l3": 2, "--jobs=3": 3, "-j7 --jobs 4": 4, "-j": 6, "-j9": 6, "-- -j1": 6} {
		if n := makeLimit(opts, 6); n != want {
			t.Fatalf("%q: got %d", opts, n)
		}
	}
	for _, limit := range []int{-1, 0, MaxJobs + 1} {
		if _, err := New(limit); err == nil {
			t.Fatal(limit)
		}
	}
	p, _ := New(2)
	if _, err := p.Acquire(t.Context(), t.TempDir()+"/bad path", "", false); err == nil {
		t.Fatal("accepted unsafe path")
	}
}
