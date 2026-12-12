package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func machineRows(t *testing.T, command, mode string, status int, run func() int) []map[string]any {
	t.Helper()
	out, code := captureInfoOutput(t, run)
	var doc struct {
		Schema        int
		Command, Mode string
		Results       []map[string]any
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != status || doc.Schema != 1 || doc.Command != command || doc.Mode != mode || doc.Results == nil {
		t.Fatalf("want %s %s exit %d, got %d %q (%v)", command, mode, status, code, out, err)
	}
	return doc.Results
}

func TestMachinePackageResults(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, db, repo, config)()
	*jsonOutput = true
	if err := os.WriteFile(filepath.Join(db, "cat/old-1/CONTENTS"), []byte("dir /a missing directory\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, args, key string
		value           any
		status          int
	}{
		{"list", "--versions", "cpv", "cat/old-1", 0},
		{"has", "--has cat/missing", "installed", false, 1},
		{"match", "--match cat/old", "cpv", "cat/old-1", 0},
		{"best", "--best cat/old cat/missing", "atom", "cat/old", 0},
		{"size", "--size cat/old", "bytes", float64(0), 0},
		{"contents", "--contents cat/old", "path", "/a missing directory", 0},
		{"check", "--check cat/old", "ok", false, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			rows := machineRows(t, "installed", tc.mode, tc.status, func() int { return runInstalled(strings.Fields(tc.args), "", db) })
			if len(rows) == 0 || rows[0][tc.key] != tc.value {
				t.Fatalf("unexpected rows %v", rows)
			}
		})
	}
	detail := machineRows(t, "installed", "check", 1, func() int { return runInstalled([]string{"--check", "cat/old"}, "", db) })
	mismatch := detail[0]["mismatches"].([]any)[0].(map[string]any)
	if mismatch["path"] != "/a missing directory" || mismatch["problem"] != "file missing" {
		t.Fatal(mismatch)
	}
	rows := machineRows(t, "installed", "match", 1, func() int { return runInstalled([]string{"--match", "cat/missing"}, "", db) })
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	rows = machineRows(t, "query", "metadata", 0, func() int { return runQuery([]string{"--metadata", "SLOT,RDEPEND", "--type=installed", "cat/old"}, "") })
	if len(rows) != 2 || rows[1]["name"] != "RDEPEND" || rows[1]["value"] != "cat/old" {
		t.Fatal(rows)
	}
	rows = machineRows(t, "state", "installed", 0, func() int { return runState([]string{"installed"}, "", db) })
	if len(rows) != 1 || rows[0]["repository"] != "gentoo" {
		t.Fatal(rows)
	}
	for _, run := range []func() int{
		func() int { return runInstalled([]string{"--best", "cat/old", "!!!"}, "", db) },
		func() int {
			return runQuery([]string{"--metadata", "SLOT,../invalid", "--type=installed", "cat/old"}, "")
		},
		func() int { return runInstalled([]string{"--null"}, "", db) },
	} {
		if out, code := captureInfoOutput(t, run); code != 2 || out != "" {
			t.Fatalf("partial output %q, exit %d", out, code)
		}
	}
}

