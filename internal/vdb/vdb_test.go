package vdb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/airencracken/gentooling"
)

func TestScanPreservesInstalledVersionsSlotsAndState(t *testing.T) {
	root := t.TempDir()
	writePackage := func(pf, slot, repo string) {
		dir := filepath.Join(root, "dev-lang", pf)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"SLOT": slot, "repository": repo, "USE": "ssl -test", "IUSE": "+ssl test",
			"DEPEND": "dev-libs/libfoo", "RDEPEND": "dev-libs/libbar", "BDEPEND": "sys-devel/make",
			"IDEPEND": "app-alternatives/python", "PDEPEND": "app-misc/post", "BUILD_TIME": "1700000000",
			"BUILD_ID": "7", "COUNTER": "42", "EAPI": "8", "CONTENTS": "obj /usr/bin/python abc 1\n",
			"REQUIRED_USE": "ssl? ( !test )",
		}
		for name, value := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(value+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	writePackage("python-3.11.9", "3.11/3.11", "gentoo")
	writePackage("python-3.12.4", "3.12/3.12", "local")

	packages, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 2 {
		t.Fatalf("got %d installed records", len(packages))
	}
	got := packages[1]
	if got.CPV() != "dev-lang/python-3.12.4" || got.Slot != "3.12" || got.Subslot != "3.12" || got.Repository != "local" {
		t.Fatalf("installed identity lost: %+v", got)
	}
	if got.BuildTime != 1700000000 || got.BuildID != "7" || got.Counter != 42 || got.EAPI != "8" || got.Contents == "" {
		t.Fatalf("installed state lost: %+v", got)
	}
	if got.Depend == "" || got.RDepend == "" || got.BDepend == "" || got.IDepend == "" || got.PDepend == "" {
		t.Fatalf("dependency state lost: %+v", got)
	}
	if got.RequiredUse != "ssl? ( !test )" {
		t.Fatalf("installed REQUIRED_USE = %q", got.RequiredUse)
	}
}

func TestScanResolverStateOmitsContentsButPreservesResolutionMetadata(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "dev-lang", "python-3.13.1")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"CONTENTS":   "obj /usr/bin/python3.13 digest 1\n",
		"EAPI":       "8\n",
		"SLOT":       "3.13/3.13\n",
		"repository": "gentoo\n",
		"USE":        "ssl\n",
		"IUSE":       "ssl test\n",
		"DEPEND":     "dev-libs/libffi\n",
		"RDEPEND":    "sys-libs/zlib\n",
	}
	for name, value := range files {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	packages, err := ScanResolverState(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 {
		t.Fatalf("resolver packages = %d", len(packages))
	}
	got := packages[0]
	if got.Contents != "" {
		t.Fatalf("resolver scan retained CONTENTS: %q", got.Contents)
	}
	if got.CPV() != "dev-lang/python-3.13.1" || got.Slot != "3.13" || got.Subslot != "3.13" ||
		got.Repository != "gentoo" || got.Depend != "dev-libs/libffi" || got.RDepend != "sys-libs/zlib" {
		t.Fatalf("resolver metadata lost: %+v", got)
	}
	full, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(full) != 1 || full[0].Contents == "" {
		t.Fatal("full VDB scan no longer retains CONTENTS")
	}
}

func TestScanPreservesStructuredIUseDefaultsThroughCompatibilityAdapter(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "app-misc", "example-1")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"CONTENTS": "", "EAPI": "8\n", "SLOT": "0\n", "repository": "gentoo\n",
		"IUSE": "+enabled -disabled neutral\n",
	} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	packages, err := ScanResolverState(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 {
		t.Fatalf("packages = %+v", packages)
	}
	want := []string{"+enabled", "-disabled", "neutral"}
	if !reflect.DeepEqual(packages[0].IUse, want) {
		t.Fatalf("IUSE = %v, want %v", packages[0].IUse, want)
	}
}

func TestMutationScanResolverStateStillRequiresCommittedContents(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "app-misc", "example-1")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"EAPI": "8\n", "SLOT": "0\n", "repository": "gentoo\n"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	packages, err := ScanResolverState(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 0 {
		t.Fatalf("uncommitted record entered resolver state: %+v", packages)
	}
}

