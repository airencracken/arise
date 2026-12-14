package resolve

import "testing"

// A runtime cycle can contain a smaller build cycle. Breaking at the
// first package in the outer cycle may strand its not-yet-built tools.
func TestBootstrapOrderUsesAlreadyInstalledTools(t *testing.T) {
	for _, class := range []string{"BDEPEND", "DEPEND", "IDEPEND"} {
		t.Run(class, func(t *testing.T) {
			g := makeGraph()
			app := pkg(g, "cat/app", "1", "0", "0", false, nil)
			old := pkg(g, "cat/tool", "1", "0", "0", true, nil)
			tool := pkg(g, "cat/tool", "2", "0", "0", false, nil)
			helper := pkg(g, "cat/helper", "2", "0", "0", false, nil)
			app.EAPI, tool.EAPI, helper.EAPI, old.EAPI = "8", "8", "8", "8"
			switch class {
			case "BDEPEND":
				app.Bdepend = ">=cat/tool-2"
			case "DEPEND":
				app.Depend = ">=cat/tool-2"
			case "IDEPEND":
				app.Idepend = ">=cat/tool-2"
			}
			tool.Bdepend = ">=cat/helper-2"
			helper.Bdepend = "cat/tool"
			helper.Rdepend = "cat/app"
			r := &resolver{graph: g}
			actions := []PkgAction{{Atom: mustParse("cat/app-1"), Slot: "0"}, {Atom: mustParse("cat/tool-2"), Slot: "0"}, {Atom: mustParse("cat/helper-2"), Slot: "0"}}
			sorted := r.sortPlannedActions(actions)
			if len(sorted) != 3 || sorted[0].Atom.CP() != "cat/helper" || sorted[1].Atom.CP() != "cat/tool" || sorted[2].Atom.CP() != "cat/app" {
				t.Fatalf("expected helper using old tool, new tool, app. Got %v", collectCPV(sorted))
			}
			if len(sorted[1].Prerequisites) == 0 || len(sorted[2].Prerequisites) == 0 {
				t.Fatalf("lost cycle ordering constraints: %+v", sorted)
			}
		})
	}
}
