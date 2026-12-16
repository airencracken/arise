package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/merge"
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
			t.Parallel()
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
pkg_postinst() {
	if [[ -e $EROOT/inject ]]; then die "injected tool setup failure"; fi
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
			t.Run("postinst-failure", func(t *testing.T) {
				// Use the same plan in a second root. The tool's payload and
				// VDB commit, but its dependent must stay in the checkpoint.
				cfg.RootDir = t.TempDir()
				cfg.VdbDir = filepath.Join(cfg.RootDir, "var/db/pkg")
				if err := os.MkdirAll(cfg.VdbDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cfg.RootDir, "inject"), nil, 0644); err != nil {
					t.Fatal(err)
				}
				resume := filepath.Join(base, "failure.json")
				err := executor.Execute(t.Context(), result, executor.Config{Rebuild: cfg, Jobs: 2, ResumePath: resume})
				var committed *merge.PostCommitError
				if !errors.As(err, &committed) || !strings.Contains(err.Error(), "injected tool setup failure") {
					t.Fatalf("postinst outcome: %v", err)
				}
				for _, file := range []string{"usr/bin/phase-probe", "var/db/pkg/app-misc/tool-1/CONTENTS"} {
					if _, err := os.Stat(filepath.Join(cfg.RootDir, file)); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc/client-1")); !os.IsNotExist(err) {
					t.Fatalf("client executed: %v", err)
				}
				remaining, _, _, err := resolve.LoadResumeSnapshot(resume)
				if err != nil || len(remaining) != 1 || !strings.HasPrefix(remaining[0], "app-misc/client-1:") {
					t.Fatalf("pending %v: %v", remaining, err)
				}
			})
		})
	}
}
