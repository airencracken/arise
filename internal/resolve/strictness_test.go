package resolve

import (
	"math/rand"
	"strings"
	"testing"
)

func strictnessConfig(s Strictness) ResolveConfig {
	cfg := DefaultResolveConfig()
	cfg.Strictness = s
	return cfg
}

func TestStrictnessSelectsPhaseRules(t *testing.T) {
	for _, tc := range []struct {
		name         string
		api          string
		field        string
		pms, portage bool
	}{
		{"EAPI 7 runtime cycle", "7", "RDEPEND", true, true},
		{"EAPI 8 runtime cycle", "8", "RDEPEND", false, true},
		{"EAPI 9 runtime cycle", "9", "RDEPEND", false, true},
		{"build cycle", "8", "DEPEND", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for s, want := range map[Strictness]bool{"": tc.pms, StrictnessPMS: tc.pms, StrictnessPortage: tc.portage} {
				g := makeGraph()
				for cp, need := range map[string]string{"cat/a": "cat/b", "cat/b": "cat/a"} {
					v := pkg(g, cp, "1", "0", "0", false, nil)
					v.EAPI, v.DependencyMetadataKnown = tc.api, true
					if tc.field == "RDEPEND" {
						v.Rdepend = need
					} else {
						v.Depend = need
					}
				}
				plan, err := Resolve(g, []string{"cat/a"}, strictnessConfig(s))
				if err != nil || plan.Verified != want {
					t.Errorf("%q: verified=%v want %v: %v %v", s, plan.Verified, want, err, plan.Conflicts)
				}
			}
		})
	}
}

// The old client needs the old library for its removal hooks, while the new
// client needs the new library first. No order can honor both. Portage mode
// accepts the plan only while it still puts the library first.
func TestStrictnessDeparture(t *testing.T) {
	for s, want := range map[Strictness]bool{StrictnessPMS: false, StrictnessPortage: true} {
		g := makeGraph()
		for _, cp := range []string{"cat/lib", "cat/client"} {
			old := pkg(g, cp, "1", "0", "1", true, nil)
			old.InstalledEAPI, old.InstalledDepsKnown = "8", true
			next := pkg(g, cp, "2", "0", "2", false, nil)
			next.EAPI, next.DependencyMetadataKnown = "8", true
			if cp == "cat/client" {
				old.InstalledRdepend, next.Rdepend = "=cat/lib-1", "=cat/lib-2"
			}
		}
		cfg := strictnessConfig(s)
		cfg.Update = true
		plan, err := Resolve(g, []string{"=cat/lib-2", "=cat/client-2"}, cfg)
		if err != nil || plan.Verified != want || !want && !strings.Contains(strings.Join(plan.Conflicts, " "), "phase order") {
			t.Fatalf("%s: verified=%v want %v: %v %v", s, plan.Verified, want, err, plan.Conflicts)
		}
		if !want {
			continue
		}
		if plan.Install[0].Atom.CP() != "cat/lib" {
			t.Errorf("new client merged before its own dependency: %v", collectCPV(plan.Install))
		}
		plan.Install[1].Prerequisites = nil
		check, err := VerifyTransaction(g, plan.Install, nil, cfg)
		if err != nil || check.Verified || !strings.Contains(strings.Join(check.Conflicts, " "), "pkg_prerm") {
			t.Errorf("accepted an unordered provider loss: %v %v", err, check.Conflicts)
		}
	}
}

// An installed package can bootstrap an empty-tree rebuild. Without one, the
// same build cycle has no valid first step under either policy.
func TestEmptyTreeBootstrapsFromInstalled(t *testing.T) {
	for _, installed := range []bool{true, false} {
		for _, s := range []Strictness{StrictnessPMS, StrictnessPortage} {
			g := makeGraph()
			for cp, need := range map[string]string{"cat/a": "cat/b", "cat/b": "cat/a"} {
				if installed {
					old := pkg(g, cp, "1", "0", "0", true, nil)
					old.InstalledEAPI, old.InstalledDepsKnown = "8", true
				}
				v := pkg(g, cp, "2", "0", "0", false, nil)
				v.EAPI, v.DependencyMetadataKnown, v.Depend = "8", true, need
			}
			cfg := strictnessConfig(s)
			cfg.EmptyTree = true
			plan, err := Resolve(g, []string{"cat/a"}, cfg)
			if err != nil || plan.Verified != installed {
				t.Errorf("installed=%v %s: %v %v", installed, s, err, plan.Conflicts)
			}
			if installed && len(plan.Install) != 2 {
				t.Errorf("empty tree skipped a package: %v", collectCPV(plan.Install))
			}
		}
	}
}

