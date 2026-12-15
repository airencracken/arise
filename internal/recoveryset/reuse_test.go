package recoveryset

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestResumeReusesOnlyIdenticalInstalledEvidence(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	var packages []Package
	for _, name := range []string{"same", "edited", "missing", "metadata", "mode"} {
		packages = append(packages, Package{VDBEntryPath: createInstalledFixture(t, root, root, "cat", name, "1", "usr/bin/"+name)})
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
	reports := map[string]ReuseDecision{}
	req.ReportReuse = func(item ReuseDecision) { reports[item.CPV] = item }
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
		report := reports[a.CPV]
		if report.Reason == "" || report.Reused != want || want && report.Bytes != old.Size() || !want && report.Bytes != 0 {
			t.Fatalf("incorrect reuse report for %s: %+v", a.CPV, report)
		}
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
			req := validRequest(base, root, []Package{{VDBEntryPath: createInstalledFixture(t, root, root, "cat", "same", "1", "usr/bin/same")}})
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

func TestResumeSharedDirectoryTimestamps(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "cat", "pkg", "1", "usr/bin/tool")
	if err := os.WriteFile(filepath.Join(vdb, "CONTENTS"), []byte("dir /usr\ndir /usr/bin\nobj /usr/bin/tool digest 1700000000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	req := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	first, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	const archive = "artifacts/cat/pkg-1.tbz2"
	original, err := os.Stat(filepath.Join(first, archive))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "usr/bin")
	var want time.Time
	for i, name := range []string{"retry", "retry2"} {
		want = time.Unix(1600000000+int64(i), 123456789)
		if err := os.Chtimes(dir, want, want); err != nil {
			t.Fatal(err)
		}
		req.ReuseSetID, req.SetID = req.SetID, name
		path, err := Publish(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		linked, err := os.Stat(filepath.Join(path, archive))
		if err != nil || !os.SameFile(original, linked) {
			t.Fatalf("shared directory caused unnecessary recapture: %v", err)
		}
		m, err := Read(path)
		if err != nil || m.Schema != directorySchema || m.Artifacts[0].Directories == nil {
			t.Fatalf("missing current evidence: %+v %v", m, err)
		}
		if err := os.RemoveAll(first); err != nil {
			t.Fatal(err)
		}
		first = path
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := Restore(t.Context(), RestoreRequest{SetPath: first, RootDir: root, VDBDir: filepath.Join(root, "vdb"), JournalDir: filepath.Join(base, "journal"), CurrentConfiguration: req.ConfigurationFingerprint, CurrentRepository: req.RepositoryFingerprint}); err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(dir)
	if err != nil || !got.ModTime().Equal(want) {
		t.Fatalf("lost resumed directory timestamp: %v %v", got, err)
	}
	manifestPath := filepath.Join(first, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), strconv.FormatInt(want.UnixNano(), 10), "42", 1)
	if edited == string(data) {
		t.Fatal("missing latest timestamp in signed manifest")
	}
	if err := os.WriteFile(manifestPath, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSignedManifest(first); err == nil {
		t.Fatal("accepted altered directory timestamp")
	}

}

func TestDirectoryRefreshDoesNotHideOtherChanges(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "cat", "pkg", "1", "usr/bin/tool")
	if err := os.WriteFile(filepath.Join(vdb, "CONTENTS"), []byte("dir /usr\ndir /usr/bin\nobj /usr/bin/tool digest 1700000000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	req := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	first, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "usr/bin")
	stamp := time.Unix(1500000000, 0)
	if err := os.Chtimes(dir, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	req.ReuseSetID = req.SetID
	var report ReuseDecision
	req.ReportReuse = func(d ReuseDecision) { report = d }
	check := func(name, want string) {
		t.Helper()
		req.SetID = name
		report = ReuseDecision{}
		if _, err := Publish(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if report.Reused || !strings.Contains(report.Reason, want) {
			t.Fatalf("%s: %+v", name, report)
		}
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	check("mode", "usr/bin")
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tool"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	check("file", "usr/bin/tool")
	if err := os.WriteFile(filepath.Join(vdb, "COUNTER"), []byte("2"), 0644); err != nil {
		t.Fatal(err)
	}
	check("vdb", "COUNTER")

	path := filepath.Join(first, "artifacts/cat/pkg-1.tbz2")
	for _, bad := range []DirectoryUpdate{
		{Path: "../etc"}, {Path: "usr/bin/tool"}, {Path: "usr", Size: -1}, {Path: "usr", MtimeUnixNano: 42},
	} {
		m, err := binpkg.ReadRecoveryManifest(path)
		if err != nil {
			t.Fatal(err)
		}
		d := DirectoryRefresh{PayloadSHA256: m.SourceRootSHA256, Entries: []DirectoryUpdate{bad}}
		if d.apply(m) == nil {
			t.Fatalf("accepted invalid update %+v", bad)
		}
	}
}
