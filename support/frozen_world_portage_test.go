//go:build live_portage && linux

package support

import (
	"bytes"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Both tools see the same synthetic repository, profile and installed state
// at their native paths. No host package database or network is writable.
func TestFrozenWorldPortage(t *testing.T) {
	for _, tool := range []string{"emerge", "bwrap"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("requires %s", tool)
		}
	}
	bin := t.TempDir()
	for _, cmd := range []string{"arise", "arise-plan-compare"} {
		if data, err := exec.Command("go", "build", "-o", filepath.Join(bin, cmd), "../cmd/"+cmd).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v %s", cmd, err, data)
		}
	}
	for _, tc := range []struct {
		name                  string
		choices, budget, want int
	}{
		{"slot-rebuild", 0, 20, 2}, {"blocker-removal", -1, 20, 2}, {"world-pins", 20, 20, 41}, {"world-pins-expanded-budget", 20, 100, 41},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFrozenWorld(t, root, tc.choices)
			run := frozenWorldRunner(t, root, bin)
			if data, err := run("arise", "--db", "/tmp/data", "index"); err != nil {
				t.Fatalf("index: %v %s", err, data)
			}
			data, err := run("arise-plan-compare", "--arise-db", "/tmp/data", "--deep", "--newuse", "--json", "--backtrack", strconv.Itoa(tc.budget), "--capture-dir", "/tmp/capture")
			var report struct {
				AriseCount      int               `json:"arise_count"`
				AriseVerified   bool              `json:"arise_verified"`
				PortageResolved bool              `json:"portage_resolved"`
				Class           string            `json:"comparison_class"`
				Equivalent      bool              `json:"equivalent"`
				Accepted        bool              `json:"accepted"`
				Differences     []json.RawMessage `json:"differences"`
			}
			if json.Unmarshal(data, &report) != nil || !report.AriseVerified || report.AriseCount != tc.want {
				t.Fatalf("world comparison failed: %v %s", err, data)
			}
			// Future Portage versions may solve the tight budget case too.
			if tc.choices == 20 && tc.budget == 20 && !report.PortageResolved {
				if err == nil || report.Class != "inconclusive" || report.Accepted {
					t.Fatalf("accepted partial plan: %s", data)
				}
			} else if err != nil || !report.Equivalent || !report.Accepted || len(report.Differences) != 0 {
				t.Fatalf("expected identical actions and validated states: %v %s", err, data)
			}
			replay := exec.Command(filepath.Join(bin, "arise-plan-compare"), "--replay-dir", filepath.Join(root, "scratch", "capture"), "--json")
			replay.Env = []string{"PATH=/nonexistent"}
			again, replayErr := replay.CombinedOutput()
			if (err == nil) != (replayErr == nil) || !bytes.Equal(data, again) {
				t.Fatalf("offline replay differed: %v %s", replayErr, again)
			}
			t.Logf("%d actions, budget %d, %s", report.AriseCount, tc.budget, report.Class)
		})
	}
}

func frozenWorldRunner(t *testing.T, root, bin string) func(...string) ([]byte, error) {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	group, err := user.LookupGroupId(u.Gid)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-net", "--chdir", "/"}
	for _, path := range []string{"var/db", "etc/portage", "var/lib/portage"} {
		args = append(args, "--ro-bind", filepath.Join(root, path), "/"+path)
	}
	for _, path := range []string{"var/cache/edb", "var/tmp", "tmp"} {
		dir := filepath.Join(root, "scratch")
		if path != "tmp" {
			dir = filepath.Join(root, path)
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--bind", dir, "/"+path)
	}
	args = append(args, "--ro-bind", bin, "/tmp/tools")
	return func(argv ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "bwrap", append(args, argv...)...)
		cmd.Env = []string{"PATH=/tmp/tools:/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/tmp", "LC_ALL=C", "FEATURES=-news", "PYTHONDONTWRITEBYTECODE=1", "PORTAGE_USERNAME=" + u.Username, "PORTAGE_GRPNAME=" + group.Name}
		return cmd.CombinedOutput()
	}
}