func TestScanIgnoresInterruptedPartialRecord(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "sys-kernel", "gentoo-sources-7.1.3")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "SLOT"), []byte("7.1.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packages, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 0 {
		t.Fatalf("partial VDB directory treated as installed: %+v", packages)
	}
}

func TestScanWithIssuesReportsInterruptedRecordWithoutAddingItToState(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "sys-kernel", "gentoo-sources-7.1.3")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "SLOT"), []byte("7.1.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packages, issues, err := ScanWithIssues(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 0 || len(issues) != 1 {
		t.Fatalf("packages = %+v, issues = %+v", packages, issues)
	}
	if issues[0].Code != gentooling.IssueInterruptedRecord || !errors.Is(issues[0], gentooling.ErrInterruptedRecord) {
		t.Fatalf("interrupted record lost its typed diagnostic: %+v", issues[0])
	}
}

func TestScanWithIssuesHonorsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := ScanWithIssues(ctx, t.TempDir(), false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestScanRejectsStructurallyInvalidCommittedRecords(t *testing.T) {
	for _, test := range []struct {
		name        string
		breakRecord func(*testing.T, string)
	}{
		{"empty slot", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "SLOT"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty eapi", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "EAPI"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty repository", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "repository"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlinked contents", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "CONTENTS")); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "CONTENTS")
			if err := os.WriteFile(outside, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, "CONTENTS")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "app-misc", "example-1")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]string{
				"CONTENTS": "", "EAPI": "8\n", "SLOT": "0\n", "repository": "gentoo\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			test.breakRecord(t, dir)
			packages, err := Scan(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(packages) != 0 {
				t.Fatalf("invalid record treated as installed: %+v", packages)
			}
			_, issues, err := ScanWithIssues(context.Background(), root, true)
			if err != nil {
				t.Fatal(err)
			}
			if len(issues) != 1 || issues[0].Code != gentooling.IssueCorruptRecord {
				t.Fatalf("invalid record lacks corruption diagnostic: %+v", issues)
			}
		})
	}
}
func TestInstalledIdentitiesRejectIncompleteRecords(t *testing.T) {
	db := t.TempDir()
	for _, pf := range []string{"valid-1", "redirect-2", "missing-3", "empty-4", "malformed", "oversize-1", "-MERGING-valid-2"} {
		dir := filepath.Join(db, "cat", pf)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"EAPI": "8\n", "SLOT": "0/1", "repository": "repo\n", "CONTENTS": ""} {
			if pf == "missing-3" && k == "CONTENTS" {
				continue
			}
			path := filepath.Join(dir, k)
			if pf == "redirect-2" && k == "SLOT" {
				if err := os.Symlink("EAPI", path); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if pf == "empty-4" && k == "repository" {
				v = " \n"
			}
			if pf == "oversize-1" && k == "EAPI" {
				v = string(make([]byte, 65537))
			}
			if err := os.WriteFile(path, []byte(v), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := InstalledIdentities(t.Context(), db)
	if err != nil || len(got) != 1 || got[0].CPV() != "cat/valid-1" || got[0].Repository != "repo" {
		for _, p := range got {
			t.Log(p.CPV())
		}
		t.Fatalf("committed records: %d, %v", len(got), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err = InstalledIdentities(ctx, db); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v %v", got, err)
	}
}

func TestEffectiveIUSEMetadata(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "IUSE_EFFECTIVE")
	if flags, err := ReadEffectiveIUSE(dir); err != nil || flags != nil {
		t.Fatalf("legacy record returned %#v, %v", flags, err)
	}
	if err := os.WriteFile(path, []byte("\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if flags, err := ReadEffectiveIUSE(dir); err != nil || flags == nil || len(flags) != 0 {
		t.Fatalf("empty domain returned %#v, %v", flags, err)
	}
	other := t.TempDir()
	if err := os.Symlink(path, filepath.Join(other, "IUSE_EFFECTIVE")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadEffectiveIUSE(other); err == nil {
		t.Fatal("accepted symlink as installed metadata")
	}
}
