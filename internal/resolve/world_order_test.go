package resolve

import (
	"strings"
	"testing"
)

func worldOrderFixture(runtime string) (*DepGraph, ResolveConfig) {
	g := makeGraph()
	cfg := DefaultResolveConfig()
	cfg.AllowWorldHolds = true
	cfg.Update, cfg.Deep, cfg.CompleteGraph = true, true, true
	cfg.WorldSet = &WorldSet{Entries: []string{"cat/client", "cat/tool"}}
	for _, cp := range []string{"cat/client", "cat/lib", "cat/tool"} {
		old := pkg(g, cp, "1", "0", "1", true, nil)
		old.InstalledEAPI, old.InstalledDepsKnown = "8", true
		v := pkg(g, cp, "2", "0", "2", false, nil)
		v.EAPI, v.DependencyMetadataKnown = "8", true
		if cp == "cat/client" {
			old.InstalledRdepend = runtime
			v.Rdepend = "~cat/lib-2"
		}
	}
	return g, cfg
}

func TestWorldOrderRetry(t *testing.T) {
	for _, dep := range []string{"cat/lib:0/1=", "~cat/lib-1"} {
		t.Run(dep, func(t *testing.T) {
			g, cfg := worldOrderFixture(dep)
			res, err := Resolve(g, []string{"@world"}, cfg)
			if err != nil || !res.Verified || len(res.Install) != 1 || res.Install[0].Atom.CPV() != "cat/tool-2" {
				t.Fatalf("expected only independent update: %v %+v", err, res)
			}
			if d := res.DeferredUpdates; d == nil || len(d.Causes) != 2 || !strings.Contains(d.Causes["cat/lib-2"], "held") || d.Causes["cat/client-2"] == "" {
				t.Fatalf("missing per-action deferrals: %+v", d)
			}
			message := strings.Join(res.Warnings, " ")
			for _, expected := range []string{"deferred", "cat/client-2", "cat/lib-2"} {
				if !strings.Contains(message, expected) {
					t.Errorf("missing %q in %s", expected, message)
				}
			}
			if res.BacktrackLevel != 1 {
				t.Fatalf("unexpected backtrack count %d", res.BacktrackLevel)
			}
		})
	}
}

// Firefox's compiler choice cannot repair a conflict between the old
// Firefox removal hooks and the new language pack. Rewinding that choice
// used to add an unrelated Rust build to the rejected proposal.
func TestWorldCycleKeepsUnrelatedCompiler(t *testing.T) {
	g, c := worldOrderFixture("~cat/lib-1")
	c.WorldSet.Entries = []string{"cat/client"}
	compiler := pkg(g, "cat/prebuilt", "1", "0", "0", true, nil)
	compiler.InstalledEAPI, compiler.InstalledDepsKnown = "8", true
	pkg(g, "cat/source", "1", "0", "0", false, nil).EAPI = "8"
	for _, v := range g.Packages["cat/client"].Versions {
		if !v.Installed {
			v.Rdepend += " || ( cat/prebuilt cat/source )"
		}
	}
	res, err := Resolve(g, []string{"@world"}, c)
	if err != nil || res.Verified || !res.ReplacementCycle || len(res.Conflicts) == 0 {
		t.Fatalf("lost replacement conflict: %v %+v", err, res)
	}
	if len(res.Install) != 2 || res.BacktrackLevel != 0 {
		t.Fatalf("unexpected proposals after cycle: %d actions, decisions %+v", len(res.Install), res.DecisionHistory)
	}
}

func TestWorldCycleRetriesLinkedProvider(t *testing.T) {
	g, c := worldOrderFixture("~cat/lib-1")
	c.WorldSet.Entries = []string{"cat/client"}
	pkg(g, "cat/alternative", "1", "0", "0", false, nil).EAPI = "8"
	for _, v := range g.Packages["cat/client"].Versions {
		if !v.Installed {
			v.Rdepend = "|| ( ~cat/lib-2 cat/alternative )"
		}
	}
	res, err := Resolve(g, []string{"@world"}, c)
	if err != nil || !res.Verified || len(res.Install) != 2 || res.Install[0].Atom.CP() != "cat/alternative" || res.BacktrackLevel == 0 {
		t.Fatalf("missed provider that avoids replacement: %v %+v", err, res)
	}
}

