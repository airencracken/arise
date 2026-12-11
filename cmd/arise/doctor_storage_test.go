package main

import (
	"os"
	"path/filepath"
	"testing"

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
