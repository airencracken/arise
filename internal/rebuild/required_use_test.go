package rebuild

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/phaseproto"
)

func TestPMSBuildRequiredUse(t *testing.T) {
	t.Parallel()
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			cfg.UseFlags = map[string]bool{"ssl": false}
			cfg.SelectedIUSE = "ssl"
			write := func(path, text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(cfg.RepoDir, "eclass", "constraints.eclass"), "IUSE=+ssl\nREQUIRED_USE=ssl\n")
			write(eb, "EAPI="+api+"\nSLOT=0\ninherit constraints\n"+`
S=$WORKDIR
pkg_pretend() { use ssl || die unexpected_pretend; }
pkg_nofetch() { use ssl || die unexpected_nofetch; }
pkg_setup() { use ssl || die unexpected_setup; }
src_install() { echo payload > "${ED}/proof" || die; }
`)
			const cpv = "app-misc/probe-1"
			cfg.BeginMutation = func(context.Context) (func() error, error) {
				t.Fatal("entered mutation with invalid flags")
				return nil, nil
			}
			for _, step := range []func(context.Context, string, *RebuildConfig) error{PreflightPackageContext, PackageNofetch, RebuildPackage} {
				err := step(t.Context(), cpv, &cfg)
				if err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") || !strings.Contains(err.Error(), "ssl") || strings.Contains(err.Error(), "unexpected_") {
					t.Errorf("missing pre-dispatch failure: %v", err)
				}
				var failure *PhaseError
				if errors.As(err, &failure) {
					detail := strings.Join(failure.UserDiagnostic().Details, " ")
					if !strings.Contains(detail, "ssl") {
						t.Errorf("missing flag in diagnostic: %q", detail)
					}
				}
			}
			if _, err := os.Stat(filepath.Join(cfg.VdbDir, cpv)); !os.IsNotExist(err) {
				t.Fatal("invalid selection left a record", err)
			}
			cfg.BeginMutation = nil
			cfg.UseFlags["ssl"] = true
			for _, step := range []func(context.Context, string, *RebuildConfig) error{PreflightPackageContext, PackageNofetch, RebuildPackage} {
				if err := step(t.Context(), cpv, &cfg); err != nil {
					t.Fatal(err)
				}
			}
			if data, err := os.ReadFile(filepath.Join(cfg.VdbDir, cpv, "REQUIRED_USE")); err != nil || strings.TrimSpace(string(data)) != "ssl" {
				t.Fatalf("installed REQUIRED_USE = %q: %v", data, err)
			}
			// A saved environment can disagree with the installed record.
			// Do not authorize hooks from either source in that case.
			dir := filepath.Join(cfg.VdbDir, cpv)
			if err := os.WriteFile(filepath.Join(dir, "REQUIRED_USE"), []byte("!ssl\n"), 0644); err != nil {
				t.Fatal(err)
			}
			life, err := OpenInstalledLifecycle(dir, &cfg)
			if life != nil {
				life.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") {
				t.Errorf("accepted inconsistent installed record: %v", err)
			}
		})
	}
}

func TestPMSReplacementRequiredUse(t *testing.T) {
	t.Parallel()
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, hook := range []string{"", "pkg_prerm", "pkg_postrm"} {
				cfg, eb := prefixFixture(t)
				write := func(path, text string) {
					t.Helper()
					if err := os.WriteFile(path, []byte(text), 0644); err != nil {
						t.Fatal(err)
					}
				}
				src := "EAPI=" + api + "\nSLOT=0\nIUSE=ssl\nS=$WORKDIR\nsrc_install() { echo \"$PVR\" > \"$ED/proof\" || die; }\n"
				body := ""
				if hook != "" {
					body = hook + "() { die unexpected_removal; }\n"
				}
				write(eb, src+body)
				if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
				write(filepath.Join(dir, "REQUIRED_USE"), "unknown\n")
				// The saved function list must take precedence over stale metadata.
				write(filepath.Join(dir, "DEFINED_PHASES"), "-\n")
				life, openErr := OpenRemovalLifecycle(dir, &cfg)
				if hook == "" {
					if openErr != nil {
						t.Fatal(openErr)
					}
					for _, phase := range []string{"pkg_prerm", "pkg_postrm"} {
						if err := life.Run(t.Context(), phase); err != nil {
							t.Fatal(err)
						}
					}
					if err := life.Run(t.Context(), "pkg_config"); err == nil {
						t.Error("authorized an unrelated hook without validation")
					}
				} else if openErr == nil || !strings.Contains(openErr.Error(), "REQUIRED_USE") {
					t.Errorf("standalone removal with %s: %v", hook, openErr)
				}
				if life != nil {
					if err := life.Close(); err != nil {
						t.Fatal(err)
					}
				}
				write(filepath.Join(filepath.Dir(eb), "probe-2.ebuild"), src)
				cfg.AllowLiveUpgrade = true
				err := RebuildPackage(t.Context(), "app-misc/probe-2", &cfg)
				if hook == "" {
					if err != nil {
						t.Errorf("no removal hooks: %v", err)
					}
				} else {
					if err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") || strings.Contains(err.Error(), "unexpected_removal") {
						t.Errorf("%s: %v", hook, err)
					}
					if _, err := os.Stat(filepath.Join(dir, "CONTENTS")); err != nil {
						t.Errorf("lost predecessor before %s: %v", hook, err)
					}
					if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc/probe-2")); !os.IsNotExist(err) {
						t.Errorf("published replacement: %v", err)
					}
				}
			}
		})
	}
}

