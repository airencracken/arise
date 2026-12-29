package merge

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/airencracken/arise/internal/journal"
)

func TestMergeManyKernelModulesWithLimitedDescriptors(t *testing.T) {
	// Isolate the process limit and prevent GC from masking leaked descriptors.
	if os.Getenv("ARISE_TEST_MODULE_LIMIT") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMergeManyKernelModulesWithLimitedDescriptors$")
		cmd.Env = append(os.Environ(), "ARISE_TEST_MODULE_LIMIT=1", "GOGC=off", "TMPDIR="+t.TempDir())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("limited merge: %v\n%s", err, out)
		}
		return
	}

	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	limit.Cur = min(limit.Cur, 48)
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}

	image, root := t.TempDir(), t.TempDir()
	dir := filepath.Join(image, "lib/modules/test/kernel")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// Minimal x86-64 ET_REL object with no dynamic section.
	var module [64]byte
	copy(module[:], "\x7fELF\x02\x01\x01")
	binary.LittleEndian.PutUint16(module[16:], 1)
	binary.LittleEndian.PutUint16(module[18:], 62)
	binary.LittleEndian.PutUint32(module[20:], 1)
	binary.LittleEndian.PutUint16(module[52:], 64)
	const count = 128
	for i := range count {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.ko", i)), module[:], 0644); err != nil {
			t.Fatal(err)
		}
	}

	stop := errors.New("stop after metadata")
	cfg := MergeConfig{
		RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), JournalDir: t.TempDir(),
		Category: "sys-kernel", Package: "gentoo-kernel-bin", Version: "1",
		BeforeCommit: func() error { return stop },
	}
	if err := Merge(context.Background(), image, cfg); !errors.Is(err, stop) {
		t.Fatalf("expected pre-commit failure, got %v", err)
	}
	rows, err := journal.List(cfg.JournalDir)
	if err != nil || len(rows) != 1 || rows[0].Status != "rolled-back" {
		t.Fatalf("rollback: %+v, %v", rows, err)
	}
	for _, path := range []string{filepath.Join(root, "lib/modules/test/kernel"), cfg.VdbPath()} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("expected rollback to remove %s, got %v", path, err)
		}
	}

	cfg.BeforeCommit = nil
	if err := Merge(context.Background(), image, cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"NEEDED", "NEEDED.ELF.2"} {
		data, err := os.ReadFile(filepath.Join(cfg.VdbPath(), name))
		if err != nil || strings.Count(string(data), ".ko") != count {
			t.Fatalf("expected %d modules in %s, got %d, err %v", count, name, strings.Count(string(data), ".ko"), err)
		}
	}
}
