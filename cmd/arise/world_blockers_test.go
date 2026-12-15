package main

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func blockerFixture(t *testing.T) (*independentPlanAudit, *resolve.ResolveResult) {
	t.Helper()
	pkg := func(cpv, runtime string) planvalidate.Package {
		return planvalidate.Package{CPV: cpv, Slot: "0", EAPI: "8", Dependencies: map[string]string{"RDEPEND": runtime}}
	}
	old := pkg("cat/old-1", "")
	consumer := pkg("virtual/device-1", "cat/old")
	requester := pkg("cat/tools-1", "!cat/old")
	requester.Dependencies["BDEPEND"] = "cat/old"
	update := pkg("virtual/device-2", "cat/tools")
	a := &independentPlanAudit{fixture: planvalidate.Fixture{DomainsAliasToRoot: true, Installed: []planvalidate.Package{
		old, consumer, pkg("cat/broken-1", "cat/unrelated"),
	}}}
	r := &resolve.ResolveResult{}
	for _, p := range []planvalidate.Package{requester, pkg("cat/later-1", ""), update} {
		act := resolve.PkgAction{Atom: planTestAtom(t, p.CPV), Slot: p.Slot}
		r.Install = append(r.Install, act)
		a.plan.Actions = append(a.plan.Actions, planvalidate.Action{ID: resolve.ActionIdentity(act), Kind: planvalidate.ActionInstall, Package: p})
	}
	a.plan.Actions[2].Replaces = consumer.CPV
	a.plan.Actions[2].Prerequisites = []string{a.plan.Actions[0].ID}
	remove := resolve.PkgAction{Atom: planTestAtom(t, old.CPV), Slot: "0", RemovalBefore: []string{"cat/later", "cat/tools"}}
	r.Uninstall = []resolve.PkgAction{remove}
	a.plan.Actions = append(a.plan.Actions, planvalidate.Action{ID: resolve.ActionIdentity(remove), Kind: planvalidate.ActionRemove, Package: old})
	return a, r
}

func TestBlockerRehearsalChecksTheRemovalWindow(t *testing.T) {
	a, r := blockerFixture(t)
	report, err := rehearseBlockers(a, r)
	if err != nil || len(report) != 1 || report[0].Step != 1 || len(report[0].Gap) != 1 || len(report[0].Remaining) != 1 || report[0].Remaining[0].Package != "virtual/device-1" {
		t.Fatalf("lost interruption risk or counted unrelated damage: %+v, %v", report, err)
	}
	u := report[0].FollowUp
	if u == nil || u.Package != "virtual/device-2" || u.From != 3 || u.To != 2 || a.plan.Actions[1].Package.CPV != "cat/later-1" || a.fixture.Installed[0].CPV != "cat/old-1" {
		t.Fatalf("unexpected local trial or mutation: %+v", u)
	}
	// The requester can build with the old tool. The next package cannot.
	a.plan.Actions[1].Package.Dependencies["BDEPEND"] = "cat/old"
	if _, err := rehearseBlockers(a, r); err == nil || !strings.Contains(err.Error(), "cat/later-1 needs cat/old") {
		t.Fatalf("later build relied on a removed provider: %v", err)
	}
}

func TestBlockerRehearsalDoesNotAdvanceUnsafeVirtuals(t *testing.T) {
	for _, scenario := range []string{"prerequisite", "build", "runtime", "removal"} {
		t.Run(scenario, func(t *testing.T) {
			a, r := blockerFixture(t)
			v := &a.plan.Actions[2]
			switch scenario {
			case "prerequisite":
				v.Prerequisites = []string{a.plan.Actions[1].ID}
			case "build":
				v.Package.Dependencies["BDEPEND"] = "cat/later"
			case "runtime":
				v.Package.Dependencies["RDEPEND"] = "cat/missing"
			case "removal":
				r.Uninstall[0].RemovalBefore = append(r.Uninstall[0].RemovalBefore, "virtual/device")
			}
			got, err := rehearseBlockers(a, r)
			if err != nil || len(got) != 1 || got[0].FollowUp != nil {
				t.Fatalf("unsafe trial: %+v %v", got, err)
			}
		})
	}
}

func TestBlockerRehearsalRejectsUnmatchedRequesters(t *testing.T) {
	a, r := blockerFixture(t)
	r.Uninstall[0].RemovalBefore = []string{"cat/absent"}
	if _, err := rehearseBlockers(a, r); err == nil {
		t.Fatal("accepted a stale requester")
	}
}

func TestBlockerRehearsalDistinguishesTemporaryDamage(t *testing.T) {
	a, r := blockerFixture(t)
	a.fixture.Installed[1].Dependencies["RDEPEND"] = "|| ( cat/old cat/tools )"
	got, err := rehearseBlockers(a, r)
	if err != nil || len(got) != 1 || len(got[0].Gap) != 1 || len(got[0].Remaining) != 0 || got[0].FollowUp != nil {
		t.Fatalf("temporary finding: %+v %v", got, err)
	}
	base := worldSimulation{After: 2, Transitions: got}
	trial := worldSimulation{After: 1, Transitions: []blockerTransition{{Removed: got[0].Removed, Gap: got[0].Gap, Remaining: got[0].Gap}}}
	if improvesMigration(base, trial) {
		t.Fatal("accepted new unresolved damage during a replacement")
	}
}

func TestRehearseBeforeBuildRemoval(t *testing.T) {
	a, r := blockerFixture(t)
	old := resolve.ActionIdentity(r.Uninstall[0])
	planHash := func() string { return canonicalPlanSHA256(nil, resolve.DefaultResolveConfig(), r, "") }
	baseline := planHash()
	r.Install[0].BeforeBuildRemovals = []string{old}
	a.plan.Actions[0].BeforeBuildRemovals = []string{old}
	pending := pendingMutationAudit(a, map[string]bool{old: true})
	if len(pending.plan.Actions[0].BeforeBuildRemovals) != 0 || len(a.plan.Actions[0].BeforeBuildRemovals) != 1 {
		t.Fatal("completed removal must leave the pending plan without changing the original evidence")
	}
	if planHash() == baseline {
		t.Fatal("changing the removal boundary did not invalidate approval")
	}
	if _, err := rehearseBlockers(a, r); err == nil || !strings.Contains(err.Error(), "cat/tools-1 needs cat/old") {
		t.Errorf("lost build dependency after early removal: %v", err)
	}
	a.plan.Actions[0].Package.Dependencies["BDEPEND"] = "!!cat/old"
	if report, err := rehearseBlockers(a, r); err != nil || len(report) != 1 || !report[0].BeforeBuild {
		t.Errorf("valid build blocker failed: %+v %v", report, err)
	}
}
