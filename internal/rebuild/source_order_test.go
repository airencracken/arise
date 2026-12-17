package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSSourcePhaseOrder(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.PhaseOrderCases(api) {
			t.Run(api+"/"+tc.Name, func(t *testing.T) {
				t.Parallel()
				cfg, eb := prefixFixture(t)
				features := "-test"
				if tc.Tests {
					features = "test"
				}
				cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"FEATURES": features}}
				for i, version := range tc.Versions {
					path := filepath.Join(filepath.Dir(eb), "probe-"+version+".ebuild")
					if err := os.WriteFile(path, []byte(tc.Recipe), 0644); err != nil {
						t.Fatal(err)
					}
					// Each transaction gets fresh preflight and saved state.
					run := cfg
					run.AllowLiveReplacement = i > 0 && version == tc.Versions[i-1]
					run.AllowLiveUpgrade = i > 0 && !run.AllowLiveReplacement
					var starts []string
					run.OnPhaseStart = func(phase string) { starts = append(starts, phase) }
					cpv := "app-misc/probe-" + version
					if err := PreflightPackage(cpv, &run); err != nil {
						t.Fatal(err)
					}
					if err := RebuildPackage(t.Context(), cpv, &run); err != nil {
						t.Fatal(err)
					}
					if len(starts) < 2 || starts[0] != "pkg_pretend" || starts[1] != "pkg_setup" || strings.Count(strings.Join(starts, " "), "pkg_pretend") != 1 {
						t.Fatalf("%s: unexpected phase starts %v", cpv, starts)
					}
				}
				db := filepath.Join(cfg.VdbDir, "app-misc/probe-"+tc.Versions[len(tc.Versions)-1])
				life, err := OpenInstalledLifecycle(db, &cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer life.Close()
				if err := merge.UnmergeWithConfig(t.Context(), merge.UnmergeConfig{
					RootDir: cfg.RootDir, EPrefix: cfg.EPrefix, VDBDir: cfg.VdbDir, PackagePath: db, JournalDir: cfg.JournalDir,
					BeforeRemoval: func() error { return life.Run(t.Context(), "pkg_prerm") },
					AfterRemoval:  func() error { return life.Run(t.Context(), "pkg_postrm") },
				}); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, "pms-order"))
				if err != nil {
					t.Fatal(err)
				}
				if want := strings.Join(tc.Trace, "\n") + "\n"; string(got) != want {
					t.Fatalf("hook trace:\n%s\nwant:\n%s", got, want)
				}
			})
		}
	}
}
