package recoveryset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResumeReusesOnlyIdenticalInstalledEvidence(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	var packages []Package
	for _, name := range []string{"same", "edited", "missing", "metadata", "mode"} {
		packages = append(packages, Package{createInstalledFixture(t, root, root, "cat", name, "1", "usr/bin/"+name)})
	}
	req := validRequest(base, root, packages)
	first, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "usr/bin/edited"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "usr/bin/missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vdb/cat/metadata-1/USE"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "usr/bin/mode"), 0700); err != nil {
		t.Fatal(err)
	}
	req.ReuseSetID = req.SetID
	req.SetID = "retry"
	req.OperationID = "retry"
	req.PlanSHA256 = strings.Repeat("1", 64)
	req.RepositoryFingerprint.SHA256 = strings.Repeat("d", 64)
	req.ConfigurationFingerprint.SHA256 = strings.Repeat("e", 64)
	retry, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Read(retry)
	if err != nil || m.Capture != requestProvenance(req) {
		t.Fatalf("lost retry provenance: %v %v", m, err)
	}
	for _, a := range m.Artifacts {
		old, err := os.Stat(filepath.Join(first, a.Path))
		if err != nil {
			t.Fatal(err)
		}
		now, err := os.Stat(filepath.Join(retry, a.Path))
		if err != nil {
			t.Fatal(err)
		}
		want := a.CPV == "cat/same-1"
		if os.SameFile(old, now) != want || (a.OriginalCapture != nil) != want {
			t.Fatalf("reuse %s: %+v", a.CPV, a)
		}
	}
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "usr/bin/same")); err != nil {
		t.Fatal(err)
	}
	if err := Restore(t.Context(), RestoreRequest{SetPath: retry, RootDir: root, VDBDir: filepath.Join(root, "vdb"), JournalDir: filepath.Join(base, "journal"), CurrentConfiguration: req.ConfigurationFingerprint, CurrentRepository: req.RepositoryFingerprint}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "usr/bin/same")); err != nil || string(data) != "cat/same" {
		t.Fatalf("restore: %s %v", data, err)
	}
}

func TestResumeRejectsUntrustedOrCorruptReuse(t *testing.T) {
	for _, what := range []string{"object", "manifest", "path"} {
		t.Run(what, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "root")
			req := validRequest(base, root, []Package{{createInstalledFixture(t, root, root, "cat", "same", "1", "usr/bin/same")}})
			first, err := Publish(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			req.ReuseSetID = req.SetID
			req.SetID = "retry"
			switch what {
			case "manifest":
				path := filepath.Join(first, "manifest.json")
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(strings.Replace(string(b), "cat/same-1", "cat/fake-1", 1)), 0644); err != nil {
					t.Fatal(err)
				}
			case "object":
				path := filepath.Join(first, "artifacts/cat/same-1.tbz2")
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
					t.Fatal(err)
				}
			case "path":
				req.ReuseSetID = "../sets/set-1"
			}
			if _, err := Publish(t.Context(), req); err == nil {
				t.Fatal("published with corrupt reuse input")
			}
			if _, err := os.Stat(filepath.Join(req.Directory, "sets", "retry")); !os.IsNotExist(err) {
				t.Fatal("partial retry")
			}
		})
	}
}