func TestEmptyTreeKeepsInstalledAlternative(t *testing.T) {
	g := makeGraph()
	pkg(g, "cat/second", "1", "0", "0", true, nil).Available = true
	pkg(g, "cat/first", "1", "0", "0", false, nil)
	client := pkg(g, "cat/client", "1", "0", "0", false, nil)
	client.EAPI, client.DependencyMetadataKnown, client.Rdepend = "8", true, "|| ( cat/first cat/second )"
	cfg := strictnessConfig(StrictnessPortage)
	cfg.EmptyTree = true
	plan, err := Resolve(g, []string{"cat/client"}, cfg)
	if err != nil || !plan.Verified || actionForCP(plan.Install, "cat/first") || !actionForCP(plan.Install, "cat/second") {
		t.Fatalf("replaced the installed alternative: %v %v", err, collectCPV(plan.Install))
	}
}

// Planning cat/foo used to retract the dependencies of cat/foo-bar, because
// the owner was matched by name prefix. A parallel slot lost its own too.
func TestSupersededParentKeepsUnrelatedDependencies(t *testing.T) {
	g := makeGraph()
	add := func(cp, version, slot, rdepend string) {
		v := pkg(g, cp, version, slot, "", false, nil)
		v.EAPI, v.DependencyMetadataKnown, v.Rdepend = "8", true, rdepend
	}
	add("cat/foo-bar", "1", "3", "cat/leaf-name")
	add("cat/foo", "3", "3", "")
	add("cat/foo", "2", "2", "cat/leaf-slot")
	add("cat/leaf-name", "1", "0", "")
	add("cat/leaf-slot", "1", "0", "")
	add("cat/late", "1", "0", "cat/foo:3")
	add("cat/top", "1", "0", "cat/foo-bar cat/foo:2 cat/late")
	// Verification repairs a lost dependency in an ordinary solve, which
	// hides the defect. An empty-tree solve has no such repair.
	cfg := strictnessConfig(StrictnessPMS)
	cfg.EmptyTree = true
	plan, err := Resolve(g, []string{"cat/top"}, cfg)
	if err != nil || !plan.Verified || len(plan.Install) != 7 {
		t.Fatalf("lost a dependency: %v %v %v", err, collectCPV(plan.Install), plan.Conflicts)
	}
}

func TestRebuildConsumersOfChangedProvider(t *testing.T) {
	for _, rebuild := range []bool{false, true} {
		g := makeGraph()
		pkg(g, "cat/lib", "1", "0", "1", true, nil)
		pkg(g, "cat/lib", "2", "0", "2", false, nil)
		for _, cp := range []string{"cat/client", "cat/other"} {
			old := pkg(g, cp, "1", "0", "0", true, nil)
			old.Available, old.InstalledEAPI, old.EAPI, old.InstalledDepsKnown, old.DependencyMetadataKnown = true, "8", "8", true, true
			if cp == "cat/client" {
				old.InstalledRdepend, old.Rdepend = "cat/lib:0/1=", "cat/lib:="
			}
		}
		cfg := strictnessConfig(StrictnessPortage)
		cfg.RebuildConsumers = rebuild
		plan, err := Resolve(g, []string{"cat/lib"}, cfg)
		if err != nil || actionForCP(plan.Install, "cat/client") != rebuild || actionForCP(plan.Install, "cat/other") {
			t.Errorf("rebuild=%v: %v %v", rebuild, err, collectCPV(plan.Install))
		}
	}
}

