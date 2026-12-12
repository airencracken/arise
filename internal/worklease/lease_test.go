package worklease

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestKilledWorker(t *testing.T) {
	if dir := os.Getenv("ARISE_LEASE_TEST_DIR"); dir != "" {
		lease, err := Track(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Close()
		if err := os.WriteFile(filepath.Join(dir, "data"), []byte("build"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+".ready", nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	root := t.TempDir()
	dir, err := os.MkdirTemp(root, "build-")
	if err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(root, "keep")
	if err := os.WriteFile(keep, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keep, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestKilledWorker$")
	cmd.Env = append(os.Environ(), "ARISE_LEASE_TEST_DIR="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	for deadline := time.Now().Add(8 * time.Second); ; {
		if _, err := os.Stat(dir + ".ready"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker not ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	later := time.Now().Add(25 * time.Hour)
	check := func(want string, clean bool, now time.Time) {
		t.Helper()
		got, err := Inspect(context.Background(), root, clean, now)
		if err != nil || len(got) != 1 || got[0].Status != want {
			t.Fatalf("want %s got %+v %v", want, got, err)
		}
	}
	check("active", true, later)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Fatal("expected interruption")
	}
	check("recent", true, time.Now())
	check("abandoned", false, later)
	check("removed", true, later)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "safe" {
		t.Fatal("unrelated file changed")
	}
}

func TestReplacementNeverCleaned(t *testing.T) {
	base := t.TempDir()
	dir, err := os.MkdirTemp(base, "work-")
	if err != nil {
		t.Fatal(err)
	}
	lease, err := Track(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	got, err := Inspect(t.Context(), base, true, time.Now().Add(25*time.Hour))
	if err != nil || len(got) != 1 || got[0].Status != "unverified" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}
