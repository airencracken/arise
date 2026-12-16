package recoveryset

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlanRollbackTracksCommittedAdditionsAcrossRetries(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	db := filepath.Join(root, "vdb")
	install := func(name, version, slot, dep string) string {
		dir := createInstalledFixture(t, root, root, "cat", name, version, "usr/bin/"+name+version)
		for key, value := range map[string]string{"SLOT": slot, "RDEPEND": dep, "COUNTER": "1"} {
			if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	old := install("app", "1", "0", "cat/tool:0")
	install("tool", "1", "0", "")
	publish := validRequest(base, root, []Package{{VDBEntryPath: old}})
	publish.VDBDir = db
	tool := Addition{"cat/tool-2", "1", "gentoo"}
	consumer := Addition{"cat/helper-1", "0", "gentoo"}
	skipped := Addition{"cat/skipped-1", "0", "gentoo"}
	publish.Additions = []Addition{tool, consumer, skipped}
	set, err := Publish(t.Context(), publish)
	if err != nil {
		t.Fatal(err)
	}
	publish.ReuseSetID = publish.SetID
	publish.SetID = "resume"
	retry, err := Publish(t.Context(), publish)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(old); err != nil {
		t.Fatal(err)
	}
	install("app", "2", "0", "cat/tool:1")
	install("tool", "2", "1", "")
	helper := install("helper", "1", "0", "cat/tool:1")
	install("skipped", "1", "0", "")
	for _, path := range []string{set, retry} {
		for _, a := range []Addition{tool, consumer} {
			if err := RecordAddition(path, db, a); err != nil {
				t.Fatal(err)
			}
		}
	}
	req := RestoreRequest{SetPath: set, VDBDir: db, RootDir: root, CurrentConfiguration: publish.ConfigurationFingerprint, CurrentRepository: publish.RepositoryFingerprint}
	preview := func() *RollbackPlan {
		t.Helper()
		plan, err := PlanRollback(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	p := preview()
	if len(p.Additions) != 3 || p.Additions[0].Status != "unconfirmed" || !slices.Equal(p.PreviewTargets, []string{"=cat/helper-1", "=cat/tool-2"}) || len(p.AfterRemoval) != 0 || len(p.AfterRestore) != 0 {
		t.Fatalf("unexpected plan %+v", p)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("preview mutated installed versions")
	}
	if err := os.WriteFile(filepath.Join(helper, "COUNTER"), []byte("2"), 0644); err != nil {
		t.Fatal(err)
	}
	p = preview()
	if p.Additions[1].Status != "changed" || len(p.PreviewTargets) != 0 || len(p.Blockers) != 1 || !strings.Contains(p.Blockers[0], "cat/helper-1") {
		t.Fatalf("retained consumer not protected: %+v", p)
	}
	if err := os.RemoveAll(helper); err != nil {
		t.Fatal(err)
	}
	p = preview()
	if p.Additions[1].Status != "absent" || !slices.Equal(p.PreviewTargets, []string{"=cat/tool-2"}) {
		t.Fatalf("already removed %+v", p)
	}
	// A receipt for exactly the same CPV under another signed set cannot be replayed.
	other, err := os.ReadFile(receiptPath(retry, tool.CPV))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(receiptPath(set, tool.CPV), other, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanRollback(t.Context(), req); err == nil || !strings.Contains(err.Error(), "receipt") {
		t.Fatalf("wrong set accepted: %v", err)
	}
}

func TestRejectInvalidPlannedAdditions(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	old := createInstalledFixture(t, root, root, "cat", "app", "1", "usr/bin/app")
	p := validRequest(base, root, []Package{{VDBEntryPath: old}})
	p.VDBDir = filepath.Join(root, "vdb")
	for _, a := range []Addition{{"cat/app-2", "0", "gentoo"}, {"../pkg-1", "0", "gentoo"}, {"cat/pkg-1", "0/1", "gentoo"}, {"cat/pkg", "1", "gentoo"}} {
		p.Additions = []Addition{a}
		if _, err := Publish(t.Context(), p); err == nil {
			t.Fatalf("accepted %+v", a)
		}
	}
}

func TestPMSRecoveryEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "root")
			db := filepath.Join(root, "vdb")
			old := createInstalledFixture(t, root, root, "cat", "app", "1", "usr/bin/app")
			publish := validRequest(base, root, []Package{{VDBEntryPath: old}})
			publish.VDBDir = db
			tool := Addition{"cat/tool-1", "0", "gentoo"}
			publish.Additions = []Addition{tool}
			set, err := Publish(t.Context(), publish)
			if err != nil {
				t.Fatal(err)
			}
			dir := createInstalledFixture(t, root, root, "cat", "tool", "1", "usr/bin/tool")
			write := func(key, value string) {
				if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("SLOT", "0\n")
			write("EAPI", "0"+api+"\n")
			if path, err := restoreReplacement(db, "cat", "tool", "0", dir); err == nil || !strings.Contains(err.Error(), "unsupported EAPI") || path != "" {
				t.Errorf("untrusted replacement %q %v", path, err)
			}
			if err := RecordAddition(set, db, tool); err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
				t.Errorf("receipt: %v", err)
			}
			if _, err := os.Stat(receiptPath(set, tool.CPV)); !os.IsNotExist(err) {
				t.Fatalf("receipt published: %v", err)
			}
			write("EAPI", api+"\n")
			if err := RecordAddition(set, db, tool); err != nil {
				t.Fatal(err)
			}
		})
	}
}
