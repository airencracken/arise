package ingest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateViewChurnIsBounded(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	for i := range 40 {
		dir := filepath.Join(base, fmt.Sprint(i))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "000001.vlog"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		view, err := prepareReadOnlyValueDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(view, ".complete")); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(filepath.Join(base, "arise", "badger-readonly"))
	if err != nil || len(files) > 32 {
		t.Fatalf("retained %d views after 40 snapshots: %v", len(files), err)
	}
}

func TestInspectViewsPreservesOpenAndUnrecognized(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "index")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnlyDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	root := ViewRoots()[0]
	bad := filepath.Join(root, "0123456789abcdef01234567")
	if err := os.Mkdir(bad, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".complete", "not-a-log"} {
		if err := os.WriteFile(filepath.Join(bad, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(apply bool, n int) {
		t.Helper()
		rows, err := InspectViews(t.Context(), root, time.Now().Add(time.Hour), 0, apply)
		if err != nil || len(rows) != n {
			t.Fatalf("views %+v err=%v", rows, err)
		}
	}
	check(true, 0)
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	check(false, 1)
	check(true, 1)
	check(false, 0)
	if _, err := os.Stat(filepath.Join(bad, "not-a-log")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "DISCARD")); err != nil {
		t.Fatal(err)
	}
}

func TestCompletedViewNeedsWritableDiscard(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	path := filepath.Join(t.TempDir(), "index")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	first, err := prepareReadOnlyValueDir(path)
	if err != nil {
		t.Fatal(err)
	}
	restrict := func(view string) {
		file := filepath.Join(view, "DISCARD")
		if err := os.Chmod(file, 0400); err != nil {
			t.Fatal(err)
		}
		// Privileged tests can still open 0400 files. Make the cache unusable
		// for them as well, without changing the authoritative index.
		if f, err := os.OpenFile(file, os.O_RDWR, 0); err == nil {
			f.Close()
			if err := os.Rename(file, file+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(file, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	restrict(first)
	fallback, err := prepareReadOnlyValueDir(path)
	if err != nil || filepath.Dir(fallback) != tempViewRoot() {
		t.Fatalf("expected temporary view, got %q: %v", fallback, err)
	}
	reader, err := OpenReadOnlyDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	restrict(fallback)
	if _, err := prepareReadOnlyValueDir(path); err == nil {
		t.Fatal("reused an unusable fallback")
	}
}

func TestReadOnlyViewRejectsSharedFallback(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	for _, dir := range ViewRoots() {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := locateView("fixture"); err == nil {
		t.Fatal("created a cache view inside a shared directory")
	}
}
