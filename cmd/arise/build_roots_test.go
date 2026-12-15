package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

// A tool installed on a mounted target cannot satisfy a host requirement.
// Conversely, a valid host tool need not exist on the target.
func TestPMSBuildRootAudit(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			g := resolve.NewDepGraph()
			tool := g.AddVersionFromRepository("dev-build/tool", "1", "0", "0", true, nil, "", "test")
			tool.InstalledEAPI, tool.InstalledDepsKnown = eapi, true
			app := g.AddVersionFromRepository("app-test/client", "1", "0", "0", false, nil, "amd64", "test")
			app.Available, app.DependencyMetadataKnown, app.EAPI = true, true, eapi
			selected, err := atom.Parse("app-test/client-1")
			if err != nil {
				t.Fatal(err)
			}
			result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{
				{Atom: selected, Action: "install", Slot: "0", Subslot: "0", Repository: "test"},
			}}
			host := resolve.NewDepGraph()
			other := host.AddVersionFromRepository("dev-build/tool", "2", "0", "0", true, nil, "", "test")
			other.InstalledEAPI, other.InstalledDepsKnown = eapi, true
			cfg := resolve.ResolveConfig{InstalledByDomain: map[resolve.DependencyDomain]*resolve.DepGraph{resolve.DomainBROOT: host}}
			for _, version := range []string{"1", "2"} {
				app.Bdepend = "=dev-build/tool-" + version
				if eapi != "7" {
					app.Idepend = app.Bdepend
				}
				app.Depend = "=dev-build/tool-1"
				audit, err := prepareIndependentPlanAudit(g, result, []string{"app-test/client"}, cfg)
				if err != nil {
					t.Fatal(err)
				}
				outcome := audit.validate()
				if outcome.Valid != (version == "2") {
					t.Errorf("host tool %s valid=%t violations=%v", version, outcome.Valid, outcome.Violations)
				}
			}
		})
	}
}

func splitTestRoots(t *testing.T) *rebuild.RebuildConfig {
	base := t.TempDir()
	return &rebuild.RebuildConfig{RootDir: filepath.Join(base, "root"), EPrefix: "/prefix", BrootDir: filepath.Join(base, "host"), SysrootDir: filepath.Join(base, "sdk"), VdbDir: filepath.Join(base, "root/prefix/var/db/pkg")}
}

func installBuildRecord(t *testing.T, root, cpv, runtime string) {
	t.Helper()
	dir := filepath.Join(root, "var/db/pkg", cpv)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"SLOT": "0", "EAPI": "9", "repository": "test", "CONTENTS": "", "RDEPEND": runtime} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPMSBuildRootPlanning(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			roots := splitTestRoots(t)
			installBuildRecord(t, roots.BrootDir, "dev-build/tool-2", "dev-libs/hostlib")
			installBuildRecord(t, roots.BrootDir, "dev-libs/hostlib-1", "")
			installBuildRecord(t, roots.SysrootDir, "dev-libs/library-8", "")
			installBuildRecord(t, filepath.Join(roots.SysrootDir, "prefix"), "dev-libs/library-7", "")
			g := resolve.NewDepGraph()
			app := g.AddVersionFromRepository("app-test/client", "1", "0", "0", false, nil, "amd64", "test")
			app.Available, app.DependencyMetadataKnown, app.EAPI = true, true, eapi
			app.Bdepend = "=dev-build/tool-2"
			app.Depend = "=dev-libs/library-8"
			if eapi == "7" {
				app.Depend = "=dev-libs/library-7"
			} else {
				app.Idepend = "|| ( dev-build/missing dev-build/tool )"
			}
			cfg := resolve.DefaultResolveConfig()
			check, err := prepareBuildDatabases(roots, &cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := check(); err != nil {
				t.Fatal(err)
			}
			targets := []string{"app-test/client"}
			result, err := resolve.Resolve(g, targets, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Verified || len(result.Install) != 1 || result.Install[0].Atom.CP() != targets[0] {
				t.Fatalf("unexpected plan: %+v", result)
			}
			audit, err := prepareIndependentPlanAudit(g, result, targets, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if outcome := audit.validate(); !outcome.Valid {
				t.Fatal(outcome.Violations)
			}
			data, err := json.Marshal(audit.fixture)
			if err != nil {
				t.Fatal(err)
			}
			var replay independentPlanAudit
			if err := json.Unmarshal(data, &replay.fixture); err != nil {
				t.Fatal(err)
			}
			data, err = json.Marshal(audit.plan)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &replay.plan); err != nil {
				t.Fatal(err)
			}
			if outcome := replay.validate(); !outcome.Valid {
				t.Fatal(outcome.Violations)
			}
		})
	}
}

func TestPMSBuildRootDrift(t *testing.T) {
	roots := splitTestRoots(t)
	cfg := resolve.DefaultResolveConfig()
	check, err := prepareBuildDatabases(roots, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(roots.BrootDir); !os.IsNotExist(err) {
		t.Fatalf("created absent BROOT: %v", err)
	}
	targets := []string{"app-test/client"}
	result := &resolve.ResolveResult{}
	old := canonicalPlanSHA256(targets, cfg, result, "state")
	guard, _ := newMutationTestGuard(t)
	guard.validateBuildRoots = check
	if err := guard.validate(); err != nil {
		t.Fatal(err)
	}
	installBuildRecord(t, roots.BrootDir, "dev-build/tool-1", "")
	var changed *planChangeError
	if err := check(); !errors.As(err, &changed) {
		t.Fatalf("drift accepted: %v", err)
	}
	// An unchanged target must not bypass a changed host at commit.
	if err := guard.validate(); !errors.As(err, &changed) {
		t.Fatalf("commit accepted stale host state: %v", err)
	}
	if _, err := prepareBuildDatabases(roots, &cfg); err != nil {
		t.Fatal(err)
	}
	if fresh := canonicalPlanSHA256(targets, cfg, result, "state"); old == fresh {
		t.Fatal("approval survived a build host change")
	}
}

func TestPMSBuildRootConfig(t *testing.T) {
	original := builtInPrefix
	t.Cleanup(func() { builtInPrefix = original })
	builtInPrefix = ""
	t.Setenv("EPREFIX", "")
	t.Setenv("ROOT", "/")
	t.Setenv("SYSROOT", "/")
	if dbs, err := buildDatabases(commandBuildRoots()); err != nil || len(dbs) != 0 {
		t.Fatalf("native duplicate scans: %v %v", dbs, err)
	}
	root, sdk := t.TempDir(), t.TempDir()
	t.Setenv("ROOT", root)
	t.Setenv("SYSROOT", sdk)
	roots := commandBuildRoots()
	if roots.BrootDir != "/" || roots.RootDir != root || roots.SysrootDir != sdk {
		t.Fatal("mounted build roots merged")
	}
	t.Setenv("SYSROOT", "relative")
	if _, err := buildDatabases(commandBuildRoots()); err == nil {
		t.Fatal("accepted relative sysroot")
	}
}