// An older Arise installation saved the variables but no functions. Its
// stored ebuild has only a post-removal hook and empty DEFINED_PHASES.
func TestPMSLegacyPostrm(t *testing.T) {
	t.Parallel()
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			dir := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(path, text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for name, text := range map[string]string{"EAPI": api, "SLOT": "0", "repository": "test", "USE": "ssl", "IUSE": "ssl", "REQUIRED_USE": "unknown", "DEFINED_PHASES": "", "CONTENTS": ""} {
				write(filepath.Join(dir, name), text+"\n")
			}
			write(filepath.Join(dir, "probe-1.ebuild"), "EAPI="+api+"\n"+`SLOT=0
IUSE=ssl
REQUIRED_USE=ssl
pkg_postrm() {
	use ssl || die "missing recorded USE"
	echo "$PVR ${REPLACED_BY_VERSION-}" >> "$EROOT/cleanup" || die
}
`)
			state := filepath.Join(t.TempDir(), "legacy")
			write(state, "export EAPI="+api+"\n")
			if err := saveInstalledProtocolEnvironment(dir, phaseproto.Request{EnvironmentOverlay: state}); err != nil {
				t.Fatal(err)
			}
			if life, err := OpenRemovalLifecycle(dir, &cfg); err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") {
				if life != nil {
					life.Close()
				}
				t.Fatalf("legacy record with invalid constraint: %v", err)
			}
			write(filepath.Join(dir, "REQUIRED_USE"), "ssl\n")
			life, err := OpenRemovalLifecycle(dir, &cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			for _, phase := range []string{"pkg_prerm", "pkg_postrm"} {
				if err := life.Run(t.Context(), phase); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(filepath.Dir(eb), "probe-2.ebuild"), "EAPI="+api+"\nSLOT=0\nS=$WORKDIR\nsrc_install() { echo ok > \"$ED/proof\" || die; }\n")
			cfg.OnNotice = func(class, message string) {
				if class == "WARN" {
					t.Error(message)
				}
			}
			cfg.AllowLiveUpgrade = true
			// An old record can lack the saved function table, but a mounted
			// upgrade must still establish its installation offset.
			if err := RebuildPackage(t.Context(), "app-misc/probe-2", &cfg); err == nil || !strings.Contains(err.Error(), "EPREFIX") {
				t.Fatalf("missing predecessor offset: %v", err)
			}
			write(filepath.Join(dir, "EPREFIX"), filepath.Clean(cfg.EPrefix)+"\n")
			if err := RebuildPackage(t.Context(), "app-misc/probe-2", &cfg); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, "cleanup"))
			if err != nil || string(got) != "1 \n1 2\n" {
				t.Fatalf("standalone and replacement postrm: %q %v", got, err)
			}
		})
	}
}

// An old installed ebuild calls an eclass whose dependencies have since
// changed. Loading it must fail before any package in the batch is removed.
func TestLegacyRemovalRecipeDiscovery(t *testing.T) {
	t.Parallel()
	cfg, _ := prefixFixture(t)
	dir := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "test", "USE": "", "IUSE": "", "DEFINED_PHASES": "postrm", "CONTENTS": ""} {
		write(filepath.Join(dir, name), text+"\n")
	}
	state := filepath.Join(t.TempDir(), "legacy")
	write(state, "export EAPI=8\n")
	if err := saveInstalledProtocolEnvironment(dir, phaseproto.Request{EnvironmentOverlay: state}); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "probe-1.ebuild"), "EAPI=8\nSLOT=0\ninherit helper\n")
	helper := filepath.Join(cfg.RepoDir, "eclass/helper.eclass")
	for _, tc := range []struct{ name, source, want string }{
		{"broken", "die 'incompatible helper'\n", "incompatible helper"},
		{"missing", ":\n", "pkg_postrm"},
		{"valid", "helper_pkg_postrm() { die 'ran hook during discovery'; }\nEXPORT_FUNCTIONS pkg_postrm\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(helper, tc.source)
			err := PreflightRemovalRecipe(t.Context(), dir, &cfg)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}
