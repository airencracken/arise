package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func TestPMSBatchExecution(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, kind := range []string{"upgrade", "downgrade-prefix"} {
			t.Run(api+"/"+kind, func(t *testing.T) {
				t.Parallel()
				checkBatchExecution(t, api, kind)
			})
		}
	}
}

// Replace one slot while another matching slot remains installed. The client
// must see the same best provider during setup and at merge. The batch can
// finish only after the final post dependency succeeds on resume.
func checkBatchExecution(t *testing.T, api, kind string) {
	t.Helper()
	prefix, old, next, expr, best, want := "", "1", "3", "app-misc/lib:=", "3", "app-misc/lib:0/stable="
	if kind == "downgrade-prefix" {
		prefix, old, next, expr, best, want = "/opt/test prefix", "3", "1", ">=app-misc/lib-2:=", "2", ">=app-misc/lib-2:other/stable="
	}
	base := t.TempDir()
	root, repo := filepath.Join(base, "root"), filepath.Join(base, "repo")
	eroot := filepath.Join(root, prefix)
	cfg := rebuild.RebuildConfig{
		RepoDir: repo, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
		RootDir: root, BrootDir: filepath.Join(base, "host"), EPrefix: prefix, VdbDir: filepath.Join(eroot, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"),
		DistfilesDir: filepath.Join(base, "distfiles"), PhaseProtocol: true, PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
	}
	for _, dir := range []string{cfg.VdbDir, filepath.Join(cfg.BrootDir, "var/db/pkg"), cfg.WorkDirBase, cfg.DistfilesDir, cfg.PhaseLogDir, cfg.JournalDir, filepath.Join(repo, "eclass")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, version, slot, body string) {
		t.Helper()
		dir := filepath.Join(repo, "app-misc", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		text := "EAPI=" + api + "\nSLOT=" + slot + "\nKEYWORDS=amd64\n" + `
src_unpack() { mkdir -p "${S}" || die; }
src_install() { :; }
` + body
		if err := os.WriteFile(filepath.Join(dir, name+"-"+version+".ebuild"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{old, "2", next} {
		slot := "0"
		if version == "2" {
			slot = "other"
		}
		write("lib", version, slot+"/stable", "")
		if version != next {
			if err := rebuild.RebuildPackage(t.Context(), "app-misc/lib-"+version, &cfg); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("peer", "1", "0", "")
	write("client", "1", "0", fmt.Sprintf(`
DEPEND="%s"
RDEPEND="%s"
PDEPEND="app-misc/post"
pkg_setup() { [[ $(best_version -d app-misc/lib) == app-misc/lib-%s ]] || die "wrong build provider"; }
pkg_preinst() { [[ $(best_version -r app-misc/lib) == app-misc/lib-%s ]] || die "wrong merge provider"; }
`, expr, expr, best, best))
	write("post", "1", "0", `
DEPEND="app-misc/client app-misc/peer"
pkg_setup() {
	has_version -d app-misc/client || die "premature post dependency"
	[[ -f ${EROOT}/retry ]] || die "injected post dependency failure"
}
`)
	g := batchGraph(t, cfg.VdbDir)
	for _, name := range []string{"lib", "peer", "client", "post"} {
		version, sub := "1", "0"
		if name == "lib" {
			version, sub = next, "stable"
		}
		v := g.AddVersionFromRepository("app-misc/"+name, version, "0", sub, false, nil, "amd64", "test")
		v.EAPI, v.DependencyMetadataKnown, v.RepositoryPath = api, true, repo
		switch name {
		case "client":
			v.Depend, v.Rdepend, v.Pdepend = expr, expr, "app-misc/post"
		case "post":
			v.Depend = "app-misc/client app-misc/peer"
		}
	}
	targets := []string{"=app-misc/lib-" + next, "app-misc/client", "app-misc/peer"}
	result := batchPlan(t, g, targets, 4)
	cfg.AllowLiveUpgrade = true
	finished := 0
	run := executor.Config{Jobs: 2, Rebuild: cfg, ResumePath: filepath.Join(base, "resume"), WorldSelections: []string{"app-misc/client"},
		FinishTransaction: func() error {
			finished++
			_, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc/post-1/CONTENTS"))
			return err
		},
	}
	err := executor.Execute(t.Context(), result, run)
	if err == nil || !strings.Contains(err.Error(), "injected post dependency failure") || finished != 0 {
		t.Fatalf("post failure, finished %d: %v", finished, err)
	}
	for _, key := range []string{"DEPEND", "RDEPEND"} {
		raw, err := os.ReadFile(filepath.Join(cfg.VdbDir, "app-misc/client-1", key))
		if err != nil || strings.TrimSpace(string(raw)) != want {
			t.Fatalf("recorded %s %q, want %q: %v", key, raw, want, err)
		}
	}
	remaining, world, digest, err := resolve.LoadResumeSnapshot(run.ResumePath)
	if err != nil || len(remaining) != 1 || !strings.HasPrefix(remaining[0], "app-misc/post-1:") || strings.Join(world, " ") != "app-misc/client" {
		t.Fatalf("checkpoint %v world %v: %v", remaining, world, err)
	}
	if err := os.WriteFile(filepath.Join(eroot, "retry"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	g = batchGraph(t, cfg.VdbDir)
	post := g.AddVersionFromRepository("app-misc/post", "1", "0", "0", false, nil, "amd64", "test")
	post.EAPI, post.DependencyMetadataKnown, post.RepositoryPath, post.Depend = api, true, repo, "app-misc/client app-misc/peer"
	resumed := batchPlan(t, g, []string{"=" + remaining[0]}, 1)
	run.Resume, run.ResumeSHA256 = true, digest
	if err := executor.Execute(t.Context(), resumed, run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(run.ResumePath); !os.IsNotExist(err) || finished != 1 {
		t.Fatalf("finished %d, checkpoint: %v", finished, err)
	}
}

func batchGraph(t *testing.T, db string) *resolve.DepGraph {
	t.Helper()
	records, err := vdb.ScanResolverState(db)
	if err != nil {
		t.Fatal(err)
	}
	nodes := graph.ResolverNodes{}
	for _, p := range records {
		if nodes[p.CP()] == nil {
			nodes[p.CP()] = &graph.PkgNode{}
		}
		node := nodes[p.CP()]
		node.InstalledVersions = append(node.InstalledVersions, p)
	}
	return nodes.ToResolveGraph()
}

func batchPlan(t *testing.T, g *resolve.DepGraph, targets []string, count int) *resolve.ResolveResult {
	t.Helper()
	options := resolve.DefaultResolveConfig()
	options.Update = true
	result, err := resolve.Resolve(g, targets, options)
	if err != nil || !result.Verified || len(result.Install) != count {
		t.Fatalf("resolve %v: %v %+v", targets, err, result)
	}
	f, p, err := planadapter.Freeze(g, result, planadapter.Options{Targets: targets, DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
		t.Fatalf("replay %v: %+v", targets, check)
	}
	return result
}