// A blocker can unmerge the same instance that an update replaces. Its unmerge
// has its own record, so the replacement must not index the install list.
func TestDepartureBothReplacedAndUnmerged(t *testing.T) {
	g := makeGraph()
	for _, cp := range []string{"cat/client", "cat/lib"} {
		old := pkg(g, cp, "1", "0", "0", true, nil)
		old.InstalledEAPI, old.InstalledDepsKnown = "8", true
		pkg(g, cp, "2", "0", "0", false, nil).EAPI = "8"
		if cp == "cat/client" {
			old.InstalledRdepend = "=cat/lib-1"
		}
	}
	r := &resolver{graph: g, config: strictnessConfig(StrictnessPortage), toUninstall: map[string]*PkgAction{}, toInstall: map[string]*PkgAction{}}
	for _, cp := range []string{"cat/client", "cat/lib"} {
		r.toUninstall[cp+"-1"] = &PkgAction{Atom: mustParse("=" + cp + "-1"), Action: "uninstall", Slot: "0", RemovalBefore: []string{"cat/client"}}
	}
	actions := []PkgAction{{Atom: mustParse("=cat/client-2"), Action: "update", Slot: "0"}}
	if got := r.planDepartures(actions); len(got) != 2 {
		t.Fatalf("lost an unmerge: %v", got)
	}
}

func TestPlanPrecedenceMatchesGraphWalk(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, n := range []int{1, 63, 64, 65, 130} {
		actions := make([]PkgAction, n)
		pos := make(map[string]int, n)
		for i := range actions {
			actions[i] = PkgAction{Atom: mustParse("=cat/p" + strings.Repeat("x", i+1) + "-1"), Slot: "0"}
			pos[ActionIdentity(actions[i])] = i
			for range rng.Intn(3) {
				// Include forward and unknown waits, which are never barriers.
				actions[i].Prerequisites = append(actions[i].Prerequisites, ActionIdentity(actions[rng.Intn(i+1)]))
			}
			actions[i].Prerequisites = append(actions[i].Prerequisites, "missing")
		}
		p := newPlanPrecedence(actions, pos)
		for i := range n {
			for j := range n {
				if want := j < i && dependsOnAction(actions, pos, i, j); p.precedes(j, i) != want {
					t.Fatalf("n=%d: %d before %d: got %v", n, j, i, !want)
				}
			}
		}
	}
}

