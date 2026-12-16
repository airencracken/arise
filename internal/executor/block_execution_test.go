package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/resolve"
)

// Exercise both mutation boundaries against a real VDB and payload. A
// failed preinst must leave the old package usable and the strong requester
// unstarted even with multiple workers.
func TestPMSBlockExecution(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"weak", "strong", "failed-upgrade", "upgrade"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				g, cfg, old := installedBlockerFixture(t, api)
				repo := cfg.Rebuild.Repositories[0].Location
				cfg.Jobs = 4
				parent := g.AddVersionFromRepository("cat/app", "1", "0", "0", false, nil, "amd64", "test")
				parent.EAPI, parent.DependencyMetadataKnown = api, true
				parent.Depend = "!!<perl-core/Test-Harness-3.520.0"
				write := func(rel, body string) {
					t.Helper()
					path := filepath.Join(repo, rel)
					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("EAPI="+api+"\nSLOT=0\nS=$WORKDIR\n"+body), 0644); err != nil {
						t.Fatal(err)
					}
				}
				want := "prerm\npostrm\nsetup\npreinst\npostinst\n"
				wantPayload := "new\n"
				present := "no"
				cfgResolve := resolve.DefaultResolveConfig()
				switch mode {
				case "weak":
					parent.Depend = "!<perl-core/Test-Harness-3.520.0"
					present = "yes"
					want = "setup\nprerm\npostrm\npreinst\npostinst\n"
				case "failed-upgrade", "upgrade":
					cfgResolve.Update = true
					parent.Depend = "|| ( !!<perl-core/Test-Harness-3.520.0 cat/missing )"
					for _, pair := range [][2]string{{"3.520.0", "0"}, {"4", "1"}} {
						lib := g.AddVersionFromRepository("perl-core/Test-Harness", pair[0], pair[1], pair[1], false, nil, "amd64", "test")
						lib.EAPI, lib.DependencyMetadataKnown = api, true
					}
					preinst := ":"
					want = "upgrade\nprerm\npostrm\ncommitted\nsetup\npreinst\npostinst\n"
					if mode == "failed-upgrade" {
						preinst = "die 'injected upgrade failure'"
						want = "upgrade\n"
						wantPayload = "old\n"
					}
					write("perl-core/Test-Harness/Test-Harness-3.520.0.ebuild", `
src_install() { dodir /usr/share/lib; }
pkg_preinst() { echo upgrade >> "$ROOT/hooks" || die; `+preinst+`; }
pkg_postinst() { echo committed >> "$ROOT/hooks" || die; }
`)
				}
				write("cat/app/app-1.ebuild", "DEPEND=\""+parent.Depend+"\"\n"+`
check_old() {
	local present=no
	[[ ! -d $ROOT/var/db/pkg/perl-core/Test-Harness-3.500.0 ]] || present=yes
	[[ $present == "$1" ]] || die "unexpected old package $present"
}
pkg_setup() { echo setup >> "$ROOT/hooks" || die; check_old `+present+`; }
src_install() {
	check_old `+present+`
	echo new > "$T/current" || die
	insinto /usr/share/harness
	doins "$T/current"
}
pkg_preinst() { check_old no; echo preinst >> "$ROOT/hooks" || die; }
pkg_postinst() { echo postinst >> "$ROOT/hooks" || die; }
`)
				plan, err := resolve.Resolve(g, []string{"cat/app"}, cfgResolve)
				if err != nil || !plan.Verified {
					t.Fatalf("resolve: %v %+v", err, plan)
				}
				for i := range plan.Install {
					plan.Install[i].RepositoryPath = repo
				}
				err = Execute(t.Context(), plan, cfg)
				failed := mode == "failed-upgrade"
				if failed {
					if err == nil || !strings.Contains(err.Error(), "injected upgrade failure") {
						t.Fatalf("wrong error: %v", err)
					}
					if pending, err := resolve.LoadResume(cfg.ResumePath); err != nil || len(pending) != 2 {
						t.Fatalf("pending %v: %v", pending, err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				for path, expected := range map[string]string{"hooks": want, "usr/share/harness/current": wantPayload} {
					data, err := os.ReadFile(filepath.Join(cfg.Rebuild.RootDir, path))
					if err != nil || string(data) != expected {
						t.Errorf("%s = %q, want %q (%v)", path, data, expected, err)
					}
				}
				for path, exists := range map[string]bool{old: failed, filepath.Join(cfg.Rebuild.VdbDir, "cat/app-1"): !failed, filepath.Join(cfg.Rebuild.VdbDir, "perl-core/Test-Harness-3.520.0"): mode == "upgrade"} {
					_, err := os.Stat(path)
					if exists && err != nil || !exists && !os.IsNotExist(err) {
						t.Errorf("%s: expected present=%v, got %v", path, exists, err)
					}
				}
			})
		}
	}
}
