package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/testgpg"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSInstalledState(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "state@example.invalid")
	for _, tc := range pmscheck.InstalledStateCases() {
		for _, mode := range []string{"source", "binary"} {
			t.Run(tc.EAPI+"/"+mode, func(t *testing.T) {
				t.Parallel()
				builder, eb := prefixFixture(t)
				cfg := &builder
				if mode == "binary" {
					builder.BuildOnly, builder.BuildPackage = true, true
					cfg = signedLifecycleConfig(t, key)
					cfg.EPrefix = builder.EPrefix
					cfg.BrootDir = t.TempDir()
					cfg.VdbDir = filepath.Join(cfg.RootDir, cfg.EPrefix, "var/db/pkg")
				}
				install := func(pf, recipe string) {
					t.Helper()
					if err := os.WriteFile(filepath.Join(filepath.Dir(eb), pf+".ebuild"), []byte(recipe), 0644); err != nil {
						t.Fatal(err)
					}
					target := "=app-misc/" + pf
					builder.PackageDir = t.TempDir()
					if err := PreflightPackageContext(t.Context(), target, &builder); err != nil {
						t.Fatal(err)
					}
					if err := RebuildPackage(t.Context(), target, &builder); err != nil {
						t.Fatal(err)
					}
					if mode == "binary" {
						cfg.BinaryPackagePath = signBuiltPackage(t, key, &builder, pf)
						if err := InstallBinaryPackage(t.Context(), target, cfg); err != nil {
							t.Fatal(err)
						}
					}
				}
				root := filepath.Join(cfg.RootDir, cfg.EPrefix)
				if err := os.MkdirAll(filepath.Join(root, "var/tmp"), 0755); err != nil {
					t.Fatal(err)
				}
				eclass := filepath.Join(builder.RepoDir, "eclass/savedstate.eclass")
				if err := os.WriteFile(eclass, []byte(tc.Eclass), 0644); err != nil {
					t.Fatal(err)
				}
				install("probe-1", tc.Recipe)
				for _, path := range []string{eb, eclass} {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				cfg.PortageConfig = &portage.Config{MakeConf: tc.CurrentOnly}
				life, err := OpenInstalledLifecycle(filepath.Join(cfg.VdbDir, "app-misc/probe-1"), cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer life.Close()
				for _, phase := range []string{"pkg_info", "pkg_info", "pkg_config"} {
					if err := life.Run(t.Context(), phase); err != nil {
						t.Fatal(err)
					}
				}
				if data, err := os.ReadFile(life.log.Path()); err != nil || strings.Count(string(data), tc.Info) != 2 {
					t.Fatalf("expected two info reports, got %q: %v", data, err)
				}
				cfg.AllowLiveUpgrade = true
				// Positive control. A fresh build really does see the new setting.
				builder.PortageConfig = cfg.PortageConfig
				install("probe-2", tc.Replacement+`
src_compile() {
	[[ $BUILD_STATE_FRESH == today ]] || die "missing current configuration"
}
`)
				for path, want := range map[string]string{"var/tmp/state-trace": tc.Trace, "usr/share/payload": "2\n"} {
					if data, err := os.ReadFile(filepath.Join(root, path)); err != nil || string(data) != want {
						t.Fatalf("%s got %q, want %q: %v", path, data, want, err)
					}
				}
			})
		}
	}
}

func TestPMSInstalledOverlay(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, db, write := configFixture(t, api)
			write("DEFINED_PHASES", []byte("info config prerm postrm"))
			state := "EAPI=" + api + `
cookie=built
pkg_info ()
{
	[[ $cookie == built ]] || die "info inherited $cookie"
	cookie=info
}
pkg_config ()
{
	[[ $cookie == built ]] || die "config inherited $cookie"
	cookie=config
}
pkg_prerm ()
{
	[[ $cookie == built ]] || die "prerm inherited $cookie"
	cookie=departing
}
pkg_postrm ()
{
	[[ $cookie == departing ]] || die "lost removal state"
}
`
			life, err := openLifecycle(db, &cfg, false, []byte(state))
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			for _, phase := range []string{"pkg_prerm", "pkg_info", "pkg_config", "pkg_postrm"} {
				if err := life.Run(t.Context(), phase); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestPMSInstalledDetached(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, db, write := configFixture(t, api)
			write("DEFINED_PHASES", nil)
			write("probe-1.ebuild", []byte("EAPI="+api+"\nSLOT=0\ninherit vanished\n"))
			cfg.Repositories = []portage.RepoEntry{{Name: "remaining", Location: cfg.RepoDir}}
			cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"BUILD_STATE_FRESH": "today", "FEATURES": "nostrip"}}
			state := "EAPI=" + api + `
pkg_info ()
{
	[[ ! -v BUILD_STATE_FRESH && $FEATURES == nostrip ]] || die "bad runtime policy"
	has_version -r app-misc/probe || die "lost installed query"
	echo detached
}
`
			var ran []string
			cfg.OnPhaseStart = func(phase string) { ran = append(ran, phase) }
			life, err := openLifecycle(db, &cfg, false, []byte(state))
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			for _, phase := range []string{"pkg_info", "pkg_config"} {
				if err := life.Run(t.Context(), phase); err != nil {
					t.Fatal(err)
				}
			}
			if strings.Join(ran, " ") != "pkg_info" {
				t.Fatalf("ran %v", ran)
			}
		})
	}
}

func TestInstalledMixedLegacyState(t *testing.T) {
	cfg, db, write := configFixture(t, "8")
	write("DEFINED_PHASES", []byte("config info"))
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"BUILD_STATE_FRESH": "today"}}
	write("probe-1.ebuild", []byte("EAPI=8\nSLOT=0\ninherit fallback\npkg_config() { fallback_config; }\n"))
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "eclass/fallback.eclass"), []byte("fallback_config() { echo configured; }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	state := []byte(`EAPI=8
pkg_info ()
{
	[[ ! -v BUILD_STATE_FRESH ]] || die "configuration leaked into saved hook"
	echo saved
}
`)
	for _, detached := range []bool{false, true} {
		if detached {
			cfg.Repositories = []portage.RepoEntry{{Name: "remaining", Location: cfg.RepoDir}}
		}
		life, err := openLifecycle(db, &cfg, false, state)
		if err != nil {
			t.Fatal(err)
		}
		defer life.Close()
		if err := life.Run(t.Context(), "pkg_info"); err != nil {
			t.Fatal(err)
		}
		err = life.Run(t.Context(), "pkg_config")
		if detached {
			if err == nil || !strings.Contains(err.Error(), "repository test") {
				t.Fatalf("missing recipe repository: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(life.log.Path())
		if err != nil || !strings.Contains(string(data), "saved") || strings.Contains(string(data), "configured") == detached {
			t.Fatalf("hook log %q: %v", data, err)
		}
	}

	// An unavailable recipe for either removal phase must fail preflight.
	write("DEFINED_PHASES", []byte("info postrm"))
	life, err := openLifecycle(db, &cfg, true, state)
	if err == nil {
		life.Close()
		t.Fatal("removal with inaccessible stored recipe accepted")
	}
	if !strings.Contains(err.Error(), "repository test") {
		t.Fatal(err)
	}
}
