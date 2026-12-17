package main

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/vdbrepair"
)

func TestMaintainVDBPreviewApprovalAndScope(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	backup := t.TempDir()
	const target = "cat/old-1"
	for _, dir := range []string{filepath.Join(vdb, target), filepath.Join(backup, target), filepath.Join(vdb, "cat/other-2")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for key, value := range map[string]string{"EAPI": "8\n", "SLOT": "0\n", "CONTENTS": "", "repository": "gentoo\n", "BUILD_TIME": "100\n", "PF": filepath.Base(dir), "CATEGORY": "cat", "USE": "", "IUSE": "", "COUNTER": "4", "RDEPEND": "${DEPEND}"} {
			if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeDonor := func(text string) {
		if err := os.WriteFile(filepath.Join(backup, target, "RDEPEND"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeDonor("cat/lib:0/3=\n")
	run := func(want int, args ...string) {
		t.Helper()
		if code := runMaintain(append([]string{"vdb"}, args...)); code != want {
			t.Fatalf("%q exit %d want %d", args, code, want)
		}
	}
	run(2, "--fix")
	run(2, "--fix", "--from-vdb", backup, "--from-repo", repo)
	run(1, "--check", "--from-vdb", backup, target)
	run(1, "--fix", "--from-vdb", backup)
	*pretend = true
	*savePlan = filepath.Join(root, "plan.json")
	run(0, "--fix", "--from-vdb", backup, target)
	raw, err := os.ReadFile(*savePlan)
	if err != nil {
		t.Fatal(err)
	}
	var plan vdbrepair.Document
	if err := json.Unmarshal(raw, &plan); err != nil || !plan.Complete || plan.Operation != "maintain-vdb" || len(plan.Actions) != 1 {
		t.Fatalf("plan: %s, %v", raw, err)
	}
	*pretend, *approvePlan, *savePlan = false, *savePlan, ""
	writeDonor("cat/changed")
	run(1, "--fix", "--from-vdb", backup, target)
	check := func(pkg, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(vdb, pkg, "RDEPEND"))
		if err != nil || string(data) != want {
			t.Fatalf("%s: %q: %v", pkg, data, err)
		}
	}
	check(target, "${DEPEND}")
	writeDonor("cat/lib:0/3=\n")
	run(0, "--fix", "--from-vdb", backup, target)
	check(target, "cat/lib:0/3=\n")
	check("cat/other-2", "${DEPEND}")
	run(1, "--fix", "--from-vdb", backup, target)
	*approvePlan = ""
	run(0, "--check", "--from-vdb", backup, target)
}

func TestMaintainVDBDeclarationRepairRequiresReviewedPlan(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	const target = "cat/old-1"
	const ebuild = "EAPI=8\n"
	for path, text := range map[string]string{
		filepath.Join(vdb, target, "CATEGORY"):            "cat",
		filepath.Join(vdb, target, "PF"):                  "old-1",
		filepath.Join(vdb, target, "COUNTER"):             "123",
		filepath.Join(vdb, target, "IUSE"):                "foo\n",
		filepath.Join(vdb, target, "USE"):                 "foo bar\n",
		filepath.Join(vdb, target, "old-1.ebuild"):        ebuild,
		filepath.Join(repo, "cat/old/old-1.ebuild"):       ebuild,
		filepath.Join(repo, "metadata/md5-cache", target): fmt.Sprintf("EAPI=8\nSLOT=0\nIUSE=foo bar\n_md5_=%x\n", md5.Sum([]byte(ebuild))),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"vdb", "--fix", "--from-repo", repo, "--restore-iuse", target}
	if code := runMaintain(args); code != 1 {
		t.Fatalf("unapproved repair exit %d", code)
	}
	*pretend, *savePlan = true, filepath.Join(root, "review.json")
	if code := runMaintain(args); code != 0 {
		t.Fatalf("preview exit %d", code)
	}
	check := func(want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(vdb, target, "IUSE"))
		if err != nil || string(data) != want {
			t.Fatalf("IUSE %q: %v", data, err)
		}
	}
	check("foo\n")
	*pretend, *approvePlan, *savePlan = false, *savePlan, ""
	if code := runMaintain(args); code != 0 {
		t.Fatalf("approved repair exit %d", code)
	}
	check("foo bar\n")
}

func TestMaintainVDBReportsInterruptedOperationBeforeNoOp(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	r := vdbrepair.Request{Root: root, VDB: vdb, Backup: t.TempDir(), Journal: *journalDir}
	j, err := journal.Begin(r.Journal, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Rollback()
	if code, err := maintainVDB(t.Context(), r, false); code != 1 || err == nil || !strings.Contains(err.Error(), "arise recover status") {
		t.Fatalf("got %d %v", code, err)
	}
	if code, err := maintainVDB(t.Context(), r, true); code != 0 || err != nil {
		t.Fatalf("read-only check: %d %v", code, err)
	}
}
