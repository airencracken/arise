package planadapter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

func TestPMSRecordedDeclarations(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, kind := range []string{"required", "conditional", "default", "empty", "commit"} {
			t.Run(api+"/"+kind, func(t *testing.T) {
				p := vdb.Package{Category: "cat", Package: "provider", Version: "1", Slot: "0", EAPI: api, Repository: "test", IUse: []string{"off"}, EffectiveIUse: []string{"off", "implicit"}}
				switch kind {
				case "required":
					p.RequiredUse = "off? ( !ghost )"
				case "conditional":
					p.RDepend = "off? ( ghost? ( cat/pkg ) )"
				case "default":
					p.RDepend = "off? ( cat/pkg[ghost(+)?] )"
				case "empty":
					p.IUse = nil
					p.EffectiveIUse = []string{}
					p.Use = []string{"ghost"}
					p.RequiredUse = "ghost"
				case "commit":
					p.NoRemovalHooks = true
					want := InstalledState([]vdb.Package{p})
					same := StateFromVDB([]vdb.Package{p})
					if !same.Packages[0].NoRemovalHooks {
						t.Error("lost hook metadata")
					}
					if got := planvalidate.ValidateCommittedState(planvalidate.State{Packages: want}, same); !got.Valid {
						t.Fatalf("observed domain differs: %v", got.Violations)
					}
					p.EffectiveIUse = []string{"off"}
					if got := planvalidate.ValidateCommittedState(planvalidate.State{Packages: want}, StateFromVDB([]vdb.Package{p})); got.Valid {
						t.Fatal("lost disabled implicit flag unnoticed")
					}
					return
				}
				state := InstalledState([]vdb.Package{p})
				data, err := json.Marshal(state)
				if err != nil {
					t.Fatal(err)
				}
				var restored []planvalidate.Package
				if err := json.Unmarshal(data, &restored); err != nil {
					t.Fatal(err)
				}
				for _, pkgs := range [][]planvalidate.Package{state, restored, StateFromVDB([]vdb.Package{p}).Packages} {
					got := planvalidate.InstalledFindings(pkgs)
					if len(got) != 1 || !strings.Contains(got[0].Message, "IUSE_EFFECTIVE") {
						t.Errorf("missing undeclared flag finding: %+v", got)
					}
				}
				if kind == "empty" {
					g := graph.ResolverNodes{"cat/provider": {InstalledVersions: []vdb.Package{p}}}.ToResolveGraph()
					if _, seen := g.Packages["cat/provider"].GetInstalledVersion().InstalledUseFlags["ghost"]; seen {
						t.Error("USE supplied an undeclared flag")
					}
				}
				p.EffectiveIUse = nil
				if got := planvalidate.InstalledFindings(InstalledState([]vdb.Package{p})); len(got) != 0 {
					t.Fatalf("legacy record treated as complete: %+v", got)
				}
			})
		}
	}
}