// Replacing the editor with another alternative does not change a
// separate, pinned pair. Both conflicts must remain visible for rescue.
func TestWorldCycleIndependentPairs(t *testing.T) {
	g, c := worldOrderFixture("~cat/lib-1")
	c.WorldSet.Entries = []string{"cat/client", "cat/editor"}
	for _, cp := range []string{"cat/editor", "cat/core"} {
		old := pkg(g, cp, "1", "0", "1", true, nil)
		old.InstalledEAPI, old.InstalledDepsKnown = "8", true
		next := pkg(g, cp, "2", "0", "2", false, nil)
		next.EAPI, next.DependencyMetadataKnown = "8", true
		if cp == "cat/editor" {
			old.InstalledRdepend = "~cat/core-1"
			next.Rdepend = "|| ( ~cat/core-2 cat/other )"
		}
	}
	pkg(g, "cat/other", "1", "0", "0", false, nil).EAPI = "8"
	res, err := Resolve(g, []string{"@world"}, c)
	if err != nil || res.Verified || !res.ReplacementCycle || len(res.Conflicts) != 2 || len(res.Install) != 4 {
		t.Fatalf("lost independent conflicts: %v %+v", err, res)
	}
	if res.BacktrackLevel != 0 {
		t.Fatalf("rewound an independent choice: %+v", res.DecisionHistory)
	}
}

func TestWorldOrderPreservesRequests(t *testing.T) {
	for _, tc := range []string{"analysis", "explicit", "pinned", "system", "empty remainder", "resume", "repair", "unrelated failure"} {
		t.Run(tc, func(t *testing.T) {
			g, c := worldOrderFixture("~cat/lib-1")
			targets := []string{"@world"}
			switch tc {
			case "analysis":
				c.AllowWorldHolds = false
			case "explicit":
				targets = append(targets, "=cat/client-2")
			case "pinned":
				c.WorldSet.Entries[0] = "=cat/client-2"
			case "system":
				c.SystemSet = &WorldSet{Entries: []string{"=cat/lib-2"}}
			case "empty remainder":
				c.WorldSet.Entries = c.WorldSet.Entries[:1]
			case "resume":
				c.Resume = true
			case "repair":
				c.PythonRepair = "checkpoint"
			case "unrelated failure":
				c.WorldSet.Entries = append(c.WorldSet.Entries, "cat/missing")
			}
			res, err := Resolve(g, targets, c)
			if res != nil && res.ReplacementCycle != (tc == "pinned" || tc == "system" || tc == "empty remainder") {
				t.Fatalf("unexpected replacement cycle evidence: %v", res.ReplacementCycle)
			}
			if err == nil && (res.Verified || len(res.Conflicts) == 0 || strings.Contains(strings.Join(res.Warnings, " "), "deferred")) {
				t.Fatalf("unexpected partial success: %+v", res)
			}
		})
	}
}

func TestWorldOrderKeepsCompatibleConsumerAndOtherSlot(t *testing.T) {
	g, c := worldOrderFixture("~cat/lib-1")
	v := pkg(g, "cat/lib", "3", "alt", "3", true, nil)
	v.InstalledEAPI = "8"
	pkg(g, "cat/lib", "4", "alt", "4", false, nil).EAPI = "8"
	c.WorldSet.Entries = append(c.WorldSet.Entries, "cat/lib:alt")
	// This consumer also waits for the old provider during removal, but
	// can run the new version with either library.
	old := pkg(g, "cat/peer", "1", "0", "0", true, nil)
	old.InstalledEAPI, old.InstalledRdepend, old.InstalledDepsKnown = "8", "cat/lib:0/1=", true
	next := pkg(g, "cat/peer", "2", "0", "0", false, nil)
	next.EAPI, next.Rdepend = "8", "cat/lib:0"
	c.WorldSet.Entries = append(c.WorldSet.Entries, "cat/peer")
	res, err := Resolve(g, []string{"@world"}, c)
	if err != nil || !res.Verified {
		t.Fatalf("plan: %v %+v", err, res)
	}
	got := map[string]bool{}
	for _, a := range res.Install {
		got[a.Atom.CPV()] = true
	}
	if len(got) != 3 || !got["cat/tool-2"] || !got["cat/lib-4"] || !got["cat/peer-2"] {
		t.Fatalf("unexpected actions %v", got)
	}
}

