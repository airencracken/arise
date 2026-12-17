package moveinst

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/airencracken/arise/internal/journal"
)

// Stop the real writer after a durable metadata replacement. No deferred
// cleanup runs in the child. Reopen the journal in a separate process.
func TestRecoverInterruptedMetadataWrites(t *testing.T) {
	const child = "ARISE_TEST_METADATA_CHILD"
	if os.Getenv(child) == "1" {
		root, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		cfg := ApplyConfig{RootDir: root, VDBRoot: filepath.Join(root, "db"), JournalDir: filepath.Join(root, "journal")}
		dir := filepath.Join(cfg.VDBRoot, "cat", "example-1")
		action := Action{CPV: "cat/example-1", From: dir, To: dir, Files: map[string]string{"IUSE": "new\n", "RDEPEND": "cat/new\n"}}
		writeMetadata = func(path string, data []byte) error {
			if err := writeAtomic(path, data); err != nil {
				return err
			}
			return syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		t.Fatal(Apply([]Action{action}, cfg))
	}
	root := t.TempDir()
	db := filepath.Join(root, "db")
	base := filepath.Join(root, "journal")
	writeInstalled(t, db, "cat/example-1", "0", "test", map[string]string{"IUSE": "old", "RDEPEND": "cat/old"})
	cmd := exec.Command(os.Args[0], "-test.run=^TestRecoverInterruptedMetadataWrites$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), child+"=1")
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected killed writer, got %v: %s", err, output)
	}
	check := func(key, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(db, "cat/example-1", key))
		if err != nil || string(data) != want+"\n" {
			t.Fatalf("%s=%q: %v", key, data, err)
		}
	}
	check("IUSE", "new")
	check("RDEPEND", "cat/old")
	for _, want := range []int{1, 0} {
		ids, err := journal.RecoverActive(base, root)
		if err != nil || len(ids) != want {
			t.Fatalf("recovery %v: %v", ids, err)
		}
		check("IUSE", "old")
		check("RDEPEND", "cat/old")
	}
}
