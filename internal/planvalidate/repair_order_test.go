package planvalidate

import "testing"

func TestRepairOrderWeakBlock(t *testing.T) {
	for _, tc := range []struct {
		name, dep string
		ok        bool
	}{
		{"later upgrade", "!<cat/tool-2", true},
		{"remains", "!cat/tool", false},
		{"no upgrade", "!<cat/tool-2", false},
		{"wrong replacement", "!<cat/tool-2", false},
		{"strong", "!!<cat/tool-2", false},
		{"positive", ">=cat/tool-2", false},
		{"separate root", "!<cat/tool-2", false},
		{"alternative", "|| ( !<cat/tool-2 cat/absent )", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Fixture{DomainsAliasToRoot: true, Installed: []Package{pkg("cat/tool-1", nil)}}
			app := pkg("cat/app-2", map[string]string{"DEPEND": tc.dep})
			app.EAPI = "8"
			p := Plan{Actions: []Action{{Kind: ActionInstall, Package: app}, {Kind: ActionInstall, Package: pkg("cat/tool-2", nil), Replaces: "cat/tool-1"}}}
			switch tc.name {
			case "no upgrade":
				p.Actions = p.Actions[:1]
			case "wrong replacement":
				p.Actions[1].Replaces = "cat/other-1"
			case "separate root":
				f.DomainsAliasToRoot = false
				f.Domains = map[string][]Package{DomainSysroot: f.Installed}
			}
			if err := ValidateRepairOrder(f, p); (err == nil) != tc.ok {
				t.Fatalf("want ok=%v, got %v", tc.ok, err)
			}
		})
	}
}
