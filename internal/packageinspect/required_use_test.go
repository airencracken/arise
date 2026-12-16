package packageinspect

import (
	"testing"

	"github.com/airencracken/gentooling"
)

func TestPMSInspectRequiredUse(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			snapshot, repo := inspectFixture(t)
			c := &snapshot.Candidates.Candidates[0]
			c.EAPI = api
			c.Keywords = []string{"amd64"}
			snapshot.Config.Variables["IUSE_IMPLICIT"] = "optional"
			for _, test := range []struct{ expr, status string }{
				{"modules !optional", "visible"},
				{"!modules", "required_use_masked"},
				{"^^ ( modules optional )", "visible"},
				{"optional? ( undeclared )", "invalid_required_use"},
				{"|| ( modules", "invalid_required_use"},
			} {
				c.RequiredUse = test.expr
				report, err := Build(t.Context(), snapshot, Options{Query: c.ID.Name, Repositories: []gentooling.Repository{repo}})
				if err != nil || len(report.Candidates) != 1 {
					t.Fatalf("%s: lost candidate, %v", test.expr, err)
				}
				got := report.Candidates[0]
				if string(got.Visibility.Status) != test.status || got.Visibility.Visible != (test.status == "visible") || got.RequiredUse != test.expr {
					t.Errorf("%q: status %q visible %v, want %s", test.expr, got.Visibility.Status, got.Visibility.Visible, test.status)
				}
				if !got.Visibility.Visible {
					found := false
					for _, e := range got.Visibility.Evidence {
						if e.Kind == "required-use" && e.Value == test.expr && e.Reason != "" {
							found = true
						}
					}
					if !found {
						t.Errorf("%q: missing REQUIRED_USE explanation", test.expr)
					}
				}
			}
		})
	}
}
