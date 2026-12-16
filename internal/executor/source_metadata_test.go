package executor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func TestPMSFrozenDeclarations(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			repo, root := t.TempDir(), t.TempDir()
			base := rebuild.RebuildConfig{
				RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: t.TempDir(), PhaseLogDir: t.TempDir(), JournalDir: t.TempDir(),
				DistfilesDir: t.TempDir(), PhaseProtocol: true, Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
			}
			for _, dir := range []string{filepath.Join(repo, "eclass"), filepath.Join(repo, "app-misc/probe"), base.VdbDir} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			const cpv = "app-misc/probe-1"
			eb := filepath.Join(repo, "app-misc/probe/probe-1.ebuild")
			write := func(body string) {
				t.Helper()
				source := "EAPI=" + api + "\nSLOT=1/2\nS=$WORKDIR\nDESCRIPTION=probe\nKEYWORDS=amd64\nPROPERTIES=live\nIUSE='other +ssl'\n" + body
				if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
					t.Fatal(err)
				}
			}
			g := resolve.NewDepGraph()
			v := g.AddVersionFromRepository("app-misc/probe", "1", "1", "2", false, map[string]bool{"other": false, "ssl": true}, "amd64", "test")
			v.EAPI, v.Properties, v.IUse, v.RepositoryPath, v.DependencyMetadataKnown = api, "live", "+ssl other", repo, true
			cfg := resolve.DefaultResolveConfig()
			cfg.NoDeps = true
			plan, err := resolve.Resolve(g, []string{"=" + cpv}, cfg)
			if err != nil || len(plan.Install) != 1 {
				t.Fatalf("plan: %v %v", plan, err)
			}
			selected := actionRebuildConfig(base, plan.Install[0])
			if selected.SourceMetadataSHA256 == "" {
				t.Fatal("missing source fingerprint")
			}
			for _, name := range []string{"DEPEND", "RDEPEND", "BDEPEND", "PDEPEND", "SLOT", "RESTRICT", "PROPERTIES", "REQUIRED_USE", "LICENSE", "IUSE", "KEYWORDS", "SRC_URI", "IDEPEND"} {
				if api == "7" && name == "IDEPEND" {
					continue
				}
				t.Run(name, func(t *testing.T) {
					value := map[string]string{"SLOT": "1/3", "RESTRICT": "test", "PROPERTIES": "", "REQUIRED_USE": "ssl", "LICENSE": "MIT", "IUSE": "ssl", "KEYWORDS": "~amd64", "SRC_URI": "https://example.org/new"}[name]
					if strings.HasSuffix(name, "DEPEND") {
						value = "cat/new"
					}
					write(name + "='" + value + "'\npkg_pretend() { die unexpected_hook; }\n")
					local := selected
					err := rebuild.PreflightPackageContext(t.Context(), cpv, &local)
					if err == nil || !strings.Contains(err.Error(), "metadata differs") || strings.Contains(err.Error(), "unexpected_hook") {
						t.Fatalf("preflight %s: %v", name, err)
					}
					var failure *rebuild.PhaseError
					if !errors.As(err, &failure) || !strings.Contains(strings.Join(failure.UserDiagnostic().NextSteps, " "), "arise index") {
						t.Fatalf("no actionable metadata diagnostic: %v", err)
					}
				})
			}
			t.Run("build", func(t *testing.T) {
				write("RDEPEND=cat/other\npkg_setup() { die unexpected_hook; }\n")
				local := selected
				err := rebuild.RebuildPackage(t.Context(), cpv, &local)
				if err == nil || !strings.Contains(err.Error(), "metadata differs") || strings.Contains(err.Error(), "unexpected_hook") {
					t.Fatalf("build: %v", err)
				}
				if _, err := os.Stat(filepath.Join(base.VdbDir, cpv)); !os.IsNotExist(err) {
					t.Fatalf("stale plan installed: %v", err)
				}
			})
			t.Run("valid", func(t *testing.T) {
				write("src_install() { use ssl || die missing_ssl; echo installed > \"$ED/proof\" || die; }\n")
				local := selected
				if err := rebuild.PreflightPackageContext(t.Context(), cpv, &local); err != nil {
					t.Fatal(err)
				}
				if err := rebuild.RebuildPackage(t.Context(), cpv, &local); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(filepath.Join(root, "proof"))
				if err != nil || string(data) != "installed\n" {
					t.Fatalf("payload: %q, %v", data, err)
				}
			})
		})
	}
}

