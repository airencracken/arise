package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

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
