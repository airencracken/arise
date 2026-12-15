package resolve

import (
	"slices"
	"strings"
	"testing"
)

func TestPMSStrongReplacementOrder(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, expr := range []string{"!!<cat/zlib-2", "ssl? ( !!<cat/zlib-2:0 )", "|| ( !!<cat/zlib-2 cat/missing )"} {
				g := makeGraph()
				pkg(g, "cat/zlib", "1", "0", "0", true, nil).InstalledEAPI = eapi
				pkg(g, "cat/zlib", "2", "0", "0", false, nil).EAPI = eapi
				parent := pkg(g, "cat/app", "1", "0", "0", false, map[string]bool{"ssl": true})
				parent.EAPI, parent.Rdepend = eapi, expr
				cfg := DefaultResolveConfig()
				cfg.Update = true
				plan, err := Resolve(g, []string{"cat/zlib", "cat/app"}, cfg)
				if err != nil || !plan.Verified || len(plan.Install) != 2 || len(plan.Uninstall) != 0 {
					t.Fatalf("%q resolution: %+v %v", expr, plan, err)
				}
				first, next := plan.Install[0], plan.Install[1]
				if first.Atom.CPV() != "cat/zlib-2" || !slices.Contains(next.Prerequisites, ActionIdentity(first)) {
					t.Errorf("%q missing barrier: %v, prerequisites %v", expr, collectCPV(plan.Install), next.Prerequisites)
				}
				if check, err := VerifyTransaction(g, plan.Install, nil, cfg); err != nil || !check.Verified {
					t.Fatalf("valid replacement rejected: %v %v", check, err)
				}
				next.Prerequisites = nil
				for _, transaction := range [][]PkgAction{{next, first}, {first, next}} {
					check, err := VerifyTransaction(g, transaction, nil, cfg)
					if err != nil {
						t.Fatal(err)
					}
					if check.Verified || !strings.Contains(strings.Join(check.Conflicts, " "), "strong blocker") {
						t.Errorf("%q certified unsafe transaction %v: %v, %v", expr, collectCPV(transaction), check.Conflicts, err)
					}
				}
			}
		})
	}
}

func TestStrongBlockCycleAndInactiveChoice(t *testing.T) {
	for _, expr := range []string{"!!<cat/lib-2", "off? ( !!<cat/lib-2 )", "|| ( !!<cat/lib-2 cat/other )", "!<cat/lib-2"} {
		g := makeGraph()
		pkg(g, "cat/lib", "1", "0", "0", true, nil)
		pkg(g, "cat/other", "1", "0", "0", true, nil)
		lib := pkg(g, "cat/lib", "2", "0", "0", false, nil)
		lib.EAPI, lib.Depend = "9", "cat/app"
		app := pkg(g, "cat/app", "1", "0", "0", false, map[string]bool{"off": false})
		app.EAPI, app.Rdepend = "9", expr
		cfg := DefaultResolveConfig()
		cfg.Update = true
		plan, err := Resolve(g, []string{"cat/lib", "cat/app"}, cfg)
		if expr == "!!<cat/lib-2" {
			if err == nil && plan.Verified {
				t.Errorf("certified impossible build cycle: %v", collectCPV(plan.Install))
			}
		} else if err != nil || !plan.Verified || plan.Install[0].Atom.CP() != "cat/app" {
			t.Errorf("incorrectly blocked %q: %v %v", expr, plan, err)
		}
	}
}

func TestStrongBlockIndependentRoot(t *testing.T) {
	for _, domain := range []DependencyDomain{DomainBROOT, DomainSYSROOT} {
		g := makeGraph()
		host := makeGraph()
		pkg(host, "cat/tool", "1", "0", "0", true, nil)
		pkg(g, "cat/tool", "2", "0", "0", false, nil)
		consumer := pkg(g, "cat/app", "1", "0", "0", false, nil)
		consumer.EAPI = "9"
		if domain == DomainBROOT {
			consumer.Bdepend = "!!<cat/tool-2"
		} else {
			consumer.Depend = "!!<cat/tool-2"
		}
		cfg := DefaultResolveConfig()
		cfg.Update = true
		cfg.InstalledByDomain = map[DependencyDomain]*DepGraph{domain: host}
		plan, err := Resolve(g, []string{"cat/app"}, cfg)
		if err != nil || !plan.Verified || len(plan.Install) != 2 || plan.Install[0].Domain != domain || plan.Install[0].Atom.CPV() != "cat/tool-2" || !slices.Contains(plan.Install[1].Prerequisites, ActionIdentity(plan.Install[0])) {
			t.Errorf("%s: missing host upgrade before requester: %v %v", domain, plan, err)
		}
	}
}

