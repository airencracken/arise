package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/executor"
)

func TestStorageDoctorAppliesExecutorLimitsOnlyToWorkPath(t *testing.T) {
	old := *workDir
	defer func() { *workDir = old }()
	*workDir = filepath.Join(t.TempDir(), "missing", "work")
	for _, test := range []struct {
		reserve int
		work    uint64
		blocked bool
	}{
		{18, 1 << 30, false}, {18, 1<<30 - 1, true}, {0, 1, false}, {0, 0, true},
	} {
		report := inspectStorage(test.reserve, func(path string) (uint64, error) {
			if path == *workDir {
				return test.work, nil
			}
			return 1, nil
		})
		if report.Blocked != test.blocked || test.reserve == 18 && report.Second != 19<<30 {
			t.Fatalf("%+v: %+v", test, report)
		}
	}
	if _, err := executor.FilesystemAvailableBytes(*workDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(*workDir)); !os.IsNotExist(err) {
		t.Fatalf("created work path: %v", err)
	}
	report := inspectStorage(0, func(path string) (uint64, error) {
		if path == *journalDir {
			return 0, os.ErrPermission
		}
		return 1, nil
	})
	if !report.Blocked || report.Paths[len(report.Paths)-1].Error == "" {
		t.Fatalf("missing journal error: %+v", report)
	}
}

func TestStorageUsageCountsSharedDataOnce(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, ".data.generations")
	active := filepath.Join(root, "gen-1")
	other := filepath.Join(root, "gen-2")
	for _, dir := range []string{active, other} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(active, "1.sst")
	if err := os.WriteFile(path, make([]byte, 1<<16), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, filepath.Join(other, "1.sst")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "2.sst"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, filepath.Join(other, "loop")); err != nil {
		t.Fatal(err)
	}
	rows := []storageUsage{{Role: "active index", Path: active}, {Role: "other index generations", Path: root}, {Role: "missing", Path: filepath.Join(base, "missing")}}
	got := measureStorage(t.Context(), rows)
	var expected int64
	for _, name := range []string{root, active, other, path, filepath.Join(other, "2.sst")} {
		st, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		expected += st.Sys().(*syscall.Stat_t).Blocks * 512
	}
	if got.Total != expected || got.Partial || rows[1].EmptyTables != 1 || rows[0].EmptyTables != 0 || rows[2].Bytes != 0 {
		t.Fatalf("%+v, expected %d", got, expected)
	}
	var out strings.Builder
	got.print(&out)
	if !strings.Contains(out.String(), "empty database table") {
		t.Fatal(out.String())
	}
	if !measureStorage(t.Context(), []storageUsage{{Path: filepath.Join(path, "invalid")}}).Partial {
		t.Fatal("walk error reported as complete")
	}
}

func TestStorageUsesConfiguredRetentionWithoutDeleting(t *testing.T) {
	_, user := isolateHistoryConfig(t)
	writeHistoryConfig(t, user, "recovery.keep = 5\nclean.keep = 0\nclean.older-than = 0d\n")
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	t.Setenv("TMPDIR", base)
	view := filepath.Join(base, "arise", "badger-readonly", strings.Repeat("a", 24))
	if err := os.MkdirAll(view, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".complete", "1.vlog"} {
		var b []byte
		if name != ".complete" {
			b = make([]byte, 8192)
		}
		if err := os.WriteFile(filepath.Join(view, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(view, "1.vlog")
	stamp := time.Now().Add(-time.Hour)
	for _, f := range []string{view, path, filepath.Join(view, ".complete")} {
		if err := os.Chtimes(f, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	r := inspectFootprint(t.Context(), filepath.Join(base, "data"), filepath.Join(base, "store"), filepath.Join(base, "journal"))
	info, err := os.Stat(path)
	if err != nil || r.KeepVerified != 5 || r.CacheBytes != info.Sys().(*syscall.Stat_t).Blocks*512 || r.CacheError != "" {
		t.Fatalf("usage %+v: %v", r, err)
	}
	writeHistoryConfig(t, user, "clean.keep = 0\nclean.older-than = 7d\n")
	recent := inspectFootprint(t.Context(), filepath.Join(base, "data"), filepath.Join(base, "store"), filepath.Join(base, "journal"))
	if recent.CacheBytes != 0 || recent.CacheWithoutAge != r.CacheBytes {
		t.Fatalf("recent cache %+v", recent)
	}
	writeHistoryConfig(t, user, "recovery.keep = -1\n")
	if _, err := recoveryRetention("configured"); err == nil {
		t.Fatal("accepted negative preference")
	}
	if n, err := recoveryRetention("0"); err != nil || n != 0 {
		t.Fatalf("explicit override %d %v", n, err)
	}
}
