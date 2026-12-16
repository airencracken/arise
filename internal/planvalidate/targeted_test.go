package planvalidate

import "testing"

func TestDeferredRepairFindings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
	}{
		{"unrelated", true}, {"any-of", true}, {"required-use", true},
		{"direct", false}, {"build-chain", false}, {"new", false}, {"blocker", false},
		{"binary", false}, {"partial", false}, {"truncated", false}, {"replaced", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := pkg("cat/old-1", map[string]string{"RDEPEND": "cat/missing"})
			mid := pkg("cat/mid-1", map[string]string{"RDEPEND": "cat/old"})
			tool := pkg("cat/tool-1", nil)
			old.EAPI, mid.EAPI, tool.EAPI = "8", "8", "8"
			tool.Authority = AuthorityEvaluated
			req := Request{Operation: "install", Targets: []string{"cat/tool"}}
			switch tc.name {
			case "any-of":
				old.Dependencies["RDEPEND"] = "|| ( cat/one cat/two )"
			case "required-use":
				old.Dependencies = nil
				old.IUse = map[string]bool{"flag": true}
				old.RequiredUse = "flag"
			case "direct":
				tool.Dependencies = map[string]string{"RDEPEND": "cat/old"}
			case "build-chain":
				tool.Dependencies = map[string]string{"BDEPEND": "cat/mid"}
			case "new":
				tool.Dependencies = map[string]string{"RDEPEND": "cat/absent"}
			case "blocker":
				old.Dependencies["RDEPEND"] = "!cat/mid"
			case "binary":
				tool.MergeType = "binary"
			case "partial":
				req.PartialMode = "nodeps"
			case "replaced":
				tool.CPV = old.CPV
				tool.Dependencies = old.Dependencies
				req.Targets = []string{"cat/old"}
			}
			f := Fixture{Schema: SchemaVersion, Request: req, Installed: []Package{old, mid}, Available: []Package{tool}, DomainsAliasToRoot: true}
			p := Plan{Schema: SchemaVersion, Actions: []Action{{Kind: ActionInstall, Package: tool}}}
			if tc.name == "replaced" {
				p.Actions[0].Replaces = old.CPV
			}
			final := ValidateFinalState(f, p)
			if tc.name == "truncated" {
				final.Truncated = true
			}
			got, err := DeferredRepairFindings(f, p, final)
			if (err == nil) != tc.allow || tc.allow && (len(got) != 1 || got[0].Package != old.CPV) {
				t.Fatalf("got %+v, error %v, final %+v", got, err, final)
			}
		})
	}
}
