package planvalidate

import (
	"slices"
	"testing"
)

func TestTargetedCleanup(t *testing.T) {
	pkgs := []Package{
		{CPV: "cat/tool-1", Slot: "1", Dependencies: map[string]string{"RDEPEND": "cat/lib:1"}},
		{CPV: "cat/tool-2", Slot: "2", Dependencies: map[string]string{"RDEPEND": "cat/lib:2"}},
		{CPV: "cat/lib-1", Slot: "1"}, {CPV: "cat/lib-2", Slot: "2"},
		{CPV: "cat/other-1", Slot: "0", Dependencies: map[string]string{"RDEPEND": "|| ( cat/tool:1 cat/tool:2 ) off? ( cat/lib:1 ) cat/missing"}},
	}
	for _, tc := range []struct {
		name           string
		targets, world []string
		want           []string
	}{
		{"joint", []string{"cat/lib-1", "cat/tool-1"}, []string{"cat/tool"}, []string{"cat/tool-1", "cat/lib-1"}},
		{"outside consumer", []string{"cat/lib-1"}, nil, nil},
		{"selected slot", []string{"cat/lib-1", "cat/tool-1"}, []string{"cat/tool:1"}, nil},
		{"selected range", []string{"cat/lib-1", "cat/tool-1"}, []string{"<cat/tool-2"}, nil},
		{"unrelated orphan", []string{"cat/other-1"}, nil, []string{"cat/other-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, err := NewCleanupGraph(pkgs, tc.targets)
			if err != nil {
				t.Fatal(err)
			}
			result, err := g.Select(tc.targets, tc.world, nil, nil)
			if err != nil || !slices.Equal(result.Remove, tc.want) {
				t.Fatalf("got %+v, %v", result, err)
			}
		})
	}
}

