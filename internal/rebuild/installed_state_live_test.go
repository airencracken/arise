//go:build live_portage

package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/gentooling/pmscheck"
)

// TestExternalState runs the installed hooks after the external builder and
// its repository have gone away. The input is executable shell code.
func TestExternalState(t *testing.T) {
	dir := os.Getenv("ARISE_TEST_SAVED_SHELLS")
	if dir == "" {
		t.Skip("run scripts/compare_installed_state.py to build isolated fixtures")
	}
	if os.Geteuid() == 0 {
		t.Fatal("run external fixtures as an unprivileged user")
	}
	for _, tc := range pmscheck.InstalledStateCases() {
		for _, tool := range []string{"ebuild.saved", "pebuild.saved", "build-info.bz2"} {
			t.Run(tc.EAPI+"/"+tool, func(t *testing.T) {
				cfg, db, write := configFixture(t, tc.EAPI)
				root := filepath.Join(cfg.RootDir, cfg.EPrefix)
				if err := os.MkdirAll(filepath.Join(root, "var/tmp"), 0755); err != nil {
					t.Fatal(err)
				}
				cfg.PortageConfig = &portage.Config{MakeConf: tc.CurrentOnly}
				cfg.Repositories = []portage.RepoEntry{{Name: "remaining", Location: cfg.RepoDir}}
				write("probe-1.ebuild", []byte(tc.Recipe))
				write("DEFINED_PHASES", []byte("install postinst info config prerm postrm"))
				saved, err := os.ReadFile(filepath.Join(dir, tc.EAPI+"-"+tool))
				if err != nil {
					t.Fatal(err)
				}
				t.Run("move", func(t *testing.T) {
					checkExternalMove(t, tc, tool, saved)
				})
				if tool == "build-info.bz2" {
					write("environment.bz2", saved)
					saved = nil
				}
				life, err := openLifecycle(db, &cfg, false, saved)
				if err != nil {
					t.Fatal(err)
				}
				defer life.Close()
				if err := life.Run(t.Context(), "pkg_postinst"); err != nil {
					t.Fatal(err)
				}
				if err := saveInstalledProtocolEnvironment(db, life.request); err != nil {
					t.Fatal(err)
				}
				after, err := OpenInstalledLifecycle(db, &cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer after.Close()
				for _, phase := range []string{"pkg_info", "pkg_info", "pkg_config", "pkg_prerm", "pkg_postrm"} {
					if err := after.Run(t.Context(), phase); err != nil {
						t.Fatal(err)
					}
				}
				if data, err := os.ReadFile(after.log.Path()); err != nil || strings.Count(string(data), tc.Info) != 2 {
					t.Fatalf("info report %q: %v", data, err)
				}
				if data, err := os.ReadFile(filepath.Join(root, "var/tmp/state-trace")); err != nil || string(data) != tc.Trace {
					t.Fatalf("trace %q: %v", data, err)
				}
			})
		}
	}
}

// Run the first hook directly from the producer shell after the move,
// before Arise has had a chance to rewrite any stale identity variables.
func checkExternalMove(t *testing.T, tc pmscheck.InstalledStateCase, tool string, saved []byte) {
	t.Helper()
	cfg, _, write := configFixture(t, tc.EAPI)
	write("probe-1.ebuild", []byte(tc.Recipe))
	write("DEFINED_PHASES", []byte("install postinst info config prerm postrm"))
	if tool == "build-info.bz2" {
		write("environment.bz2", saved)
		saved = nil
	}
	move := pmscheck.TransitionCase{CPV: "app-misc/probe-1", Result: "app-test/new-probe-1",
		Updates: "move app-misc/probe app-test/new-probe\n"}
	applyIdentityTransition(t, &cfg, move)
	db := filepath.Join(cfg.VdbDir, move.Result)
	life, err := openLifecycle(db, &cfg, false, saved)
	if err != nil {
		t.Fatal(err)
	}
	defer life.Close()
	check := func(l *InstalledLifecycle, phase string) {
		t.Helper()
		if err := l.Run(t.Context(), phase); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(l.log.Path())
		if err != nil || strings.Count(string(data), "STATE_ID app-test/new-probe-1 new-probe new-probe-1 1 r0 1") != 1 {
			t.Fatalf("%s after move: %q: %v", phase, data, err)
		}
	}
	check(life, "pkg_postinst")
	if err := saveInstalledProtocolEnvironment(db, life.request); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenInstalledLifecycle(db, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	check(reopened, "pkg_info")
}
