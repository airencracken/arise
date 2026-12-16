package rebuild

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

func TestPMSQueryEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := queryVDBs{t.TempDir(), t.TempDir(), t.TempDir()}
			write := func(path, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for domain, root := range map[string]string{"1": db.root, "2": db.sysroot, "3": db.broot} {
				write(filepath.Join(root, "cat/pkg-"+domain, "EAPI"), api+"\n")
				write(filepath.Join(root, "cat/pkg-4/EAPI"), "0"+api+"\n")
				write(filepath.Join(root, "cat/future-5/EAPI"), "10\n")
				write(filepath.Join(root, "cat/legacy-1/SLOT"), "0\n")
				if best, err := installedquery.Best(root, "cat/pkg", nil); err != nil || best != "cat/pkg-"+domain {
					t.Fatalf("runtime matching: %q %v", best, err)
				}
			}
			repo := t.TempDir()
			for _, pn := range []string{"python", "vala"} {
				write(filepath.Join(repo, "eclass", pn+".eclass"), "\n")
				dir := filepath.Join(db.broot, "dev-lang", pn+"-99")
				write(filepath.Join(dir, "EAPI"), "10\n")
				write(filepath.Join(dir, "SLOT"), "99\n")
			}
			ebfile := filepath.Join(repo, "cat/demo/demo-1.ebuild")
			write(ebfile, "EAPI="+api+"\ninherit python-any-r1 vala\n")
			write(filepath.Join(repo, "eclass/python-any-r1.eclass"), "\n")
			eb, err := ebuild.ParseEbuild(ebfile)
			if err != nil {
				t.Fatal(err)
			}
			flags, err := preflightHasVersionQueries(ebfile, eb, []portage.RepoEntry{{Name: "gentoo", Location: repo}}, "gentoo", db, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, query := range []string{"b\tdev-lang/python:99", "b\tdev-lang/vala:99"} {
				if _, found := flags[query]; found {
					t.Errorf("learned query %q from an unknown EAPI", query)
				}
			}
			write(ebfile, "EAPI="+api+"\n"+`
pkg_setup() {
	[[ $(best_version -r cat/pkg) == cat/pkg-1 ]] || die "root"
	[[ $(best_version -d cat/pkg) == cat/pkg-2 ]] || die "sysroot"
	[[ $(best_version -b cat/pkg) == cat/pkg-3 ]] || die "broot"
	[[ -z $(best_version cat/future) ]] || die "future"
	[[ $(best_version cat/legacy) == cat/legacy-1 ]] || die "legacy"
}
`)
			req := phaseproto.Request{Protocol: phaseproto.Version, ID: "query", Command: "run_phase", Phase: "pkg_setup", EAPI: api, Ebuild: ebfile, BestVersion: preflightBestVersions(db)}
			if events, err := phaseproto.RunBashWorkerWithOptions(t.Context(), req, phaseproto.WorkerOptions{}); err != nil {
				t.Fatalf("preflight: %v %v", events, err)
			}
		})
	}
}
