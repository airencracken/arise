package transactionlog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentTransactions(t *testing.T) {
	root := t.TempDir()
	r, err := Read(t.Context(), root, "/prefix", nil)
	if err != nil || r.Transactions == nil || r.Matched != 0 {
		t.Fatal(r, err)
	}
	var wg sync.WaitGroup
	for _, op := range []string{"install", "update"} {
		l, err := Begin(root, "/prefix", op, 12)
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			var workers sync.WaitGroup
			for i := 1; i <= 12; i++ {
				workers.Go(func() {
					for _, done := range []bool{false, true} {
						l.Package(i, "install", fmt.Sprintf("cat/pkg%d-1", i), done)
					}
				})
			}
			workers.Wait()
			if err := l.Finish("completed"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	r, err = Read(t.Context(), root, "/prefix", nil)
	if err != nil || r.Malformed != 0 || r.Matched != 2 || r.Transactions[0].ID == r.Transactions[1].ID {
		t.Fatal(r, err)
	}
	for _, row := range r.Transactions {
		if row.Completed != 12 || len(row.Packages) != 12 || row.Status != "completed" || row.Finished == nil {
			t.Fatalf("%+v", row)
		}
	}
	path := filepath.Join(root, "prefix", Path)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if _, err = os.Stat(filepath.Join(root, Path)); !os.IsNotExist(err) {
		t.Fatal("wrote outside Prefix")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, root, "/prefix", nil); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestRotatedAndTornHistory(t *testing.T) {
	root := t.TempDir()
	const prefix = "v=1 time=2026-12-10T03:00:01Z tx=one event="
	a, b := filepath.Join(root, "old"), filepath.Join(root, "new")
	if err := os.WriteFile(a, []byte(prefix+"begin operation=update total=1\n"+prefix+"start index=1 action=update package=cat/pkg-1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte(prefix+"complete index=1 action=update package=cat/other-1\n"+prefix+"end status=completed\n"+prefix+"end status=failed status=completed\n"+prefix+"end status=failed"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Read(t.Context(), root, "", []string{a, b})
	if err != nil || r.Malformed != 4 || r.Matched != 1 || r.Transactions[0].Status != "open" || r.Transactions[0].Completed != 0 {
		t.Fatal(r, err)
	}
	if err := os.WriteFile(b, []byte(prefix+"complete index=1 action=update package=cat/pkg-1\n"+prefix+"end status=failed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = Read(t.Context(), root, "", []string{a, b})
	if err != nil || r.Malformed != 0 || r.Matched != 1 || r.Transactions[0].Status != "failed" || r.Transactions[0].Completed != 1 {
		t.Fatal(r, err)
	}
}

func TestHistoryAfterDamage(t *testing.T) {
	for _, damage := range []string{"torn", strings.Repeat("z", 9000) + "\n"} {
		root := t.TempDir()
		name := filepath.Join(root, Path)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(damage), 0600); err != nil {
			t.Fatal(err)
		}
		l, err := Begin(root, "", "update", 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Finish("failed"); err != nil {
			t.Fatal(err)
		}
		r, err := Read(t.Context(), root, "", nil)
		if err != nil || r.Malformed != 1 || r.Matched != 1 || r.Transactions[0].Status != "failed" {
			t.Errorf("lost history after %d damaged bytes: %+v %v", len(damage), r, err)
		}
	}
}

func TestNoRedirectOrLogInjection(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "parent", "public"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, Path)
			outside := filepath.Join(t.TempDir(), "private")
			if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(outside, path)
			case "hardlink":
				err = os.Link(outside, path)
			case "public":
				err = os.WriteFile(path, nil, 0600)
				if err == nil {
					err = os.Chmod(path, 0644)
				}
			case "parent":
				root = t.TempDir()
				err = os.Symlink(filepath.Dir(outside), filepath.Join(root, "var"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = Begin(root, "", "update", 1); err == nil {
				t.Fatal("accepted unsafe destination")
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
				t.Fatal(string(data), err)
			}
		})
	}
	root := t.TempDir()
	l, err := Begin(root, "", "install", 1)
	if err != nil {
		t.Fatal(err)
	}
	l.Package(1, "install", "cat/pkg-1\nforced=true", false)
	if err = l.Finish("failed"); err == nil {
		t.Fatal("accepted injected field")
	}
	if data, err := os.ReadFile(filepath.Join(root, Path)); err != nil || strings.Contains(string(data), "forced") {
		t.Fatal(string(data), err)
	}
}
