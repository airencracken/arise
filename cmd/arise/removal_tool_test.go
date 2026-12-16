package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/gentooling/pmscheck"
)

// Each unmerge gets its own CLI process and approved plan. In particular,
// removing an install tool must not silently remove its former consumer.
func TestPMSRemovalTool(t *testing.T) {
	for _, tc := range pmscheck.RemovalToolCases() {
		t.Run(tc.EAPI+"/"+tc.Name, func(t *testing.T) {
			t.Parallel()
			checkRemovalTool(t, tc, false)
		})
	}
}

// A failed hook and a successful optional absence must remain distinguishable
// even when both transactions have already committed the unmerge.
func TestRemovalToolFailure(t *testing.T) {
	for _, tc := range pmscheck.RemovalToolCases() {
		if !tc.RemoveTool {
			t.Run(tc.EAPI, func(t *testing.T) {
				t.Parallel()
				checkRemovalTool(t, tc, true)
			})
		}
	}
}

func checkRemovalTool(t *testing.T, tc pmscheck.RemovalToolCase, broken bool) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	cfg, write, run := removalFixture(t, base, root, root, "")
	for _, pkg := range []struct{ name, body string }{{"pms-tool", tc.Tool}, {"pms-client", tc.Consumer}} {
		write(filepath.Join(cfg.RepoDir, "app-misc", pkg.name, pkg.name+"-1.ebuild"), pkg.body)
		if err := rebuild.RebuildPackage(t.Context(), "app-misc/"+pkg.name+"-1", &cfg); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || strings.TrimSpace(string(data)) != want {
			t.Fatalf("%s: got %q, want %q (%v)", name, data, want, err)
		}
	}
	check("var/db/pkg/app-misc/pms-client-1/IDEPEND", "app-misc/pms-tool")
	const trace = "var/tmp/pms-removal-trace"
	const installed = "preinst present\npostinst present"
	check(trace, installed)
	remove := func(name string) {
		t.Helper()
		out, err := run("--pretend", "--json", "uninstall", "app-misc/"+name)
		var plan jsonPlan
		if err != nil || json.Unmarshal([]byte(out), &plan) != nil || len(plan.PlanSHA256) != 64 || len(plan.Uninstall) != 1 {
			t.Fatalf("preview %s: %v %s", name, err, out)
		}
		check(trace, installed)
		out, err = run("--approve-plan-sha256", plan.PlanSHA256, "uninstall", "app-misc/"+name)
		if broken {
			if err == nil || !strings.Contains(out, "committed package journal") || !strings.Contains(out, "installer failed") || !strings.Contains(out, "Published complete pre-removal recovery set") {
				t.Fatalf("incorrect committed failure: %v %s", err, out)
			}
		} else if err != nil {
			t.Fatalf("remove %s: %v %s", name, err, out)
		}
		if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc", name+"-1")); !os.IsNotExist(err) {
			t.Fatalf("%s record remains: %v", name, err)
		}
	}
	if tc.RemoveTool {
		remove("pms-tool")
	}
	check("opt/pms-client/payload", "payload")
	if broken {
		write(filepath.Join(root, "opt/pms-tool/pms-install-tool"), "#!/bin/sh\nexit 1\n")
		tc.Trace = installed + "\n"
	}
	remove("pms-client")
	if data, err := os.ReadFile(filepath.Join(root, trace)); err != nil || string(data) != tc.Trace {
		t.Fatalf("trace %q want %q: %v", data, tc.Trace, err)
	}
	if _, err := os.Stat(filepath.Join(root, "opt/pms-client/payload")); !os.IsNotExist(err) {
		t.Fatalf("client payload remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "opt/pms-tool/pms-install-tool")); tc.RemoveTool && !os.IsNotExist(err) || !tc.RemoveTool && err != nil {
		t.Fatalf("unexpected tool state: %v", err)
	}
}
