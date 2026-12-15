package planadapter

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func TestPMSSlotMove(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, double := range []bool{false, true} {
				for _, oldFirst := range []bool{false, true} {
					g := resolve.NewDepGraph()
					const cp = "app-misc/probe"
					addOld := func(version, slot string) {
						v := g.AddVersionFromRepository(cp, version, slot, slot, true, nil, "", "test")
						v.InstalledEAPI, v.InstalledDepsKnown = api, true
					}
					if oldFirst {
						addOld("2-r1", "1")
					}
					incoming := g.AddVersionFromRepository(cp, "2-r1", "2", "2", false, nil, "amd64", "test")
					incoming.EAPI, incoming.DependencyMetadataKnown = api, true
					if !oldFirst {
						addOld("2-r1", "1")
					}
					if double {
						addOld("3", "2")
					}
					addOld("4", "4")
					node := g.Packages[cp]
					if node.GetInstalledVersionForSlot("1") == nil || incoming.Slot != "2" || incoming.Installed {
						t.Fatalf("installed and available slots conflated, oldFirst=%t", oldFirst)
					}
					targets := []string{"=app-misc/probe-2-r1:2"}
					cfg := resolve.DefaultResolveConfig()
					cfg.ExplicitReinstall = true
					result, err := resolve.Resolve(g, targets, cfg)
					if err != nil {
						t.Fatal(err)
					}
					if !result.Verified || len(result.Install) != 1 || result.Install[0].Action == "install" || len(result.Uninstall) != 0 {
						t.Fatalf("double=%t plan %+v", double, result)
					}
					f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
					if err != nil {
						t.Fatal(err)
					}
					if out := planvalidate.ValidatePlanImpact(f, p); !out.Valid {
						t.Fatal(out.Violations)
					}
					if double {
						if p.Actions[0].AlsoReplacesSlot != "1" || p.Actions[0].Replaces != cp+"-3" {
							t.Fatalf("incomplete replacement: %+v", p.Actions)
						}
						for _, wrong := range []string{"", "2", "4"} {
							p.Actions[0].AlsoReplacesSlot = wrong
							rejected := planvalidate.ApplyPlan(f.Installed, p)
							if len(rejected.Violations) == 0 || len(rejected.State.Packages) != 3 {
								t.Fatalf("non-atomic acceptance of %q: %+v", wrong, rejected)
							}
						}
						p.Actions[0].AlsoReplacesSlot = "1"
					}
					applied := planvalidate.ApplyPlan(f.Installed, p)
					if len(applied.State.Packages) != 2 {
						t.Fatalf("double=%t final=%+v", double, applied.State.Packages)
					}
					for _, pkg := range applied.State.Packages {
						if pkg.CPV == cp+"-4" && pkg.Slot == "4" || pkg.CPV == cp+"-2-r1" && pkg.Slot == "2" {
							continue
						}
						t.Fatalf("unexpected survivor: %+v", pkg)
					}
				}
			}
		})
	}
}

// An installed consumer still requiring the departed slot must invalidate
// a plan even when the provider's version string hasn't changed.
func TestSlotMoveReverseDependency(t *testing.T) {
	g := resolve.NewDepGraph()
	const cp = "app-misc/probe"
	v := g.AddVersionFromRepository(cp, "2", "2", "2", false, nil, "amd64", "test")
	v.EAPI, v.DependencyMetadataKnown = "9", true
	var client *resolve.VersionInfo
	for _, old := range [][3]string{{cp, "2", "1"}, {cp, "3", "2"}, {"app-misc/client", "1", "0"}} {
		i := g.AddVersionFromRepository(old[0], old[1], old[2], old[2], true, nil, "", "test")
		i.InstalledEAPI, i.InstalledDepsKnown = "9", true
		if old[0] != cp {
			client = i
		}
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.CompleteGraph = true
	cfg.ExplicitReinstall = true
	targets := []string{"=app-misc/probe-2:2"}
	for _, tc := range []struct {
		dep     string
		allowed bool
	}{
		{cp + ":1", false},
		{"|| ( " + cp + ":1 app-misc/missing )", false},
		{"|| ( " + cp + ":1 " + cp + ":2 )", true},
	} {
		client.InstalledRdepend = tc.dep
		result, err := resolve.Resolve(g, targets, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if result.Verified != tc.allowed || !tc.allowed && !strings.Contains(strings.Join(result.Conflicts, " "), "app-misc/client") {
			t.Fatalf("%q verified=%v conflicts=%v warnings=%v", tc.dep, result.Verified, result.Conflicts, result.Warnings)
		}
	}
}

func TestSlotMoveUnnamedRepository(t *testing.T) {
	g := resolve.NewDepGraph()
	const cp = "app-misc/probe"
	g.AddVersionFromRepository(cp, "2", "2", "2", false, nil, "amd64", "")
	old := g.AddVersionFromRepository(cp, "2", "1", "1", true, nil, "", "")
	overlay := g.AddVersionFromRepository(cp, "2", "1", "1", false, nil, "amd64", "installed")
	if old == overlay || old.Available || !overlay.Available || overlay.Slot != "1" || g.Packages[cp].GetVersionFromRepository("2", "installed") != overlay {
		t.Fatal("an unnamed installed record collided with the installed repository")
	}
}
