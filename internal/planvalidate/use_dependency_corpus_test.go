package planvalidate

import (
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSUseDependencyCorpus(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range pmscheck.UseDependencyCases(api) {
				owner := pkg("cat/client-1", map[string]string{"RDEPEND": tc.Atom})
				owner.EAPI, owner.IUse, owner.Use = api, map[string]bool{"x": true}, map[string]bool{"x": tc.Caller}
				target := pkg("cat/pkg-1", nil)
				target.EAPI = api
				target.IUse, target.Use = map[string]bool{}, map[string]bool{}
				if tc.Provider != "absent" {
					target.IUse["x"], target.Use["x"] = true, tc.Provider == "on"
				}
				fixture := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"cat/client"}}, Installed: []Package{owner, target}}
				result := ValidateFinalState(fixture, Plan{Schema: SchemaVersion})
				if result.Valid != tc.Want {
					t.Errorf("%+v: valid=%t violations=%v", tc, result.Valid, result.Violations)
				}
			}
		})
	}
}