func TestInspectWorldCycles(t *testing.T) {
	for _, tc := range []string{"exact", "subslot", "no-hook", "missing-root", "only-cycle"} {
		t.Run(tc, func(t *testing.T) {
			dep := "~cat/lib-1"
			if tc == "subslot" {
				dep = "cat/lib:0/1="
			}
			g, cfg := worldOrderFixture(dep)
			switch tc {
			case "no-hook":
				g.Packages["cat/client"].GetInstalledVersionForSlot("0").InstalledNoRemovalHooks = true
			case "missing-root":
				cfg.WorldSet.Entries = append(cfg.WorldSet.Entries, "cat/missing")
			case "only-cycle":
				cfg.WorldSet.Entries = cfg.WorldSet.Entries[:1]
			}
			r, got, err := InspectWorldCycles(t.Context(), g, cfg)
			if (err != nil) != (tc == "missing-root") || r == nil || r.DeferredUpdates != nil {
				t.Fatalf("unexpected inspection: %v %+v", err, r)
			}
			if tc == "no-hook" || tc == "missing-root" {
				if len(got) != 0 || r.Verified != (tc == "no-hook") {
					t.Fatalf("incorrect alternative %v %+v", got, r)
				}
			} else if r.Verified || len(r.Conflicts) == 0 || len(got) != 1 || got[0] != "cat/client-1" {
				t.Fatalf("expected rejected plan and old client, got %v %+v", got, r)
			}
		})
	}
}

// A held browser's old compiler choice must not pull an extra package
// into a strict-subset retry. Explicit --with-bdeps=y still opts in.
func TestWorldOrderHeldBuildInputs(t *testing.T) {
	for _, mode := range []string{"auto", "y"} {
		t.Run(mode, func(t *testing.T) {
			g, cfg := worldOrderFixture("~cat/lib-1")
			cfg.WithBdeps = mode
			cfg.Backtrack = 1
			old := g.Packages["cat/client"].GetInstalledVersionForSlot("0")
			old.InstalledBdepend = "cat/obsolete-compiler"
			compiler := pkg(g, "cat/obsolete-compiler", "1", "0", "0", false, nil)
			compiler.EAPI, compiler.DependencyMetadataKnown = "8", true
			res, err := Resolve(g, []string{"@world"}, cfg)
			if err != nil || res.Verified != (mode == "auto") {
				t.Fatalf("verified=%v, err=%v, conflicts=%v", res.Verified, err, res.Conflicts)
			}
			if res.Verified && (res.DeferredUpdates == nil || len(res.Install) != 1 || res.Install[0].Atom.CP() != "cat/tool") {
				t.Fatal("unexpected partial plan")
			}
		})
	}
}

func TestEmptyTreeWorldCycleKeepsAllRebuilds(t *testing.T) {
	for _, mode := range []Strictness{StrictnessPortage, StrictnessPMS} {
		g, cfg := worldOrderFixture("~cat/lib-1")
		cfg.Strictness, cfg.EmptyTree = mode, true
		cfg.Update, cfg.Deep, cfg.CompleteGraph, cfg.AllowWorldHolds = false, false, false, false
		// An unrelated alternative cannot resolve the pinned pair.
		for _, name := range []string{"cat/first", "cat/second"} {
			pkg(g, name, "1", "0", "0", false, nil).EAPI = "8"
		}
		for _, v := range g.Packages["cat/tool"].Versions {
			if !v.Installed {
				v.Rdepend = "|| ( cat/first cat/second )"
			}
		}
		result, err := Resolve(g, []string{"@world"}, cfg)
		refused := mode == StrictnessPMS
		if err != nil || result.Verified == refused || result.ReplacementCycle != refused || result.DeferredUpdates != nil ||
			result.BacktrackLevel != 0 || len(result.Install) != 4 || !actionForCP(result.Install, "cat/first") {
			t.Fatalf("%s lost rebuilds or retried an unrelated choice: %v %+v", mode, err, result)
		}
	}
}
