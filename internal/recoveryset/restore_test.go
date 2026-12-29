package recoveryset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/dispatchconf"
	"github.com/airencracken/arise/internal/merge"
)

func TestRestoreAfterDispatchConfConsumesRecordedConfigUpdate(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, root, root, "sys-apps", "util-linux", "2.42.2", "etc/pam.d/runuser")
	const contents = "dir /etc/pam.d\nobj /etc/pam.d/._cfg0000_runuser digest 1700000000\n"
	if err := os.WriteFile(filepath.Join(vdb, "CONTENTS"), []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/pam.d/._cfg0000_runuser"), []byte("accepted PAM configuration\n"), 0644); err != nil {
		t.Fatal(err)
	}
	opts := dispatchconf.DefaultOptions()
	opts.Root, opts.Protect = root, []string{"/etc"}
	opts.ArchiveDir = filepath.Join(base, "config-archive")
	opts.Input, opts.Output, opts.Error = strings.NewReader("u\n"), io.Discard, io.Discard
	result, err := dispatchconf.Run(context.Background(), opts)
	if err != nil || result.Updated != 1 {
		t.Fatalf("dispatch-conf = %+v, %v", result, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "etc/pam.d/._cfg0000_runuser")); !os.IsNotExist(err) {
		t.Fatalf("dispatch-conf did not consume the staged update: %v", err)
	}
	request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	setPath, err := Publish(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(base, "new-image")
	if err := os.MkdirAll(filepath.Join(image, "etc/pam.d"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "etc/pam.d/runuser"), []byte("upgraded PAM configuration\n"), 0644); err != nil {
		t.Fatal(err)
	}
	vdbDir := filepath.Join(root, "vdb")
	if err := merge.Merge(context.Background(), image, merge.MergeConfig{
		RootDir: root, VdbDir: vdbDir, Category: "sys-apps", Package: "util-linux", Version: "2.42.3",
		JournalDir: filepath.Join(base, "upgrade-journal"), ReplacedVDBPath: vdb,
		VDBMetadata: map[string]string{"CATEGORY": "sys-apps", "PF": "util-linux-2.42.3", "SLOT": "0", "EAPI": "8"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := Restore(context.Background(), RestoreRequest{
		SetPath: setPath, RootDir: root, VDBDir: vdbDir, JournalDir: filepath.Join(base, "restore-journal"),
		CurrentConfiguration: request.ConfigurationFingerprint, CurrentRepository: request.RepositoryFingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "etc/pam.d/runuser"))
	if err != nil || string(data) != "accepted PAM configuration\n" {
		t.Fatalf("recovery lost the accepted configuration: %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "etc/pam.d/._cfg0000_runuser")); !os.IsNotExist(err) {
		t.Fatalf("recovery resurrected the consumed update: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(vdb, "CONTENTS"))
	if err != nil || !strings.Contains(string(data), "obj /etc/pam.d/runuser ") || strings.Contains(string(data), "._cfg") {
		t.Fatalf("restored VDB does not track the actual configuration: %q, %v", data, err)
	}
}

func TestInspectRestoreUsesReverseCaptureOrder(t *testing.T) {
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "source")
	first := createInstalledFixture(t, base, sourceRoot, "sys-devel", "first", "1", "usr/bin/first")
	second := createInstalledFixture(t, base, sourceRoot, "app-misc", "second", "2", "usr/bin/second")
	publish := validRequest(base, sourceRoot, []Package{{VDBEntryPath: first}, {VDBEntryPath: second}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := InspectRestore(RestoreRequest{
		SetPath: setPath, CurrentConfiguration: publish.ConfigurationFingerprint,
		CurrentRepository: publish.RepositoryFingerprint,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Drift) != 0 || plan.DriftApprovalSHA256 != "" {
		t.Fatalf("matching restore reported drift: %+v", plan)
	}
	if len(plan.Artifacts) != 2 || plan.Artifacts[0].CaptureOrder != 1 || plan.Artifacts[1].CaptureOrder != 0 {
		t.Fatalf("restore order = %+v", plan.Artifacts)
	}
}

func TestRestoreRequiresExactDriftApproval(t *testing.T) {
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "source")
	vdb := createInstalledFixture(t, base, sourceRoot, "sys-devel", "first", "1", "usr/bin/first")
	publish := validRequest(base, sourceRoot, []Package{{VDBEntryPath: vdb}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	request := RestoreRequest{
		SetPath: setPath, RootDir: filepath.Join(base, "restore"),
		VDBDir: filepath.Join(base, "restore-vdb"), JournalDir: filepath.Join(base, "journal"),
		CurrentConfiguration: binpkg.InputFingerprint{
			Scope: "portage-configuration", SHA256: strings.Repeat("d", 64), Complete: true,
		},
		CurrentRepository: publish.RepositoryFingerprint,
		Merge: func(context.Context, string, merge.MergeConfig) error {
			t.Fatal("merge started without drift approval")
			return nil
		},
	}
	plan, err := InspectRestore(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Drift) != 1 || len(plan.DriftApprovalSHA256) != 64 {
		t.Fatalf("drift plan = %+v", plan)
	}
	if err := Restore(context.Background(), request); err == nil || !strings.Contains(err.Error(), "requires approval") {
		t.Fatalf("Restore() unapproved drift error = %v", err)
	}
	request.ApprovedDriftSHA256 = strings.Repeat("0", 64)
	if err := Restore(context.Background(), request); err == nil || !strings.Contains(err.Error(), "requires approval") {
		t.Fatalf("Restore() wrong approval error = %v", err)
	}
	request.CurrentConfiguration = publish.ConfigurationFingerprint
	request.CurrentRepository.Scope = "repository-identity"
	plan, err = InspectRestore(request)
	if err != nil || len(plan.Drift) != 1 || !strings.Contains(plan.Drift[0], "selected-repository-source-closure") || !strings.Contains(plan.Drift[0], "repository-identity") || len(plan.DriftApprovalSHA256) != 64 {
		t.Fatalf("scope mismatch should explain both scopes and require approval: %+v, %v", plan, err)
	}
	if err := Restore(t.Context(), request); err == nil || !strings.Contains(err.Error(), "requires approval") {
		t.Fatalf("scope mismatch: %v", err)
	}
}

func TestRestoreMergesCompleteSetAndRebuildsVDB(t *testing.T) {
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "source")
	first := createInstalledFixture(t, base, sourceRoot, "sys-devel", "first", "1", "usr/bin/first")
	second := createInstalledFixture(t, base, sourceRoot, "app-misc", "second", "2", "usr/bin/second")
	publish := validRequest(base, sourceRoot, []Package{{VDBEntryPath: first}, {VDBEntryPath: second}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	restoreRoot := filepath.Join(base, "restore")
	request := RestoreRequest{
		SetPath: setPath, RootDir: restoreRoot,
		VDBDir: filepath.Join(restoreRoot, "var/db/pkg"), JournalDir: filepath.Join(base, "journal"),
		CurrentConfiguration: publish.ConfigurationFingerprint,
		CurrentRepository:    publish.RepositoryFingerprint,
	}
	request.Merge = func(ctx context.Context, image string, cfg merge.MergeConfig) error {
		if cfg.AllowLiveReplacement || cfg.ReplacedVDBPath != "" {
			t.Fatalf("absent package incorrectly requires live replacement of %q", cfg.ReplacedVDBPath)
		}
		return merge.Merge(ctx, image, cfg)
	}
	if err := Restore(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(restoreRoot, "usr/bin/first"),
		filepath.Join(restoreRoot, "usr/bin/second"),
		filepath.Join(request.VDBDir, "sys-devel/first-1", "CONTENTS"),
		filepath.Join(request.VDBDir, "app-misc/second-2", "EAPI"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("restored path %s: %v", path, err)
		}
	}
	status, err := ReadStatus(setPath)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != StatusPendingVerification {
		t.Fatalf("restore status = %+v", status)
	}
}

func TestRestoreFailureStopsAtBoundaryAndRemainsPendingRollback(t *testing.T) {
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "source")
	first := createInstalledFixture(t, base, sourceRoot, "sys-devel", "first", "1", "usr/bin/first")
	second := createInstalledFixture(t, base, sourceRoot, "app-misc", "second", "2", "usr/bin/second")
	publish := validRequest(base, sourceRoot, []Package{{VDBEntryPath: first}, {VDBEntryPath: second}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	var restored []string
	injected := errors.New("injected merge failure")
	request := RestoreRequest{
		SetPath: setPath, RootDir: filepath.Join(base, "restore"),
		VDBDir: filepath.Join(base, "restore-vdb"), JournalDir: filepath.Join(base, "journal"),
		CurrentConfiguration: publish.ConfigurationFingerprint,
		CurrentRepository:    publish.RepositoryFingerprint,
		Merge: func(_ context.Context, _ string, cfg merge.MergeConfig) error {
			restored = append(restored, cfg.Category+"/"+cfg.Package+"-"+cfg.Version)
			if len(restored) == 2 {
				return injected
			}
			return nil
		},
	}
	if err := Restore(context.Background(), request); !errors.Is(err, injected) {
		t.Fatalf("Restore() error = %v", err)
	}
	if len(restored) != 2 || restored[0] != "app-misc/second-2" || restored[1] != "sys-devel/first-1" {
		t.Fatalf("restore boundaries = %v", restored)
	}
	status, err := ReadStatus(setPath)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != StatusPendingRollback {
		t.Fatalf("failed restore status = %+v", status)
	}
}

func TestRestoreFaultInjectionAtEveryMergeBoundary(t *testing.T) {
	for failAt := 1; failAt <= 3; failAt++ {
		t.Run(fmt.Sprintf("merge-%d", failAt), func(t *testing.T) {
			base := t.TempDir()
			sourceRoot := filepath.Join(base, "source")
			var packages []Package
			for index, name := range []string{"first", "second", "third"} {
				vdb := createInstalledFixture(t, base, sourceRoot, "app-misc", name, fmt.Sprint(index+1), "usr/bin/"+name)
				packages = append(packages, Package{VDBEntryPath: vdb})
			}
			publish := validRequest(base, sourceRoot, packages)
			setPath, err := Publish(context.Background(), publish)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			injected := errors.New("injected merge boundary failure")
			err = Restore(context.Background(), RestoreRequest{
				SetPath: setPath, RootDir: filepath.Join(base, "restore"),
				VDBDir: filepath.Join(base, "restore-vdb"), JournalDir: filepath.Join(base, "journal"),
				CurrentConfiguration: publish.ConfigurationFingerprint,
				CurrentRepository:    publish.RepositoryFingerprint,
				Merge: func(context.Context, string, merge.MergeConfig) error {
					calls++
					if calls == failAt {
						return injected
					}
					return nil
				},
			})
			if !errors.Is(err, injected) || calls != failAt {
				t.Fatalf("Restore() calls=%d error=%v", calls, err)
			}
			status, err := ReadStatus(setPath)
			if err != nil {
				t.Fatal(err)
			}
			if status.Status != StatusPendingRollback {
				t.Fatalf("status after boundary failure = %+v", status)
			}
		})
	}
}

func TestRestoreRejectsApprovalWhenThereIsNoDrift(t *testing.T) {
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "source")
	vdb := createInstalledFixture(t, base, sourceRoot, "sys-devel", "first", "1", "usr/bin/first")
	publish := validRequest(base, sourceRoot, []Package{{VDBEntryPath: vdb}})
	setPath, err := Publish(context.Background(), publish)
	if err != nil {
		t.Fatal(err)
	}
	request := RestoreRequest{
		SetPath: setPath, RootDir: filepath.Join(base, "restore"),
		VDBDir: filepath.Join(base, "restore-vdb"), JournalDir: filepath.Join(base, "journal"),
		CurrentConfiguration: publish.ConfigurationFingerprint,
		CurrentRepository:    publish.RepositoryFingerprint,
		ApprovedDriftSHA256:  strings.Repeat("a", 64),
	}
	if err := Restore(context.Background(), request); err == nil || !strings.Contains(err.Error(), "inputs match") {
		t.Fatalf("Restore() unnecessary approval error = %v", err)
	}
}

func TestRestorePreflightsEntireSetBeforeFirstMutation(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "source")
	first := createInstalledFixture(t, base, source, "sys-devel", "first", "1", "usr/bin/first")
	second := createInstalledFixture(t, base, source, "app-misc", "second", "1", "usr/bin/second")
	capture := validRequest(base, source, []Package{{VDBEntryPath: first}, {VDBEntryPath: second}})
	path, err := Publish(t.Context(), capture)
	if err != nil {
		t.Fatal(err)
	}
	merges := 0
	request := RestoreRequest{SetPath: path, RootDir: filepath.Join(base, "target"), VDBDir: filepath.Join(base, "target-vdb"), JournalDir: filepath.Join(base, "journal"),
		CurrentConfiguration: capture.ConfigurationFingerprint, CurrentRepository: capture.RepositoryFingerprint,
		Merge: func(context.Context, string, merge.MergeConfig) error { merges++; return nil }}
	for _, version := range []string{"2", "3"} {
		entry := filepath.Join(request.VDBDir, "sys-devel", "first-"+version)
		if err := os.MkdirAll(entry, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(entry, "SLOT"), []byte("0"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := InspectRestore(request); err == nil {
		t.Error("preview accepted ambiguous last replacement")
	}
	if err := Restore(t.Context(), request); err == nil {
		t.Error("applied ambiguous restore")
	}
	if status, err := ReadStatus(path); err != nil || status.Status != StatusActive || merges != 0 {
		t.Fatalf("merges=%d status=%+v err=%v", merges, status, err)
	}
}

func TestRestoreRejectsFallbackOccupiedByAnotherSlot(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "cat/pkg-1")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "SLOT"), []byte("1"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreReplacement(root, "cat", "pkg", "0", path); err == nil {
		t.Fatal("accepted different slot at target path")
	}
}

func TestRestoreReconstructsSelectedSources(t *testing.T) {
	base := t.TempDir()
	root, repo := filepath.Join(base, "root"), filepath.Join(base, "repo")
	write := func(path, value string) {
		t.Helper()
		dest := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("profiles/repo_name", "gentoo\n")
	write("app-misc/original/original-2.ebuild", "EAPI=8")
	write("app-misc/extra/extra-1.ebuild", "EAPI=8")
	write("eclass/common.eclass", "# current")
	vdb := createInstalledFixture(t, base, root, "app-misc", "original", "1", "usr/bin/original")
	publish := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	publish.VDBDir = filepath.Join(base, "vdb")
	publish.Additions = []Addition{{CPV: "app-misc/extra-1", Slot: "0", Repository: "gentoo"}}
	config := t.TempDir()
	var err error
	publish.ConfigurationFingerprint, err = binpkg.FingerprintConfiguration(config)
	if err != nil {
		t.Fatal(err)
	}
	publish.RepositoryFingerprint, err = binpkg.FingerprintSelectedSourceClosure([]binpkg.FingerprintInput{
		{Label: "package:gentoo:app-misc/original", Path: filepath.Join(repo, "app-misc/original")},
		{Label: "package:gentoo:app-misc/extra", Path: filepath.Join(repo, "app-misc/extra")},
		{Label: "eclasses:gentoo", Path: filepath.Join(repo, "eclass")},
	})
	if err != nil {
		t.Fatal(err)
	}
	path, err := Publish(t.Context(), publish)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func() string {
		t.Helper()
		plan, err := InspectRestore(RestoreRequest{
			SetPath: path, RepositoryDir: repo, ConfigurationDir: config,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Drift) == 0 && plan.CurrentRepository != publish.RepositoryFingerprint {
			t.Fatal("accepted incomplete evidence")
		}
		return plan.DriftApprovalSHA256
	}
	write("app-misc/unrelated/pkg-1.ebuild", "EAPI=8")
	if inspect() != "" {
		t.Fatal("unchanged sources require drift approval")
	}
	write("app-misc/extra/extra-1.ebuild", "EAPI=7")
	first := inspect()
	if first == "" {
		t.Fatal("accepted changed addition")
	}
	write("eclass/common.eclass", "# changed")
	if second := inspect(); second == "" || second == first {
		t.Fatal("approval does not bind current eclass bytes")
	}
	write("app-misc/extra/extra-1.ebuild", "EAPI=8")
	if inspect() == "" {
		t.Fatal("accepted changed eclass")
	}
	write("eclass/common.eclass", "# current")
	write("profiles/repo_name", "different")
	if inspect() == "" {
		t.Fatal("accepted wrong repository")
	}
	write("profiles/repo_name", "gentoo")
	if err := os.WriteFile(filepath.Join(config, "make.conf"), []byte("USE=ssl"), 0644); err != nil {
		t.Fatal(err)
	}
	if inspect() == "" {
		t.Fatal("matching sources bypassed configuration drift")
	}
	if err := os.Remove(filepath.Join(config, "make.conf")); err != nil {
		t.Fatal(err)
	}
	if inspect() != "" {
		t.Fatal("unchanged inputs did not recover")
	}
	if err := os.RemoveAll(filepath.Join(repo, "app-misc/original")); err != nil {
		t.Fatal(err)
	}
	if inspect() == "" {
		t.Fatal("accepted missing package directory")
	}
}

func TestCleanupUndoRequiresSignedMatchingScopeAndAllMerges(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "app-misc", "demo", "1", "usr/bin/demo")
	path := filepath.Join(root, "world")
	if err := os.WriteFile(path, []byte("# unchanged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	req := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	db := filepath.Join(base, "vdb")
	req.Cleanup = &Cleanup{World: path, VDB: db, Entries: []string{"app-misc/demo:0"}}
	set, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	r := RestoreRequest{SetPath: set, RootDir: root, VDBDir: db, WorldFile: path, JournalDir: filepath.Join(base, "journal"), CurrentConfiguration: req.ConfigurationFingerprint, CurrentRepository: req.RepositoryFingerprint}
	plan, err := InspectRestore(r)
	if err != nil || plan.Cleanup != nil {
		t.Fatal(plan, err)
	}
	r.UndoCleanup = true
	r.WorldFile += ".wrong"
	if _, err := InspectRestore(r); err == nil {
		t.Fatal("accepted different world")
	}
	r.WorldFile = path
	injected := errors.New("merge failed")
	r.Merge = func(context.Context, string, merge.MergeConfig) error { return injected }
	if err := Restore(t.Context(), r); !errors.Is(err, injected) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "# unchanged\n" {
		t.Fatal(string(got), err)
	}
	manifest := filepath.Join(set, "manifest.json")
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(string(raw), "app-misc/demo:0", "app-misc/demo", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectRestore(r); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatal(err)
	}
}

func TestUndoDoesNotReplaceLaterVersion(t *testing.T) {
	base := t.TempDir()
	createInstalledFixture(t, base, filepath.Join(base, "root"), "app-misc", "demo", "2", "usr/bin/demo")
	r := RestoreRequest{VDBDir: filepath.Join(base, "vdb"), UndoCleanup: true}
	artifacts := []Artifact{{CPV: "app-misc/demo-1", Slot: "0"}}
	if err := r.checkSlots(artifacts); err == nil || !strings.Contains(err.Error(), "would replace") {
		t.Fatal(err)
	}
	if err := checkRestoreSlots(r.VDBDir, artifacts); err != nil {
		t.Fatal(err)
	}
}