func TestDepartingStrongBlock(t *testing.T) {
	for _, expr := range []string{"!!cat/app", "feature? ( !!cat/app )", "|| ( !!cat/app cat/absent )", "|| ( !!cat/app cat/present )", "!cat/app", "!!>=cat/app-2"} {
		g := makeGraph()
		old := pkg(g, "cat/zold", "1", "0", "0", true, map[string]bool{"feature": true})
		old.InstalledRdepend, old.InstalledEAPI, old.InstalledDepsKnown = expr, "8", true
		pkg(g, "cat/zold", "2", "0", "0", false, nil).EAPI = "9"
		pkg(g, "cat/app", "1", "0", "0", false, nil).EAPI = "9"
		pkg(g, "cat/present", "1", "0", "0", true, nil)
		cfg := DefaultResolveConfig()
		cfg.Update = true
		plan, err := Resolve(g, []string{"cat/app", "cat/zold"}, cfg)
		if err != nil || !plan.Verified || len(plan.Install) != 2 {
			t.Fatalf("%s: %v", expr, err)
		}
		want := strings.Contains(expr, "!!cat/app") && !strings.Contains(expr, "cat/present")
		got := plan.Install[0].Atom.CPV() == "cat/zold-2" && slices.Contains(plan.Install[1].Prerequisites, ActionIdentity(plan.Install[0]))
		if got != want {
			t.Errorf("%q barrier=%v, want %v", expr, got, want)
		}
	}
}

func TestStrongBlockCannotBreakBuildDependency(t *testing.T) {
	g := makeGraph()
	pkg(g, "cat/aaa", "1", "0", "0", true, nil)
	lib := pkg(g, "cat/aaa", "2", "0", "0", false, nil)
	lib.EAPI, lib.Depend = "9", "cat/zzz"
	app := pkg(g, "cat/zzz", "1", "0", "0", false, nil)
	app.EAPI, app.Rdepend = "9", "!!<cat/aaa-2"
	cfg := DefaultResolveConfig()
	cfg.Update = true
	if plan, err := Resolve(g, []string{"cat/aaa", "cat/zzz"}, cfg); err == nil && plan.Verified {
		t.Errorf("certified broken DEPEND order: %v", collectCPV(plan.Install))
	}
}

// A normal replacement keeps the previous version until after pkg_preinst
// (PMS 9.2). It cannot clear a strong block on its own predecessor.
func TestStrongBlockSameSlotPredecessor(t *testing.T) {
	for _, direction := range []string{"incoming", "departing"} {
		g := makeGraph()
		old := pkg(g, "dev-perl/Mail-Box", "2.120.0", "0", "0", true, nil)
		old.InstalledEAPI, old.InstalledDepsKnown = "8", true
		next := pkg(g, "dev-perl/Mail-Box", "3.11.0", "0", "0", false, nil)
		next.EAPI = "8"
		if direction == "incoming" {
			next.Depend = "!!<dev-perl/Mail-Box-3"
		} else {
			old.InstalledRdepend = "!!>=dev-perl/Mail-Box-3"
		}
		cfg := DefaultResolveConfig()
		cfg.Update = true
		p, err := Resolve(g, []string{"dev-perl/Mail-Box"}, cfg)
		if err != nil || p == nil {
			t.Fatalf("expected a conflict report: %v", err)
		}
		details := strings.Join(p.Conflicts, " ")
		if p.Verified || !strings.Contains(details, "dev-perl/Mail-Box-2.120.0") || !strings.Contains(details, "pkg_preinst") || len(p.Uninstall) != 0 {
			t.Errorf("%s: unsafe in-place upgrade: %v", direction, details)
		}
	}
}
