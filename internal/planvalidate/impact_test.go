package planvalidate

import "testing"

func TestInstalledWildcardBoundary(t *testing.T) {
	state := []Package{{CPV: "cat/app-1", EAPI: "8", Dependencies: map[string]string{"RDEPEND": "=cat/lib-1*"}}, {CPV: "cat/lib-10"}}
	if len(InstalledFindings(state)) != 1 {
		t.Fatal("version 10 cannot satisfy 1*")
	}
	state[1].CPV = "cat/lib-1.2"
	if f := InstalledFindings(state); len(f) != 0 {
		t.Fatalf("expected matching version: %v", f)
	}
}

func TestExplainInstalledPathsAndChoices(t *testing.T) {
	p := func(id string, deps map[string]string) Package {
		return Package{CPV: "cat/" + id + "-1", EAPI: "8", Slot: "0", Dependencies: deps}
	}
	root := p("root", map[string]string{"RDEPEND": "gui? ( cat/a ) !gui? ( cat/b ) || ( ( cat/b cat/absent ) cat/c cat/d ) !cat/f", "BDEPEND": "cat/tool"})
	root.Use = map[string]bool{"gui": true}
	a := p("a", map[string]string{"RDEPEND": "cat/root cat/tool"})
	pkgs := []Package{root, a, p("b", nil), p("c", nil), p("d", nil), p("tool", nil), p("f", nil)}
	targets := []string{"cat/root-1", "cat/a-1", "cat/b-1", "cat/c-1", "cat/tool-1", "cat/f-1"}
	got, err := ExplainInstalled(pkgs, []string{"cat/root"}, nil, targets)
	if err != nil {
		t.Fatal(err)
	}
	if len(got[0].Roots) != 1 || len(got[0].Path) != 1 || len(got[1].Path) != 2 || got[1].Runtime[0].Guards[0] != "gui" {
		t.Fatalf("path: %+v", got)
	}
	if len(got[2].Runtime) != 0 || len(got[5].Runtime) != 0 {
		t.Fatalf("inactive, blocked or incomplete branch: %+v", got)
	}
	if len(got[3].Runtime) != 1 || !got[3].Runtime[0].Alternative {
		t.Fatalf("missing choice: %+v", got[3])
	}
	if len(got[4].Build) != 1 || len(got[4].Path) != 3 || got[4].Path[2].From != "cat/a-1" {
		t.Fatalf("runtime path lost: %+v", got[4])
	}
}

func TestChangedBuildBindingsRequireActualRegression(t *testing.T) {
	p := Package{CPV: "cat/compiler-1", Slot: "0", Subslot: "1", EAPI: "8"}
	next := p
	next.CPV = "cat/compiler-2"
	next.Subslot = "2"
	consumer := Package{CPV: "cat/app-1", EAPI: "8", Slot: "0", Dependencies: map[string]string{"BDEPEND": "cat/absent >=cat/compiler-1:0/1= !off? ( cat/compiler:0/0= )"}}
	before := []Package{p, consumer}
	if issues := ChangedBuildBindings(before, before); len(issues) > 0 {
		t.Fatalf("old damage: %+v", issues)
	}
	issues := ChangedBuildBindings(before, []Package{next, consumer})
	if len(issues) != 1 || issues[0].Requirement != ">=cat/compiler-1:0/1=" || issues[0].DependencyClass != "BDEPEND" {
		t.Fatalf("changed bindings: %+v", issues)
	}
}

func TestTraceSelectionsCyclesAndLinkage(t *testing.T) {
	p := func(name, deps string) Package {
		return Package{CPV: "cat/" + name + "-1", Slot: "0", EAPI: "8", Dependencies: map[string]string{"RDEPEND": deps}}
	}
	pkgs := []Package{p("a", "!minimal? ( || ( cat/lib cat/other ) )"), p("lib", "cat/a"), p("other", ""), p("b", "")}
	got, err := TraceLinked(pkgs, []string{"cat/a"}, []string{"cat/b"}, []string{"cat/lib-1"}, map[string][]string{"cat/lib-1": {"cat/b-1"}})
	if err != nil {
		t.Fatal(err)
	}
	x := got[0].Trace
	if len(x.Routes) != 2 || len(x.Routes[0]) != 2 || !x.Routes[0][1].Alternative || x.Routes[0][1].Guards[0] != "!minimal" || x.Routes[1][1].Class != "ELF" || len(x.Needs) != 1 || len(x.Cycles) != 1 || x.Cycles[0] != "cat/a-1" {
		t.Fatalf("%+v", x)
	}
}
