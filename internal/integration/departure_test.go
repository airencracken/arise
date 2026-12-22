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

func TestPMSRemovalExecution(t *testing.T)     { checkRemovalExecution(t, resolve.StrictnessPMS) }
func TestRelaxedRemovalExecution(t *testing.T) { checkRemovalExecution(t, resolve.StrictnessPortage) }

func checkRemovalExecution(t *testing.T, mode resolve.Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		for _, label := range []string{"native", "prefix", "blocker", "joint", "early", "switch", "switch-prefix", "reverse-block"} {
			t.Run(api+"/"+label, func(t *testing.T) {
				t.Parallel()
				checkRemovalUpgrade(t, api, label, mode)
			})
		}
	}
}

func checkRemovalUpgrade(t *testing.T, api, label string, mode resolve.Strictness) {
	t.Helper()
	prefix := ""
	switching := label == "switch" || label == "switch-prefix"
	if label == "prefix" || label == "early" || label == "switch-prefix" {
		prefix = "/opt/test prefix"
	}
	joint := label == "joint" || label == "early"
	blocker := label == "blocker" || label == "reverse-block"
	base := t.TempDir()
	root, repo := filepath.Join(base, "root"), filepath.Join(base, "repo")
	eroot := filepath.Join(root, prefix)
	cfg := rebuild.RebuildConfig{
		RepoDir: repo, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
		RootDir: root, BrootDir: filepath.Join(base, "host"), EPrefix: prefix, VdbDir: filepath.Join(eroot, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"),
		DistfilesDir: filepath.Join(base, "distfiles"), PhaseProtocol: true,
		PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
	}
	for _, dir := range []string{cfg.VdbDir, filepath.Join(cfg.BrootDir, "var/db/pkg"), cfg.WorkDirBase, cfg.DistfilesDir, cfg.PhaseLogDir, cfg.JournalDir, filepath.Join(repo, "eclass")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"lib", "zclient"} {
		cp := "app-misc/" + name
		if err := os.MkdirAll(filepath.Join(repo, cp), 0755); err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"1", "2"} {
			body := "EAPI=" + api + `
SLOT=0
KEYWORDS=amd64
src_unpack() { mkdir -p "${S}" || die; }
src_install() { :; }
`
			if name == "zclient" && switching && ver == "2" {
				body += `DEPEND="=app-misc/lib-2"
pkg_setup() { has_version -r =app-misc/lib-2 || die "new library needed to build"; }
`
			}
			if name == "zclient" && switching && ver == "1" {
				body += `
RDEPEND="|| ( =app-misc/lib-1 =app-misc/lib-2 )"
check_switched() {
	has_version -r =app-misc/lib-1 && die "old library still installed"
	has_version -r =app-misc/lib-2 || die "missing replacement"
	echo "$1" >> "$EROOT/observed" || die
}
pkg_prerm() { check_switched prerm; }
pkg_postrm() { check_switched postrm; }
`
			} else if name == "zclient" && label == "reverse-block" && ver == "1" {
				body += `
RDEPEND="!!=app-misc/lib-2"
check_absent() {
	has_version -r =app-misc/lib-2 && die "blocked library arrived too early"
	echo "$1" >> "$EROOT/observed" || die
}
pkg_prerm() { check_absent prerm; }
pkg_postrm() { check_absent postrm; }
`
			} else if name == "zclient" && ver == "1" {
				body += `
RDEPEND="=app-misc/lib-1"
pkg_prerm() {
	has_version -r =app-misc/lib-1 || die "lost provider before prerm"
	echo prerm >> "$EROOT/observed" || die
}
pkg_postrm() {
	has_version -r =app-misc/lib-1 || die "lost provider before postrm"
	echo postrm >> "$EROOT/observed" || die
}
`
			}
			if err := os.WriteFile(filepath.Join(repo, cp, name+"-"+ver+".ebuild"), []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if err := rebuild.RebuildPackage(t.Context(), cp+"-1", &cfg); err != nil {
			t.Fatal(err)
		}
	}
	old, err := vdb.ScanResolverState(cfg.VdbDir)
	if err != nil || len(old) != 2 {
		t.Fatalf("old inventory: %v %v", old, err)
	}
	nodes := graph.ResolverNodes{}
	for _, p := range old {
		nodes[p.CP()] = &graph.PkgNode{InstalledVersions: []vdb.Package{p}}
	}
	g := nodes.ToResolveGraph()
	targets := []string{"app-misc/lib", "app-misc/zclient"}
	first := "app-misc/zclient"
	if switching {
		first = "app-misc/lib"
	}
	if blocker {
		first = "app-misc/lib"
		targets[1] = "app-misc/trigger"
		dir := filepath.Join(repo, targets[1])
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		body := "EAPI=" + api + `
SLOT=0
KEYWORDS=amd64
RDEPEND="=app-misc/lib-2 !app-misc/zclient"
src_unpack() { mkdir -p "${S}" || die; }
src_install() { :; }
pkg_preinst() {
	has_version -r =app-misc/lib-2 || die "new provider is not installed"
	has_version -r app-misc/zclient && die "blocked client is still installed"
	echo preinst >> "$EROOT/observed" || die
}
`
		if err := os.WriteFile(filepath.Join(dir, "trigger-2.ebuild"), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if joint {
		first = "app-misc/trigger"
		targets = []string{first}
		dir := filepath.Join(repo, first)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		deps := `RDEPEND="!app-misc/lib !app-misc/zclient"`
		phase := "pkg_preinst"
		if label == "early" {
			deps = `DEPEND="!!app-misc/lib"
RDEPEND="!app-misc/zclient"`
			phase = "pkg_setup"
		}
		body := "EAPI=" + api + "\nSLOT=0\nKEYWORDS=amd64\n" + deps + "\n" + phase + `() {
	has_version -r app-misc/lib && die "provider still installed"
	has_version -r app-misc/zclient && die "client still installed"
	echo trigger >> "$EROOT/observed" || die
}
src_unpack() { mkdir -p "${S}" || die; }
src_install() { :; }
`
		if err := os.WriteFile(filepath.Join(dir, "trigger-2.ebuild"), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, cp := range targets {
		v := g.AddVersionFromRepository(cp, "2", "0", "0", false, nil, "amd64", "test")
		v.EAPI, v.DependencyMetadataKnown, v.RepositoryPath = api, true, repo
		if switching && cp == "app-misc/zclient" {
			v.Depend = "=app-misc/lib-2"
		} else if joint {
			v.Rdepend = "!app-misc/lib !app-misc/zclient"
			if label == "early" {
				v.Depend, v.Rdepend = "!!app-misc/lib", "!app-misc/zclient"
			}
		} else if cp == "app-misc/trigger" {
			v.Rdepend = "=app-misc/lib-2 !app-misc/zclient"
		}
	}
	options := resolve.DefaultResolveConfig()
	options.Update = true
	options.Strictness = mode
	result, err := resolve.Resolve(g, targets, options)
	if err != nil || !result.Verified || len(result.Install) != len(targets) || result.Install[0].Atom.CP() != first {
		t.Fatalf("resolution: %v %+v", err, result)
	}
	f, plan, err := planadapter.Freeze(g, result, planadapter.Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
		t.Fatalf("frozen: %+v", check)
	}
	expected := "prerm\npostrm\n"
	if joint {
		expected += "trigger\n"
		if len(plan.Actions) != 3 || plan.Actions[1].Package.CPV != "app-misc/zclient-1" {
			t.Fatalf("unmerge order: %+v", plan.Actions)
		}
		plan.Actions[1], plan.Actions[2] = plan.Actions[2], plan.Actions[1]
	} else if blocker {
		expected += "preinst\n"
		if len(plan.Actions) != 3 || plan.Actions[2].Kind != planvalidate.ActionRemove {
			t.Fatalf("expected one unmerge: %+v", plan.Actions)
		}
		plan.Actions[2].RemovalBefore = []string{"app-misc/trigger"}
	} else {
		plan.Actions[1].Prerequisites = nil
	}
	f.Installed = planadapter.InstalledState(old)
	if check := planvalidate.ValidatePlanImpact(f, plan); check.Valid != (mode == resolve.StrictnessPortage && !switching) {
		t.Fatalf("unprotected plan: %+v", check)
	}
	cfg.AllowLiveUpgrade = true
	if err := executor.Execute(t.Context(), result, executor.Config{Rebuild: cfg, Jobs: 2, ResumePath: filepath.Join(base, "resume.json")}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(eroot, "observed")); err != nil || string(got) != expected {
		t.Fatalf("removal phases: %q %v", got, err)
	}
	now, err := vdb.ScanResolverState(cfg.VdbDir)
	if err != nil || len(now) != len(targets) || now[0].Version != "2" || len(targets) == 2 && now[1].Version != "2" || joint && now[0].CP() != first {
		t.Fatalf("final inventory: %+v %v", now, err)
	}
}