func TestCleanupProtectsELFAndSystemAndRejectsBadInputs(t *testing.T) {
	pkgs := []Package{{CPV: "cat/base-1", Slot: "0"}, {CPV: "cat/lib-1", Slot: "0"}, {CPV: "cat/app-1", Slot: "0"}}
	targets := []string{"cat/base-1", "cat/lib-1"}
	g, err := NewCleanupGraph(pkgs, targets)
	if err != nil {
		t.Fatal(err)
	}
	result, err := g.Select(targets, nil, []string{"cat/base"}, map[string][]string{"cat/lib-1": {"cat/app-1"}})
	if err != nil || len(result.Remove) != 0 || len(result.Kept) != 2 {
		t.Fatalf("%+v %v", result, err)
	}
	for _, bad := range []string{"@not-expanded", "$invalid", "!cat/lib"} {
		if _, err := g.Select(targets, []string{bad}, nil, nil); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := g.Select([]string{"cat/absent-1"}, nil, nil, nil); err == nil {
		t.Fatal("accepted unknown target")
	}
}
func TestCleanupConditionalBindingsAndAlternatives(t *testing.T) {
	for _, tc := range []struct {
		dep      string
		wantKeep bool
	}{
		{"|| ( off? ( cat/fallback ) cat/lib:1 )", true},
		{"|| ( ( cat/fallback cat/missing ) cat/lib:1 )", true},
		{"|| ( cat/lib:1 cat/fallback )", false},
		{"!off? ( cat/lib:1/3= )", true},
		{"on? ( =cat/lib-1:1/3::repo )", true},
		{"off? ( cat/lib:1 )", false},
		{"!cat/lib:1", false},
		{"cat/lib:1[missing]", true},
	} {
		t.Run(tc.dep, func(t *testing.T) {
			targets := []string{"cat/lib-1"}
			pkgs := []Package{
				{CPV: "cat/app-1", Slot: "0", Use: map[string]bool{"on": true}, Dependencies: map[string]string{"RDEPEND": tc.dep}},
				{CPV: "cat/lib-1", Slot: "1", Subslot: "3", Repository: "repo"},
				{CPV: "cat/fallback-1", Slot: "0"},
			}
			g, err := NewCleanupGraph(pkgs, targets)
			if err != nil {
				t.Fatal(err)
			}
			r, err := g.Select(targets, nil, nil, nil)
			if err != nil || (len(r.Kept) == 1) != tc.wantKeep {
				t.Fatalf("selection %+v, %v", r, err)
			}
		})
	}
}

func TestCleanupCycleAndExternalELFConsumer(t *testing.T) {
	pkgs := []Package{{CPV: "cat/lib-1", Slot: "0", Dependencies: map[string]string{"PDEPEND": "cat/app"}}, {CPV: "cat/app-1", Slot: "0", Dependencies: map[string]string{"RDEPEND": "cat/lib"}}}
	targets := []string{"cat/lib-1", "cat/app-1"}
	g, err := NewCleanupGraph(pkgs, targets)
	if err != nil {
		t.Fatal(err)
	}
	elf := map[string][]string{"cat/lib-1": {"cat/app-1"}}
	result, err := g.Select(targets, nil, nil, elf)
	if err != nil || !slices.Equal(result.Remove, []string{"cat/app-1", "cat/lib-1"}) {
		t.Fatalf("%+v %v", result, err)
	}
	elf["cat/app-1"] = []string{"cat/outside-1"}
	result, err = g.Select(targets, nil, nil, elf)
	if err != nil || len(result.Remove) > 0 {
		t.Fatalf("lost retained provider %+v %v", result, err)
	}
	elf["cat/app-1"] = []string{"cat/lib-1"}
	if _, err = g.Select(targets, nil, nil, elf); err == nil {
		t.Fatal("unsafe cyclic ELF order")
	}
}
func TestInactiveAlternativesInstalledFindings(t *testing.T) {
	for _, tc := range []struct {
		eapi, expr string
		findings   int
	}{
		{"6", "|| ( off? ( cat/missing ) )", 0},
		{"7", "|| ( off? ( cat/missing ) )", 1},
		{"8", "|| ( off? ( cat/unused ) cat/missing )", 1},
		// An explicit all-of remains a choice even if its only conditional is off.
		{"9", "|| ( ( off? ( cat/unused ) ) !off? ( cat/missing ) )", 0},
		{"9", "|| ( off? ( cat/unused ) !off? ( cat/missing ) )", 1},
		{"9", "|| ( ( off? ( cat/unused ) cat/needed ) !off? ( cat/missing ) )", 1},
		{"8", "off? ( || ( cat/missing ) )", 0},
	} {
		installed := []Package{{CPV: "cat/app-1", Slot: "0", EAPI: tc.eapi, Dependencies: map[string]string{"RDEPEND": tc.expr}}}
		if got := InstalledFindings(installed); len(got) != tc.findings {
			t.Errorf("EAPI %s %s: %+v", tc.eapi, tc.expr, got)
		}
	}
}

func TestDeselectProtectsSharedSlotsAlternativesAndRoot(t *testing.T) {
	pkgs := []Package{
		{CPV: "cat/tool-1", Slot: "1", Dependencies: map[string]string{"RDEPEND": "cat/lib:1 || ( cat/one cat/two )"}},
		{CPV: "cat/tool-2", Slot: "2", Dependencies: map[string]string{"RDEPEND": "cat/lib:2 || ( cat/one cat/two )"}},
		{CPV: "cat/lib-1", Slot: "1"}, {CPV: "cat/lib-2", Slot: "2"},
		{CPV: "cat/one-1", Slot: "0"}, {CPV: "cat/two-1", Slot: "0"},
		{CPV: "cat/unused-1", Slot: "0"}, {CPV: "cat/elf-1", Slot: "0"},
		{CPV: "acct-user/root-1", Slot: "0"}, {CPV: "acct-group/root-1", Slot: "0"},
	}
	world := []string{"cat/tool:1", "cat/tool:2"}
	elf := map[string][]string{"cat/elf-1": {"cat/tool-1"}}
	g, err := NewInstalledCleanupGraph(pkgs)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := g.InstalledCleanup(world, nil, nil, elf)
	if err != nil || !slices.Equal(got.Remove, []string{"cat/unused-1"}) {
		t.Fatalf("%+v %v", got, err)
	}
	g.GuardRecipe("cat/tool-1", "cat/unused")
	got, _, err = g.InstalledCleanup(world, nil, world[:1], elf)
	if err != nil || !slices.Equal(got.Remove, []string{"cat/tool-1", "cat/elf-1", "cat/lib-1"}) || len(got.Kept) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	both, _, err := g.InstalledCleanup(world, nil, world, elf)
	if err != nil || len(both.Remove) != 7 || slices.Contains(both.Remove, "cat/unused-1") {
		t.Fatalf("%+v %v", both, err)
	}
	if !slices.Equal(world, []string{"cat/tool:1", "cat/tool:2"}) {
		t.Fatalf("mutated world %v", world)
	}
}
