package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func infoFixture(t *testing.T, eapi string) (string, string, string) {
	t.Helper()
	root, db, repo, config := writeMoveInstCommandFixture(t)
	t.Cleanup(setMoveInstGlobals(t, root, db, repo, config))
	overlay := filepath.Join(root, "overlay")
	for file, text := range map[string]string{
		filepath.Join(config, "repos.conf"):            "[gentoo]\nlocation = " + repo + "\n[overlay]\nlocation = " + overlay + "\nmasters = gentoo\n",
		filepath.Join(repo, "profiles/eapi"):           eapi + "\n",
		filepath.Join(overlay, "profiles/eapi"):        eapi + "\n",
		filepath.Join(overlay, "profiles/repo_name"):   "overlay\n",
		filepath.Join(overlay, "metadata/layout.conf"): "masters = gentoo\n",
		filepath.Join(repo, "profiles/info_pkgs"):      "# comment\ncat/old\n\ncat/absent\n",
		filepath.Join(overlay, "profiles/list"):        "cat/old\ncat/tool:1\n",
		filepath.Join(repo, "profiles/info_vars"):      "PRIVATE_TOKEN\n",
		filepath.Join(repo, "licenses/GPL-2"):          "text",
		filepath.Join(repo, "eclass/example.eclass"):   "# test",
		filepath.Join(repo, "eclass/default.eclass"):   "",
		filepath.Join(repo, "eclass/9bad.eclass"):      "",
		filepath.Join(repo, "profiles/data.eclass"):    "",
		filepath.Join(db, "cat/old-10/CONTENTS"):       "",
		filepath.Join(db, "cat/old-2/CONTENTS"):        "",
		filepath.Join(db, "cat/old-3/SLOT"):            "0\n",
		filepath.Join(db, "cat/tool-1/SLOT"):           "0\n",
		filepath.Join(db, "cat/tool-1/CONTENTS"):       "",
		filepath.Join(db, "cat/tool-2/SLOT"):           "1/2\n",
		filepath.Join(db, "cat/tool-2/CONTENTS"):       "",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("list", filepath.Join(overlay, "profiles/info_pkgs")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PRIVATE_TOKEN", "do-not-print")
	return repo, overlay, db
}

func TestPMSInfoPackages(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			repo, _, _ := infoFixture(t, eapi)
			out, code := captureInfoOutput(t, func() int { return runInfoQuery(nil) })
			want := "cat/old 1, 2, 10 cat/tool 2"
			if code != 0 || !strings.Contains(out, "Repository: "+repo+" ") || !strings.Contains(strings.Join(strings.Fields(out), " "), want) || strings.Count(out, "cat/old") != 1 || strings.Contains(out, "cat/tool-1") || strings.Contains(out, "cat/old-3") || strings.Contains(out, "do-not-print") {
				t.Errorf("system report exit %d, got %q", code, out)
			}
			*jsonOutput = true
			rows := machineRows(t, "info", "system", 0, func() int { return runInfoQuery(nil) })
			if len(rows) != 1 || rows[0]["repository"] != repo || fmt.Sprint(rows[0]["installed_packages"]) != "[cat/old-1 cat/old-2 cat/old-10 cat/tool-2]" || strings.Contains(fmt.Sprint(rows), "do-not-print") {
				t.Fatalf("system JSON %v", rows)
			}
		})
	}
}

func TestPMSInfoInvalidList(t *testing.T) {
	repo, _, _ := infoFixture(t, "9")
	file := filepath.Join(repo, "profiles/info_pkgs")
	if err := os.WriteFile(file, []byte("cat/old\n../bad\n"), 0644); err != nil {
		t.Fatal(err)
	}
	*jsonOutput = true
	if out, code := captureInfoOutput(t, func() int { return runInfoQuery(nil) }); code == 0 || out != "" {
		t.Fatalf("invalid list returned %d %q", code, out)
	}
}

func TestPMSInfoAssets(t *testing.T) {
	repo, overlay, _ := infoFixture(t, "9")
	for _, tc := range []struct{ arg, repository, name, want string }{
		{"--eclasses", "overlay", "", "example"},
		{"--eclass-path", "overlay", "example", filepath.Join(repo, "eclass/example.eclass")},
		{"--eclass-path", "gentoo", "../profiles/data", ""},
		{"--eclass-path", "gentoo", "default", ""},
		{"--license-path", "gentoo", "../profiles/repo_name", ""},
		{"--license-path", "overlay", "GPL-2", filepath.Join(repo, "licenses/GPL-2")},
	} {
		args := []string{tc.arg, tc.repository}
		if tc.name != "" {
			args = append(args, tc.name)
		}
		out, code := captureInfoOutput(t, func() int { return runInfoQuery(args) })
		if (code == 0) != (tc.want != "") || strings.TrimSpace(out) != tc.want {
			t.Errorf("%v got %d %q want %q", args, code, out, tc.want)
		}
	}
	path := filepath.Join(overlay, "licenses/GPL-2")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../profiles/list", path); err != nil {
		t.Fatal(err)
	}
	*jsonOutput = true
	rows := machineRows(t, "info", "license-path", 0, func() int { return runInfoQuery([]string{"--license-path", "overlay", "GPL-2"}) })
	if len(rows) != 1 || rows[0]["path"] != path {
		t.Fatal(rows)
	}
}