func TestPMSLicenseFiles(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			repo, master, root := t.TempDir(), t.TempDir(), t.TempDir()
			base := rebuild.RebuildConfig{
				RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: t.TempDir(), PhaseLogDir: t.TempDir(), JournalDir: t.TempDir(),
				DistfilesDir: t.TempDir(), PhaseProtocol: true, Repositories: []portage.RepoEntry{
					{Name: "test", Location: repo, Masters: []string{"base"}},
					{Name: "base", Location: master},
				},
			}
			const cpv = "app-misc/probe-1"
			const licenses = "|| ( MIT BSD ) other? ( ISC )"
			write := func(name, body string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			eb := filepath.Join(repo, "app-misc/probe/probe-1.ebuild")
			source := "EAPI=" + api + "\nSLOT=0\nS=$WORKDIR\nDESCRIPTION=probe\nKEYWORDS=amd64\nIUSE=other\nLICENSE='" + licenses + "'\n"
			write(eb, source+"pkg_pretend() { die unexpected_hook; }\n")
			write(filepath.Join(repo, "licenses/MIT"), "local terms")
			bsd, isc := filepath.Join(master, "licenses/BSD"), filepath.Join(master, "licenses/ISC")
			g := resolve.NewDepGraph()
			v := g.AddVersionFromRepository("app-misc/probe", "1", "0", "", false, map[string]bool{"other": false}, "amd64", "test")
			v.EAPI, v.License, v.IUse, v.RepositoryPath, v.DependencyMetadataKnown = api, licenses, "other", repo, true
			cfg := resolve.DefaultResolveConfig()
			cfg.NoDeps = true
			plan, err := resolve.Resolve(g, []string{"=" + cpv}, cfg)
			if err != nil || len(plan.Install) != 1 {
				t.Fatalf("plan: %v %v", plan, err)
			}
			selected := actionRebuildConfig(base, plan.Install[0])
			check := func(t *testing.T, name string, build bool) {
				t.Helper()
				local := selected
				var err error
				if build {
					err = rebuild.RebuildPackage(t.Context(), cpv, &local)
				} else {
					err = rebuild.PreflightPackageContext(t.Context(), cpv, &local)
				}
				var failure *rebuild.PhaseError
				if !errors.As(err, &failure) || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "unexpected_hook") || !strings.Contains(strings.Join(failure.UserDiagnostic().NextSteps, " "), "--license-path") {
					t.Fatalf("expected license error before hook for %s: %v", name, err)
				}
			}
			t.Run("alternative", func(t *testing.T) { check(t, "BSD", false) })
			write(bsd, "<p>terms</p>")
			t.Run("inactive", func(t *testing.T) { check(t, "ISC", false) })
			write(isc, "terms")
			write(eb, source+"pkg_setup() { die unexpected_hook; }\n")
			t.Run("inherited", func(t *testing.T) {
				local := selected
				if err := rebuild.PreflightPackageContext(t.Context(), cpv, &local); err != nil {
					t.Fatal(err)
				}
			})
			t.Run("changed", func(t *testing.T) {
				write(filepath.Join(repo, "licenses/ISC"), "")
				check(t, "ISC", true)
				if _, err := os.Stat(filepath.Join(base.VdbDir, cpv)); !os.IsNotExist(err) {
					t.Fatalf("stale plan installed: %v", err)
				}
			})
		})
	}
}
