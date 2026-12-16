package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

// RDEPEND takes precedence over a conflicting PDEPEND preference. Exercise
// the real worker and its ROOT query in both merge phases.
func TestPMSPhaseExecution(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			base := t.TempDir()
			repo := filepath.Join(base, "repo")
			root := filepath.Join(base, "root")
			for _, dir := range []string{"repo/eclass", "root/var/db/pkg", "work", "distfiles", "logs", "journals"} {
				if err := os.MkdirAll(filepath.Join(base, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			g := resolve.NewDepGraph()
			for _, name := range []string{"client", "tool"} {
				cp := "app-misc/" + name
				v := g.AddVersionFromRepository(cp, "1", "0", "0", false, nil, "amd64", "test")
				v.EAPI, v.DependencyMetadataKnown, v.RepositoryPath = api, true, repo
				body := "EAPI=" + api + "\n" + `
SLOT=0
KEYWORDS=amd64
src_unpack() { mkdir -p "${S}" || die; }

`
				if name == "client" {
					v.Rdepend, v.Pdepend = "app-misc/tool", "app-misc/tool"
					body += `
RDEPEND="app-misc/tool"
PDEPEND="app-misc/tool"
src_install() { :; }
check_tool() {
	has_version -r app-misc/tool || die "missing at $EBUILD_PHASE"
	[[ $( "${EROOT}/usr/bin/phase-probe" "$EBUILD_PHASE" ) == "tool-$EBUILD_PHASE" ]] || die "unusable tool at $EBUILD_PHASE"
}
pkg_preinst() { check_tool; }
pkg_postinst() { check_tool; }
`
				} else {
					body += `
src_install() {
	printf '%s\n' '#!/bin/sh' 'echo "tool-$1"' > phase-probe || die
	dobin phase-probe
}
`
				}
				if err := os.MkdirAll(filepath.Join(repo, cp), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(repo, cp, name+"-1.ebuild"), []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			targets := []string{"app-misc/client"}
			result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
			if err != nil || !result.Verified || len(result.Install) != 2 {
				t.Fatalf("resolve: %v %+v", err, result)
			}
			f, plan, err := planadapter.Freeze(g, result, planadapter.Options{Targets: targets, DomainsAliasToRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
				t.Fatalf("frozen plan: %+v", check)
			}
			plan.Actions[1].Prerequisites = nil
			check := planvalidate.ValidatePlanImpact(f, plan)
			found := false
			for _, v := range check.Violations {
				if v.Kind == "phase-order" {
					found = true
				}
			}
			if check.Valid || !found {
				t.Fatalf("lost barrier: %+v", check)
			}
			cfg := rebuild.RebuildConfig{
				RepoDir: repo, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
				RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"),
				DistfilesDir: filepath.Join(base, "distfiles"), PhaseProtocol: true,
				PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
			}
			if err := executor.Execute(context.Background(), result, executor.Config{Rebuild: cfg, Jobs: 2, ResumePath: filepath.Join(base, "resume.json")}); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"tool", "client"} {
				if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc", name+"-1", "CONTENTS")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
