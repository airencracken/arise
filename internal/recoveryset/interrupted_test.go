package recoveryset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/journal"
)

// The VDB may already show the partial restore. A subsequent rollback
// can reveal a different occupant of the very slot we just inspected.
func TestRestoreRefusesActiveJournal(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	old := createInstalledFixture(t, root, root, "app-misc", "demo", "1", "usr/bin/demo")
	capture := validRequest(base, root, []Package{{VDBEntryPath: old}})
	path, err := Publish(t.Context(), capture)
	if err != nil {
		t.Fatal(err)
	}
	r := RestoreRequest{SetPath: path, RootDir: root, VDBDir: filepath.Join(root, "vdb"), JournalDir: filepath.Join(base, "journals"), CurrentConfiguration: capture.ConfigurationFingerprint, CurrentRepository: capture.RepositoryFingerprint}
	j, err := journal.Begin(r.JournalDir, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.RemoveTree(old); err != nil {
		t.Fatal(err)
	}
	before, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, check := range map[string]func() error{
		"rollback preview": func() error { _, err := PlanRollback(t.Context(), r); return err },
		"restore preview":  func() error { _, err := InspectRestore(r); return err },
		"restore":          func() error { return Restore(t.Context(), r) },
	} {
		if err := check(); err == nil || !strings.Contains(err.Error(), "arise recover status") {
			t.Errorf("%s: expected actionable journal refusal, got %v", name, err)
		}
	}
	after, err := ReadStatus(path)
	if err != nil || after.Status != before.Status {
		t.Fatalf("set status changed: %+v %v", after, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("unexpected VDB mutation: %v", err)
	}
	if err := j.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := Restore(t.Context(), r); err != nil {
		t.Fatalf("retry after explicit rollback: %v", err)
	}
}
