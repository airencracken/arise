//go:build live_portage

package walker

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

// Compare direct version listings only. An API returning a filename says
// nothing about whether a resolver would accept or install that version.
func TestCompareTreeVersions(t *testing.T) {
	const adapter = `
import json, pathlib, sys
import portage, pkgcore
from portage.dbapi.porttree import portdbapi
from pkgcore.ebuild.repository import UnconfiguredTree

def observe(path):
    root = pathlib.Path(path)
    repo = root / "repo"
    conf = root / "etc/portage"
    conf.mkdir(parents=True)
    (conf / "repos.conf").write_text(f"[DEFAULT]\nmain-repo = repo\n[repo]\nlocation = {repo}\nauto-sync = no\n")
    node = repo / "profiles/default"
    node.mkdir()
    (node / "make.defaults").write_text('ARCH="amd64"\n')
    (conf / "make.profile").symlink_to(node)
    (repo / "metadata").mkdir(exist_ok=True)
    (repo / "metadata/layout.conf").write_text("masters =\n")
    cfg = portage.config(config_root=path, target_root=path, env={})
    db = portdbapi(mysettings=cfg)
    other = UnconfiguredTree(str(repo))
    return [sorted(map(str, db.cp_list("cat/pkg", mytree=str(repo)))),
            sorted("cat/pkg-" + v for v in other.versions.get(("cat", "pkg"), ()))]

json.dump(dict(versions=[portage.VERSION, pkgcore.__version__],
               results=[observe(path) for path in sys.argv[1:]]), sys.stdout)
`
	args := []string{"-I", "-B", "-c", adapter}
	var names []string
	var versions [][]string
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.TreeCases(api) {
			switch tc.Name {
			case "ordinary", "linked", "parent-link", "linked-policy", "hidden", "missing-category", "misnamed", "empty-package", "missing-package", "dangling", "unknown":
			default: // Exclude master and category policy from the comparison.
				continue
			}
			dir, err := pmscheck.MakeTree(api, tc.Args)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Error(err)
				}
			})
			r, err := NewHeaderReader(filepath.Join(dir, "repo"))
			if err != nil {
				t.Fatal(err)
			}
			vs, err := r.Versions("cat/pkg")
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, v := range vs {
				ids = append(ids, "cat/pkg-"+v.Version)
			}
			slices.Sort(ids)
			if !slices.Equal(ids, strings.Fields(tc.Want)[1:]) {
				t.Fatalf("%s: %v", tc.Name, ids)
			}
			names = append(names, api+"/"+tc.Name)
			versions = append(versions, ids)
			args = append(args, dir)
		}
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), "python3.14", args...)
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	var report struct {
		Versions []string
		Results  [][][]string
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if len(names) != 33 || len(report.Results) != len(names) || len(report.Versions) != 2 {
		t.Fatal("incomplete comparison")
	}
	t.Logf("Portage %s, pkgcore %s, %d inputs", report.Versions[0], report.Versions[1], len(names))
	for i, pair := range report.Results {
		if len(pair) != 2 {
			t.Fatal(names[i])
		}
		if !slices.Equal(versions[i], pair[0]) || !slices.Equal(versions[i], pair[1]) {
			t.Logf("%s Arise %q Portage %q pkgcore %q", names[i], versions[i], pair[0], pair[1])
		}
	}
	if stderr.Len() > 0 {
		t.Log(stderr.String())
	}
}