func TestMachineConfigResults(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, db, repo, config)()
	t.Setenv("EROOT", root)
	*jsonOutput = true
	for name, data := range map[string]string{
		"etc/portage/make.conf":  "CONFIG_PROTECT=\"/etc\"\nPRIVATE_TOKEN=\"confidential\"\n",
		"etc/dispatch-conf.conf": "archive-dir=/archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\n",
		"etc/test.conf":          "confidential local\n", "etc/._cfg0001_test.conf": "confidential incoming\n", "archive/etc/test.conf.1": "confidential earlier\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows := machineRows(t, "info", "value", 0, func() int { return runInfoQuery([]string{"--value", "VDB_PATH", "VDB_PATH"}) })
	if len(rows) != 2 || rows[0]["value"] != db {
		t.Fatal(rows)
	}
	rows = machineRows(t, "info", "system", 0, func() int { return runInfoQuery(nil) })
	if data, _ := json.Marshal(rows); strings.Contains(string(data), "confidential") {
		t.Fatal("unexpected private variable")
	}
	for _, tc := range []struct {
		mode, args, key string
		value           any
		preview         bool
	}{
		{"history", "--history /etc/test.conf", "slot", float64(1), false},
		{"restore", "--restore /etc/test.conf 1", "changed", true, true},
		{"pending", "", "sequence", float64(1), true},
	} {
		*pretend = tc.preview
		rows := machineRows(t, "dispatch-conf", tc.mode, 0, func() int { return runDispatchConf(strings.Fields(tc.args)) })
		if len(rows) != 1 || rows[0][tc.key] != tc.value {
			t.Fatal(rows)
		}
		if data, _ := json.Marshal(rows); strings.Contains(string(data), "confidential") {
			t.Fatal("unexpected configuration contents")
		}
	}
	*pretend = false
	for _, args := range [][]string{nil, {"--restore", "/etc/test.conf", "1"}} {
		if out, code := captureInfoOutput(t, func() int { return runDispatchConf(args) }); out != "" || code != 2 {
			t.Fatalf("unexpected interactive output %q, code %d", out, code)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "etc/test.conf")); err != nil || string(data) != "confidential local\n" {
		t.Fatal("live file modified")
	}
}
func TestMachineMaintenanceReports(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, db, repo, config)()
	*jsonOutput = true
	savedResume := *resumeFile
	defer func() { *resumeFile = savedResume }()
	*resumeFile = filepath.Join(root, "resume")
	machineRows(t, "maintain", "merges", 0, func() int { return runMaintain([]string{"merges", "--check"}) })
	machineRows(t, "maintain", "resume", 0, func() int { return runMaintain([]string{"resume", "--check"}) })
	if err := os.WriteFile(*resumeFile, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	machineRows(t, "maintain", "resume", 1, func() int { return runMaintain([]string{"resume", "--check"}) })
	for _, args := range [][]string{{"merges", "--purge"}, {"merges", "--fix"}, {"resume", "--fix"}} {
		if out, code := captureInfoOutput(t, func() int { return runMaintain(args) }); code != 2 || out != "" {
			t.Fatalf("unsafe invocation %v: %d %q", args, code, out)
		}
	}
	*pretend = true
	machineRows(t, "maintain", "resume-fix", 1, func() int { return runMaintain([]string{"resume", "--fix"}) })
	machineRows(t, "maintain", "merges-purge", 0, func() int { return runMaintain([]string{"merges", "--purge"}) })
	if data, err := os.ReadFile(*resumeFile); err != nil || string(data) != "invalid" {
		t.Fatal("modified resume file")
	}
	machineRows(t, "info", "preserved-libs", 1, func() int { return runInfoQuery([]string{"--preserved-libs"}) })
	for _, cmd := range []string{"env-update", "ldconfig", "config", "quickpkg", "revdep-rebuild", "index", "sync", "depclean", "prune", "select", "deselect", "uninstall"} {
		if !jsonPreviewOnly(cmd, nil) {
			t.Errorf("%s should require preview", cmd)
		}
	}
	for _, cmd := range []string{"env-update", "ldconfig", "config", "quickpkg", "revdep-rebuild"} {
		machineRows(t, cmd, "preview", 0, func() int {
			switch cmd {
			case "env-update":
				runEnvUpdate()
			case "ldconfig":
				runLdConfig()
			case "config":
				runConfig([]string{"cat/old"}, repo)
			case "quickpkg":
				runQuickPkg([]string{"cat/old"})
			case "revdep-rebuild":
				runRevdepRebuild()
			}
			return 0
		})
	}
}

func TestMachineNewsPreservesUnreadState(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, db, repo, config)()
	*jsonOutput = true
	*pretend = true
	name := "2026-01-01-first"
	dir := filepath.Join(repo, "metadata/news", name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".en.txt"), []byte("Title: A test\nAuthor: Admin\nPosted: 2026-01-01\nRevision: 1\nNews-Item-Format: 2.0\n\nTest message\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"list"}, {"display", "1"}, {"read", "all"}, {"list"}} {
		rows := machineRows(t, "news", args[0], 0, func() int { runNews(args); return 0 })
		if len(rows) != 1 || args[0] == "list" && rows[0]["unread"] != true {
			t.Fatal(rows)
		}
	}
}
func TestConcurrentInstalledListingKeepsOrder(t *testing.T) {
	root := t.TempDir()
	var expected strings.Builder
	for i := 0; i < 48; i++ {
		cpv := fmt.Sprintf("category-%02d/demo-1-r1", i)
		if err := os.MkdirAll(filepath.Join(root, cpv), 0700); err != nil {
			t.Fatal(err)
		}
		expected.WriteString("=" + cpv + "\x00")
	}
	for range 3 {
		out, status := captureInfoOutput(t, func() int { return runInstalled([]string{"-=", "-0"}, "", root) })
		if out != expected.String() || status != 0 {
			t.Fatalf("unexpected installed order: %q, %d", out, status)
		}
	}
}
