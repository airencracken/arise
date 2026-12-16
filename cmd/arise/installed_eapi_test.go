package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSInstalledListEAPI(t *testing.T) {
	wasJSON := *jsonOutput
	defer func() { *jsonOutput = wasJSON }()
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			for pf, level := range map[string]string{"legacy-1": "missing", "pkg-1": api + "\n", "pkg-2": "0" + api + "\n", "pkg-3": "10", "pkg-4": api + "\n\n", "pkg-5": ""} {
				dir := filepath.Join(root, "cat", pf)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if level == "missing" {
					continue
				}
				for name, value := range map[string]string{"EAPI": level, "repository": "gentoo\n", "BUILD_TIME": "1\n"} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			*jsonOutput = false
			out, rc := captureInfoOutput(t, func() int { return runInstalled([]string{"-=", "--null"}, "", root) })
			if rc != 0 || out != "=cat/legacy-1\x00=cat/pkg-1\x00" {
				t.Errorf("stream: %q (%d)", out, rc)
			}
			*jsonOutput = true
			for selector, want := range map[string]string{"--versions": "cat/legacy-1 cat/pkg-1", "repo": "cat/pkg-1", "buildtime": "cat/pkg-1", "no-repo": "cat/legacy-1", "no-buildtime": "cat/legacy-1"} {
				rows := machineRows(t, "installed", "list", 0, func() int { return runInstalled([]string{selector}, "", root) })
				var cpvs []string
				for _, row := range rows {
					cpvs = append(cpvs, row["cpv"].(string))
				}
				if got := strings.Join(cpvs, " "); got != want {
					t.Errorf("selector %q: %s", selector, got)
				}
			}
		})
	}
}

func TestPMSPreservedSlotEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			repo, db := t.TempDir(), t.TempDir()
			oldRepo, oldDB := *repoPath, *vdbDir
			*repoPath, *vdbDir = repo, db
			defer func() { *repoPath, *vdbDir = oldRepo, oldDB }()
			write := func(path, value string) {
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			const cp = "app-arise-test/slot-probe"
			const cpv = cp + "-1"
			write(filepath.Join(repo, cp, "slot-probe-1.ebuild"), "EAPI=0"+api+"\nSLOT=3\n")
			write(filepath.Join(repo, "metadata/md5-cache", cpv), "EAPI="+api+"\nSLOT=3\n")
			if repositoryHasSlot("app-arise-test", "slot-probe", "3") {
				t.Error("unknown header passed using cached slot")
			}
			write(filepath.Join(repo, cp, "slot-probe-2.ebuild"), "EAPI="+api+"\nSLOT=2\n")
			write(filepath.Join(repo, "metadata/md5-cache", cp+"-2"), "EAPI=10\nSLOT=4\n")
			if !repositoryHasSlot("app-arise-test", "slot-probe", "2") || repositoryHasSlot("app-arise-test", "slot-probe", "4") {
				t.Error("stale slot hid a supported replacement")
			}
			write(filepath.Join(db, cpv, "EAPI"), api+"\n")
			write(filepath.Join(db, cpv, "SLOT"), "3\n")
			if got := unavailablePreservedRepairs([]string{cpv}); len(got) != 1 || got[0].Action != "inspection-required" || got[0].Command != "" {
				t.Errorf("incomplete linkage scan suggested a removal: %+v", got)
			}
			write(filepath.Join(db, cpv, "NEEDED.ELF.2"), "X86_64;/usr/lib/libtest.so;libtest.so;;\n")
			got := unavailablePreservedRepairs([]string{cpv})
			if len(got) != 1 || got[0].Action != "evaluate-removal" {
				t.Errorf("unavailable slot: %+v", got)
			}
			write(filepath.Join(repo, cp, "slot-probe-3.ebuild"), "EAPI="+api+"\nSLOT=\"$PV\"\n")
			if got := unavailablePreservedRepairs([]string{cpv}); len(got) != 0 {
				t.Errorf("unresolved slot allowed removal: %+v", got)
			}
			write(filepath.Join(repo, cp, "slot-probe-3.ebuild"), "EAPI="+api+"\nSLOT=2\n")
			write(filepath.Join(db, cpv, "EAPI"), "10\n")
			if got := unavailablePreservedRepairs([]string{cpv}); len(got) != 0 {
				t.Errorf("unknown installed record: %+v", got)
			}
		})
	}
}
