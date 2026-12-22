package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

// Portage merges a runtime cycle in any EAPI. Install one through the real
// worker, then replace both members under the same policy.
func TestPortageStrictnessExecutesRuntimeCycle(t *testing.T) {
	base := t.TempDir()
	repo, root := filepath.Join(base, "repo"), filepath.Join(base, "root")
	for _, dir := range []string{"repo/eclass", "root/var/db/pkg", "work", "distfiles", "logs", "journals"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := rebuild.RebuildConfig{
		RepoDir: repo, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
		RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"),
		DistfilesDir: filepath.Join(base, "distfiles"), PhaseProtocol: true,
		PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
	}
	needs := map[string]string{"app-misc/left": "app-misc/right", "app-misc/right": "app-misc/left"}
	for _, version := range []string{"1", "2"} {
		// Use the actual saved phases so only hookless replacements can
		// bootstrap with the old runtime providers gone.
		installed, err := vdb.ScanResolverState(cfg.VdbDir)
		if err != nil || version == "2" && len(installed) != 2 {
			t.Fatalf("installed state: %v %v", installed, err)
		}
		nodes := graph.ResolverNodes{}
		for _, p := range installed {
			nodes[p.CP()] = &graph.PkgNode{InstalledVersions: []vdb.Package{p}}
		}
		g := nodes.ToResolveGraph()
		for cp, need := range needs {
			need = "=" + need + "-" + version
			v := g.AddVersionFromRepository(cp, version, "0", "0", false, nil, "amd64", "test")
			v.EAPI, v.DependencyMetadataKnown, v.RepositoryPath, v.Rdepend = "8", true, repo, need
			name := filepath.Base(cp)
			body := "EAPI=8\nSLOT=0\nKEYWORDS=amd64\nRDEPEND=\"" + need + "\"\n" +
				"src_unpack() { mkdir -p \"${S}\" || die; }\n" +
				"src_install() { echo ${PV} > " + name + " || die; insinto /usr/share; doins " + name + "; }\n"
			if err := os.MkdirAll(filepath.Join(repo, cp), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, cp, name+"-"+version+".ebuild"), []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
		targets := []string{"app-misc/left", "app-misc/right"}
		policy := resolve.DefaultResolveConfig()
		policy.Update = true
		if strict, err := resolve.Resolve(g, targets, policy); err != nil || strict.Verified {
			t.Fatalf("PMS rules accepted the cycle: %v", err)
		}
		policy.Strictness = resolve.StrictnessPortage
		result, err := resolve.Resolve(g, targets, policy)
		if err != nil || !result.Verified || len(result.Install) != 2 {
			t.Fatalf("version %s: %v %+v", version, err, result.Conflicts)
		}
		f, plan, err := planadapter.Freeze(g, result, planadapter.Options{Targets: targets, DomainsAliasToRoot: true, Strictness: policy.Strictness})
		if err != nil {
			t.Fatal(err)
		}
		if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
			t.Fatalf("independent validator: %+v", check.Violations)
		}
		if err := executor.Execute(t.Context(), result, executor.Config{Rebuild: cfg, Jobs: 2, ResumePath: filepath.Join(base, "resume.json")}); err != nil {
			t.Fatal(err)
		}
		for cp := range needs {
			name := filepath.Base(cp)
			if got, err := os.ReadFile(filepath.Join(root, "usr/share", name)); err != nil || string(got) != version+"\n" {
				t.Fatalf("%s: %q %v", name, got, err)
			}
			if entries, err := filepath.Glob(filepath.Join(cfg.VdbDir, cp+"-*")); err != nil || len(entries) != 1 {
				t.Fatalf("%s: stale database entries %v %v", cp, entries, err)
			}
		}
	}
}