func writeFrozenWorld(t *testing.T, root string, n int) {
	t.Helper()
	write := func(name, value string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const repo = "var/db/repos/gentoo/"
	write("etc/portage/repos.conf", "[DEFAULT]\nmain-repo = gentoo\n[gentoo]\nlocation = /var/db/repos/gentoo\nauto-sync = no")
	write("etc/portage/make.conf", "ARCH=amd64\nCHOST=x86_64-pc-linux-gnu\nACCEPT_KEYWORDS=amd64\nACCEPT_LICENSE=\"*\"\nUSE=\"-*\"")
	if err := os.Symlink("/"+repo+"profiles/test", filepath.Join(root, "etc/portage/make.profile")); err != nil {
		t.Fatal(err)
	}
	write(repo+"metadata/layout.conf", "masters =\ncache-formats = md5-dict\nprofile-formats = portage-2\nthin-manifests = true")
	write(repo+"profiles/repo_name", "gentoo")
	write(repo+"profiles/arch.list", "amd64")
	write(repo+"profiles/categories", "app-misc\ndev-libs\nsys-apps")
	write(repo+"profiles/test/eapi", "8")
	write(repo+"profiles/test/make.defaults", "ARCH=amd64\nUSERLAND=GNU\nKERNEL=linux")
	write(repo+"profiles/profiles.desc", "amd64 test stable")
	if err := os.MkdirAll(filepath.Join(root, "var/db/pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	pkg := func(cp, version, slot, deps string) {
		_, pn, _ := strings.Cut(cp, "/")
		text := fmt.Sprintf("EAPI=8\nSLOT=%s\nDESCRIPTION=test\nKEYWORDS=amd64\nLICENSE=MIT\nRDEPEND=\"%s\"", slot, deps)
		write(repo+cp+"/"+pn+"-"+version+".ebuild", text)
		cache := strings.ReplaceAll(text, "\"", "")
		write(repo+"metadata/md5-cache/"+cp+"-"+version, fmt.Sprintf("%s\n_md5_=%x", cache, md5.Sum([]byte(text+"\n"))))
	}
	install := func(cp, slot, dep string) {
		category, pn, _ := strings.Cut(cp, "/")
		for key, value := range map[string]string{"CATEGORY": category, "PF": pn + "-1", "EAPI": "8", "SLOT": slot, "RDEPEND": dep, "repository": "gentoo", "CONTENTS": "dir /usr", "IUSE": "", "USE": "", "BUILD_TIME": "100", "COUNTER": "1", "LICENSE": "MIT", "KEYWORDS": "amd64"} {
			write("var/db/pkg/"+cp+"-1/"+key, value)
		}
	}
	world := []string{"app-misc/client"}
	if n < 0 {
		pkg("app-misc/legacy", "1", "0", "")
		pkg("app-misc/client", "1", "0", "!app-misc/legacy")
		install("app-misc/legacy", "0", "")
	} else if n == 0 {
		pkg("dev-libs/shared", "1", "0/1", "")
		pkg("dev-libs/shared", "2", "0/2", "")
		pkg("app-misc/client", "1", "0", "dev-libs/shared:=")
		install("app-misc/client", "0", "dev-libs/shared:0/1=")
		install("dev-libs/shared", "0/1", "")
		world = append(world, "dev-libs/shared")
	} else {
		var deps []string
		for i := range n {
			first, second, shared := fmt.Sprintf("app-misc/first%d", i), fmt.Sprintf("app-misc/second%d", i), fmt.Sprintf("dev-libs/shared%d", i)
			deps = append(deps, "|| ( "+first+" "+second+" )")
			pkg(first, "1", "0", "="+shared+"-1")
			pkg(second, "1", "0", "="+shared+"-2")
			pkg(shared, "1", "0", "")
			pkg(shared, "2", "0", "")
			world = append(world, "="+shared+"-2")
		}
		pkg("app-misc/client", "1", "0", strings.Join(deps, " "))
	}
	write("var/lib/portage/world", strings.Join(world, "\n"))
}
