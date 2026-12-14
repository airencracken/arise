package main

import (
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/launchers"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestMissingPythonExecDoesNotBlamePortage(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"usr/bin", "usr/lib/python-exec"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../lib/python-exec/python-exec2", filepath.Join(root, "usr/bin/emerge")); err != nil {
		t.Fatal(err)
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	pkgs := []vdb.Package{
		{Category: "sys-apps", Package: "portage", Version: "1", Contents: "sym /usr/bin/emerge -> ../lib/python-exec/python-exec2 1\n"},
		{Category: "dev-lang", Package: "python-exec", Version: "2", Contents: "obj /usr/lib/python-exec/python-exec2 9f892b9159d633616d0e68b39d2d5ef9 1\n"},
	}
	var r rescueReport
	r.inspectLaunchers(tree, pkgs)
	for _, pkg := range pkgs {
		r.inspectRuntime(tree, root, pkg)
	}
	if len(r.Findings) != 1 || r.Findings[0].Subject != pkgs[1].CPV() || !strings.Contains(r.Findings[0].Problem, "/usr/lib/python-exec/python-exec2") {
		t.Fatalf("wrong repair target: %+v", r.Findings)
	}
}

func TestLauncherApprovalCLI(t *testing.T) {
	// Portage's fcntl locks only contend between processes.
	if root := os.Getenv("ARISE_TEST_LAUNCHER_LOCK"); root != "" {
		t.Setenv("ROOT", root)
		*vdbDir = filepath.Join(root, "var/db/pkg")
		*approvePlanSHA256 = os.Getenv("ARISE_TEST_LAUNCHER_DIGEST")
		if err := rescueLaunchers(t.Context(), []string{"--fix"}); !errors.Is(err, oplock.ErrBusy) {
			t.Fatalf("expected VDB contention: %v", err)
		}
		return
	}
	root, db, repo, config := writeMoveInstCommandFixture(t)
	t.Cleanup(setMoveInstGlobals(t, root, db, repo, config))
	dir := filepath.Join(db, "dev-lang/python-exec-2.4.10")
	bin := filepath.Join(root, "usr/bin")
	for _, path := range []string{dir, bin} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	program := []byte("dispatcher")
	content := fmt.Sprintf("obj /usr/bin/python-exec2c %x 1\nsym /usr/bin/python3 -> python-exec2c 2\n", md5.Sum(program))
	for name, value := range map[string]string{"CONTENTS": content, "EAPI": "8\n", "SLOT": "2\n", "repository": "gentoo\n", "BUILD_TIME": "1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "python-exec2c"), program, 0755); err != nil {
		t.Fatal(err)
	}
	*jsonOutput = true
	*pretend = true
	call := func() int { return runRescue([]string{"launchers", "--fix"}) }
	text, code := captureInfoOutput(t, call)
	var p launchers.Plan
	if err := json.Unmarshal([]byte(text), &p); err != nil || code != 0 || p.Digest == "" || len(p.Actions) != 1 || p.Restored != 0 {
		t.Fatalf("preview: %s %d %v", text, code, err)
	}
	*pretend = false
	if err := rescueLaunchers(t.Context(), []string{"--fix"}); err == nil {
		t.Fatal("accepted missing approval")
	}
	*approvePlanSHA256 = p.Digest
	*vdbDir = filepath.Join(root, "other")
	if err := rescueLaunchers(t.Context(), []string{"--fix"}); err == nil {
		t.Fatal("accepted unrelated VDB")
	}
	*vdbDir = db
	lock, err := oplock.TryAcquireVDB(db)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLauncherApprovalCLI$")
	cmd.Env = append(os.Environ(), "ARISE_TEST_LAUNCHER_LOCK="+root, "ARISE_TEST_LAUNCHER_DIGEST="+p.Digest)
	output, err := cmd.CombinedOutput()
	if release := lock.Release(); release != nil {
		t.Fatal(release)
	}
	if err != nil {
		t.Fatalf("lock check: %v %s", err, output)
	}
	link := filepath.Join(bin, "python3")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("unexpected write: %v", err)
	}
	text, code = captureInfoOutput(t, call)
	var done launchers.Plan
	if err := json.Unmarshal([]byte(text), &done); err != nil || code != 0 || done.Restored != 1 || done.Digest != p.Digest {
		t.Fatalf("apply: %s %d %v", text, code, err)
	}
	if target, err := os.Readlink(link); err != nil || target != "python-exec2c" {
		t.Fatalf("link: %q %v", target, err)
	}
}

func TestRetiredPythonDependencyIsStillRequired(t *testing.T) {
	old := vdb.Package{Category: "dev-python", Package: "retired", Version: "1", Slot: "0", EAPI: "8"}
	for _, class := range []string{"runtime", "post", "none"} {
		parent := vdb.Package{Category: "dev-python", Package: "consumer", Version: "2", Slot: "0", EAPI: "8"}
		switch class {
		case "runtime":
			parent.RDepend = old.CP()
		case "post":
			parent.PDepend = old.CP()
		}
		nodes := graph.ResolverNodes{parent.CP(): {InstalledVersions: []vdb.Package{parent}}, old.CP(): {InstalledVersions: []vdb.Package{old}}}
		details := []resolve.ConflictDetail{{Kind: "post-solve-verification", Package: old.CP(), Slot: old.Slot}}
		got := retainedBlockers(nodes, details)
		if class == "none" {
			if len(got) != 0 {
				t.Fatalf("invented dependency: %v", got)
			}
		} else if len(got) != 1 || !strings.Contains(got[0], old.CPV()) || !strings.Contains(got[0], "required by "+parent.CPV()) {
			t.Fatalf("%s: %v", class, got)
		}
	}
}
