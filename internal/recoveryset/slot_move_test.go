package recoveryset

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/merge"
)

func TestSlotMoveRestore(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	old := createInstalledFixture(t, root, root, "app-misc", "demo", "2", "usr/bin/old")
	primary := createInstalledFixture(t, root, root, "app-misc", "demo", "3", "usr/bin/primary")
	if err := os.WriteFile(filepath.Join(old, "SLOT"), []byte("1/1"), 0644); err != nil {
		t.Fatal(err)
	}
	parallel := createInstalledFixture(t, root, root, "app-misc", "demo", "4", "usr/bin/parallel")
	if err := os.WriteFile(filepath.Join(parallel, "SLOT"), []byte("4"), 0644); err != nil {
		t.Fatal(err)
	}
	// Use exact CONTENTS records. A stale digest would cause unmerge to
	// preserve the fixture as a local edit and hide a failed restore.
	for record, name := range map[string]string{old: "old", primary: "primary"} {
		path := filepath.Join(root, "usr/bin", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		line := fmt.Sprintf("obj /usr/bin/%s %x %d\n", name, md5.Sum(data), stat.ModTime().Unix())
		if err := os.WriteFile(filepath.Join(record, "CONTENTS"), []byte(line), 0644); err != nil {
			t.Fatal(err)
		}
	}
	publish := validRequest(base, root, []Package{{VDBEntryPath: old, MovedToSlot: "0"}, {VDBEntryPath: primary}})
	set, err := Publish(t.Context(), publish)
	if err != nil {
		t.Fatal(err)
	}
	vdb := filepath.Join(root, "vdb")
	journals := filepath.Join(base, "journals")
	image := t.TempDir()
	if err := os.WriteFile(filepath.Join(image, "new"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := merge.MergeConfig{RootDir: root, VdbDir: vdb, JournalDir: journals, Category: "app-misc", Package: "demo", Version: "2",
		ReplacedVDBPath: primary, SameCPV: &merge.SlotReplacement{Slot: "1"}, VDBMetadata: map[string]string{"SLOT": "0/2", "EAPI": "8"}}
	if err := merge.Merge(t.Context(), image, cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old", "primary"} {
		if _, err := os.Stat(filepath.Join(root, "usr/bin", name)); !os.IsNotExist(err) {
			t.Fatalf("old payload %s survived replacement: %v", name, err)
		}
	}
	if err := checkRestoreSlots(vdb, []Artifact{{CPV: "app-misc/demo-2", Slot: "1"}}); err == nil {
		t.Fatal("unrelated slot replacement was accepted")
	}
	request := RestoreRequest{SetPath: set, RootDir: root, VDBDir: vdb, JournalDir: journals, CurrentConfiguration: publish.ConfigurationFingerprint, CurrentRepository: publish.RepositoryFingerprint}
	for attempt := 0; attempt < 2; attempt++ {
		if err := Restore(t.Context(), request); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{"usr/bin/old", "usr/bin/primary", "usr/bin/parallel", "vdb/app-misc/demo-4/CONTENTS", "vdb/app-misc/demo-2/CONTENTS", "vdb/app-misc/demo-3/CONTENTS"} {
			if _, err := os.Stat(filepath.Join(root, file)); err != nil {
				t.Fatal(err)
			}
		}
		for name, want := range map[string]string{"usr/bin/old": "app-misc/demo", "usr/bin/primary": "app-misc/demo", "vdb/app-misc/demo-2/SLOT": "1/1", "vdb/app-misc/demo-3/SLOT": "0", "vdb/app-misc/demo-4/SLOT": "4"} {
			data, err := os.ReadFile(filepath.Join(root, name))
			if err != nil || string(data) != want {
				t.Errorf("restored %s = %q, want %q: %v", name, data, want, err)
			}
		}
		if _, err := os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
			t.Fatalf("incoming payload survived: %v", err)
		}
	}
}