func TestParseStrictness(t *testing.T) {
	for _, value := range []string{"", "PMS", "strict", "portage "} {
		if _, err := ParseStrictness(value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
	if StrictnessPMS.Recorded() != "" || Strictness("").Recorded() != "" || StrictnessPortage.Recorded() != "portage" {
		t.Error("an older plan must keep the PMS rules")
	}
}

// The relaxed policy may defer a requirement only when no complete order
// exists. Compare it with the full rules on small random upgrades.
func TestRelaxedKeepsCompleteOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	trials := 2500
	strictPlans, relaxedOnly, refused := 0, 0, 0
	for trial := range trials {
		g := makeGraph()
		n := 2 + rng.Intn(4)
		name := func(i int) string { return "cat/" + string(rune('a'+i)) }
		var targets, recipe []string
		for i := range n {
			old := pkg(g, name(i), "1", "0", "1", true, nil)
			old.InstalledEAPI, old.InstalledDepsKnown = "8", true
			next := pkg(g, name(i), "2", "0", "2", false, nil)
			next.EAPI, next.DependencyMetadataKnown = "8", true
			targets = append(targets, "="+name(i)+"-2")
			for j := range n {
				if i == j {
					continue
				}
				if rng.Intn(3) == 0 {
					old.InstalledRdepend += " " + []string{"=" + name(j) + "-1", name(j)}[rng.Intn(2)]
				}
				switch rng.Intn(9) {
				case 0:
					next.Rdepend += " =" + name(j) + "-2"
				case 1:
					next.Rdepend += " " + name(j)
				case 2:
					next.Depend += " =" + name(j) + "-2"
				}
			}
			recipe = append(recipe, name(i)+" old:"+old.InstalledRdepend+" run:"+next.Rdepend+" build:"+next.Depend)
		}
		plans := map[Strictness]*ResolveResult{}
		for _, mode := range []Strictness{StrictnessPMS, StrictnessPortage} {
			cfg := strictnessConfig(mode)
			cfg.Update = true
			plan, err := Resolve(g, targets, cfg)
			if err != nil {
				t.Fatal(err)
			}
			plans[mode] = plan
		}
		strict, relaxed := plans[StrictnessPMS], plans[StrictnessPortage]
		switch {
		case strict.Verified:
			strictPlans++
			check, err := VerifyTransaction(g, relaxed.Install, nil, strictnessConfig(StrictnessPMS))
			if !relaxed.Verified || err != nil || !check.Verified {
				t.Fatalf("trial %d gave up a complete order: %q\nrelaxed %v\nstrict %v\n%v %v", trial, recipe, collectCPV(relaxed.Install), collectCPV(strict.Install), relaxed.Conflicts, check.Conflicts)
			}
		case relaxed.Verified:
			relaxedOnly++
		default:
			refused++
			if !strings.Contains(strings.Join(relaxed.Conflicts, " "), " DEPEND ") {
				t.Fatalf("trial %d refused without a build cycle: %q %v", trial, recipe, relaxed.Conflicts)
			}
		}
	}
	if strictPlans < 100 || relaxedOnly < 100 || refused < 100 {
		t.Fatalf("weak sample: %d strict, %d relaxed only, %d refused", strictPlans, relaxedOnly, refused)
	}
	t.Logf("%d strict, %d relaxed only, %d refused", strictPlans, relaxedOnly, refused)
}

// @system reaches only the base library of a family whose members pin each
// other's version, as Qt does. Move the family together. Emerge can give up
// here and skip the base library, although its own @world plan includes it.
func TestSystemUpdatesPinnedFamily(t *testing.T) {
	for _, mode := range []Strictness{StrictnessPMS, StrictnessPortage} {
		g := makeGraph()
		add := func(cp, oldRun, newRun string) {
			old := pkg(g, cp, "1", "0", "1", true, nil)
			old.InstalledEAPI, old.InstalledDepsKnown, old.InstalledRdepend = "8", true, oldRun
			next := pkg(g, cp, "2", "0", "2", false, nil)
			next.EAPI, next.DependencyMetadataKnown, next.Rdepend = "8", true, newRun
		}
		add("dev-qt/base", "", "")
		add("dev-qt/tools", "~dev-qt/base-1", "~dev-qt/base-2")
		add("dev-qt/extra", "~dev-qt/base-1 ~dev-qt/tools-1", "~dev-qt/base-2 ~dev-qt/tools-2")
		for cp, need := range map[string]string{"app/prompt": "dev-qt/base:0", "kde/theme": "dev-qt/base:0/1="} {
			v := pkg(g, cp, "1", "0", "0", true, nil)
			v.Available, v.EAPI, v.InstalledEAPI, v.InstalledDepsKnown, v.DependencyMetadataKnown = true, "8", "8", true, true
			v.InstalledRdepend, v.Rdepend = need, strings.Replace(need, "0/1=", "=", 1)
		}
		cfg := strictnessConfig(mode)
		cfg.Update, cfg.Deep, cfg.RebuildConsumers, cfg.CompleteGraph = true, true, true, true // as the CLI does for -uD @system
		cfg.SystemSet = &WorldSet{Entries: []string{"app/prompt"}}
		plan, err := Resolve(g, []string{"@system"}, cfg)
		if err != nil || plan.Verified != (mode == StrictnessPortage) || !plan.Verified && !strings.Contains(strings.Join(plan.Conflicts, " "), "phase order") {
			t.Fatalf("%s: %v %+v", mode, err, plan)
		}
		if plan.Verified {
			checkPinnedFamily(t, plan)
			if warnings := strings.Join(plan.Warnings, " "); !strings.Contains(warnings, "removal hooks of kde/theme-1") {
				t.Errorf("missing hook warning: %v", plan.Warnings)
			}
		}
		// With no removal hooks, both modes can move the whole family.
		for _, node := range g.Packages {
			node.GetInstalledVersionForSlot("0").InstalledNoRemovalHooks = true
		}
		plan, err = Resolve(g, []string{"@system"}, cfg)
		if err != nil || !plan.Verified {
			t.Fatalf("no hooks %s: %v %+v", mode, err, plan)
		}
		checkPinnedFamily(t, plan)
	}
}

func checkPinnedFamily(t *testing.T, plan *ResolveResult) {
	t.Helper()
	got := collectCPV(plan.Install)
	for _, want := range []string{"dev-qt/base-2", "dev-qt/tools-2", "dev-qt/extra-2", "kde/theme-1"} {
		if !strings.Contains(strings.Join(got, " ")+" ", want+" ") {
			t.Errorf("missing %s: %v", want, got)
		}
	}
	if len(got) != 4 || got[0] != "dev-qt/base-2" {
		t.Errorf("unexpected plan: %v", got)
	}
}

// A replacement cycle holds back part of @world only under the full rules.
func TestRelaxedWorldUpdatesReplacementCycle(t *testing.T) {
	for _, dep := range []string{"cat/lib:0/1=", "~cat/lib-1"} {
		g, cfg := worldOrderFixture(dep)
		cfg.Strictness = StrictnessPortage
		plan, err := Resolve(g, []string{"@world"}, cfg)
		if err != nil || !plan.Verified || plan.DeferredUpdates != nil || len(plan.Install) != 3 {
			t.Fatalf("%s: %v %+v", dep, err, plan)
		}
		if result, consumers, err := InspectWorldCycles(t.Context(), g, cfg); err != nil || !result.Verified || len(consumers) != 0 {
			t.Fatalf("%s: rescue suggested a removal: %v %v", dep, consumers, err)
		}
	}
}

func TestPreviousBootstrap(t *testing.T) {
	for _, tc := range []struct {
		class, need string
		want        bool
	}{
		{"BDEPEND", "=cat/tool-1", true},
		{"DEPEND", "=cat/tool-1", true},
		{"BDEPEND", "|| ( =cat/tool-1 cat/missing )", true},
		{"BDEPEND", "=cat/tool-1[debug]", false},
		{"BDEPEND", "=cat/tool-1:1", false},
		{"BDEPEND", "=cat/tool-1:=", false},
		{"BDEPEND", "=cat/tool-0", false},
		{"RDEPEND", "=cat/tool-1", false},
		{"PDEPEND", "=cat/tool-1", false},
	} {
		for _, mode := range []Strictness{StrictnessPMS, StrictnessPortage} {
			g := makeGraph()
			old := pkg(g, "cat/tool", "1", "0", "0", true, nil)
			old.Available = false
			old.InstalledEAPI, old.InstalledDepsKnown = "8", true
			next := pkg(g, "cat/tool", "2", "0", "0", false, nil)
			next.EAPI, next.DependencyMetadataKnown = "8", true
			switch tc.class {
			case "BDEPEND":
				next.Bdepend = tc.need
			case "DEPEND":
				next.Depend = tc.need
			case "RDEPEND":
				next.Rdepend = tc.need
			case "PDEPEND":
				next.Pdepend = tc.need
			}
			cfg := strictnessConfig(mode)
			cfg.Update, cfg.CompleteGraph, cfg.Deep = true, true, true
			plan, err := Resolve(g, []string{"=cat/tool-2"}, cfg)
			if plan.Verified != tc.want || tc.want && (err != nil || len(plan.Install) != 1) || !tc.want && len(plan.Conflicts) == 0 {
				t.Errorf("%s %s %s: verified=%t want %t: %v %v", mode, tc.class, tc.need, plan.Verified, tc.want, err, plan.Conflicts)
			}
			if tc.want && plan.Verified {
				checked, err := VerifyTransaction(g, plan.Install, nil, cfg)
				if err != nil || !checked.Verified {
					t.Fatalf("%s %+v: exact transaction rejected: %v %+v", mode, tc, err, checked)
				}
				cfg.InstalledByDomain = map[DependencyDomain]*DepGraph{DomainBROOT: makeGraph(), DomainSYSROOT: makeGraph()}
				checked, err = VerifyTransaction(g, plan.Install, nil, cfg)
				if err != nil || checked.Verified {
					t.Fatalf("%s %+v: target predecessor used in a separate build root: %v %+v", mode, tc, err, checked)
				}
			}
		}
	}
}
