package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/moveinst"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/testgpg"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSIdentityTransition(t *testing.T) {
	key := testgpg.New(t, "transition@example.invalid")
	for _, tc := range pmscheck.TransitionCases() {
		for _, mode := range []string{"source", "binary"} {
			t.Run(tc.EAPI+"/"+mode+"/"+tc.Name, func(t *testing.T) {
				t.Parallel()
				builder, example := prefixFixture(t)
				if tc.Name == "category" {
					builder.EPrefix = ""
					builder.VdbDir = filepath.Join(builder.RootDir, "var/db/pkg")
				}
				builder.Arch = "amd64"
				builder.UseFlags = map[string]bool{"selected": true, "other": false}
				builder.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64", "IUSE_IMPLICIT": "amd64"}}
				pf := filepath.Base(tc.CPV)
				eb := filepath.Join(filepath.Dir(example), pf+".ebuild")
				if err := os.WriteFile(eb, []byte(tc.Recipe), 0644); err != nil {
					t.Fatal(err)
				}
				if mode == "binary" {
					builder.BuildOnly, builder.BuildPackage = true, true
					builder.PackageDir = t.TempDir()
				}
				if err := RebuildPackage(t.Context(), "="+tc.CPV, &builder); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(eb); err != nil {
					t.Fatal(err)
				}
				cfg := &builder
				if mode == "binary" {
					cfg = signedLifecycleConfig(t, key)
					cfg.EPrefix = builder.EPrefix
					cfg.BrootDir = t.TempDir()
					cfg.VdbDir = filepath.Join(cfg.RootDir, cfg.EPrefix, "var/db/pkg")
					cfg.BinaryPackagePath = signBuiltPackage(t, key, &builder, pf)
					if err := InstallBinaryPackage(t.Context(), "="+tc.CPV, cfg); err != nil {
						t.Fatal(err)
					}
				}
				cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"USE": "other -selected", "IUSE_IMPLICIT": "different"}}
				cfg.UseFlags = map[string]bool{"other": true}
				applyIdentityTransition(t, cfg, tc)
				if use, err := os.ReadFile(filepath.Join(cfg.VdbDir, tc.Result, "USE")); err != nil || strings.TrimSpace(string(use)) != "amd64 selected" {
					t.Fatalf("moved USE %q: %v", use, err)
				}
				checkMovedHooks(t, cfg, tc)
			})
		}
	}
}

func applyIdentityTransition(t *testing.T, cfg *RebuildConfig, tc pmscheck.TransitionCase) {
	t.Helper()
	path := filepath.Join(cfg.RepoDir, "profiles/updates/1Q-2026")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(tc.Updates), 0644); err != nil {
		t.Fatal(err)
	}
	repos := []moveinst.Repository{{Root: cfg.RepoDir, Name: "test", Master: true}}
	report, err := moveinst.Check(cfg.VdbDir, repos)
	if err != nil || len(report.Actions) != 1 || report.Actions[0].ResultCPV != tc.Result {
		t.Fatalf("move plan %+v: %v", report, err)
	}
	if err := moveinst.Apply(report.Actions, moveinst.ApplyConfig{RootDir: cfg.RootDir, VDBRoot: cfg.VdbDir, JournalDir: cfg.JournalDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.VdbDir, tc.CPV)); !os.IsNotExist(err) {
		t.Fatalf("old VDB: %v", err)
	}
	if again, err := moveinst.Check(cfg.VdbDir, repos); err != nil || len(again.Actions) != 0 || len(again.Issues) != 0 {
		t.Fatalf("after move %+v: %v", again, err)
	}
}

func checkMovedHooks(t *testing.T, cfg *RebuildConfig, tc pmscheck.TransitionCase) {
	t.Helper()
	db := filepath.Join(cfg.VdbDir, tc.Result)
	life, err := OpenInstalledLifecycle(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer life.Close()
	for _, phase := range []string{"pkg_info", "pkg_config"} {
		if err := life.Run(t.Context(), phase); err != nil {
			t.Fatal(err)
		}
	}
	if err := merge.UnmergeWithConfig(t.Context(), merge.UnmergeConfig{
		RootDir: cfg.RootDir, EPrefix: cfg.EPrefix, VDBDir: cfg.VdbDir, PackagePath: db, JournalDir: cfg.JournalDir,
		BeforeRemoval: func() error { return life.Run(t.Context(), "pkg_prerm") },
		AfterRemoval:  func() error { return life.Run(t.Context(), "pkg_postrm") },
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(life.log.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"pkg_info", "pkg_config", "pkg_prerm", "pkg_postrm"} {
		if strings.Count(string(data), tc.Trace+" "+phase) != 1 {
			t.Fatalf("missing %s: %s", phase, data)
		}
	}
	for _, path := range []string{db, filepath.Join(cfg.RootDir, cfg.EPrefix, "usr/share/transition-file")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("survived unmerge: %s: %v", path, err)
		}
	}
}

func TestPMSArchitectureBinding(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg, _ := prefixFixture(t)
			cfg.Arch = "amd64"
			cfg.UseFlags = map[string]bool{"ssl": false}
			provider := filepath.Join(cfg.VdbDir, "dev-libs/example-1")
			if err := os.MkdirAll(provider, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(provider, "SLOT"), []byte("0/7"), 0644); err != nil {
				t.Fatal(err)
			}
			meta := map[string]string{"EAPI": api, "IUSE_EFFECTIVE": "amd64 ssl", "USE": "amd64",
				"RDEPEND": "amd64? ( dev-libs/example:= ) !amd64? ( dev-libs/absent:= )"}
			if err := expandBuiltSlotOperators(meta, &cfg); err != nil {
				t.Fatal(err)
			}
			if got := meta["RDEPEND"]; got != "amd64? ( dev-libs/example:0/7= ) !amd64? ( dev-libs/absent:= )" {
				t.Fatalf("RDEPEND %q", got)
			}
			if _, ok := cfg.UseFlags["amd64"]; ok {
				t.Fatal("mutated resolver input")
			}
			meta["RDEPEND"] = "amd64? ( dev-libs/absent:= )"
			if err := expandBuiltSlotOperators(meta, &cfg); err == nil || !strings.Contains(err.Error(), "dev-libs/absent") {
				t.Fatalf("missing provider: %v", err)
			}
		})
	}
}

func TestPMSArchitecturePolicy(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, condition := range []string{"amd64", "!amd64"} {
			mode := "restricted"
			if condition == "!amd64" {
				mode = "allowed"
			}
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				cfg, eb := prefixFixture(t)
				cfg.Arch = "amd64"
				cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64", "IUSE_IMPLICIT": "amd64", "FEATURES": "test"}}
				body := "EAPI=" + api + "\nSLOT=0\nS=$WORKDIR\nRESTRICT=\"" + condition + "? ( test )\"\nsrc_test() { use amd64 || die; }\nsrc_install() { :; }\n"
				if err := os.WriteFile(eb, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				calls := 0
				cfg.OnPhaseStart = func(phase string) {
					if phase == "src_test" {
						calls++
					}
				}
				if err := RebuildPackage(t.Context(), "=app-misc/probe-1", &cfg); err != nil {
					t.Fatal(err)
				}
				want := 0
				if mode == "allowed" {
					want = 1
				}
				if calls != want {
					t.Fatalf("src_test ran %d times, want %d", calls, want)
				}
			})
		}
	}
}
