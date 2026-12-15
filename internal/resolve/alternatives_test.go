package resolve

import (
	"slices"
	"testing"
)

func TestPMSDependencyChoices(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, tc := range []struct {
				expr string
				want []string
			}{
				{"|| ( !cat/missing cat/b )", []string{"cat/pkg"}},
				{"|| ( !!cat/missing )", []string{"cat/pkg"}},
				{"|| ( !cat/pkg cat/b )", []string{"cat/pkg"}},
				{"!cat/pkg", []string{"cat/pkg"}},
				{"|| ( !cat/present cat/b )", []string{"cat/b", "cat/pkg"}},
				{"|| ( !cat/present )", nil},
				{"|| ( ( !cat/present cat/a ) cat/b )", []string{"cat/b", "cat/pkg"}},
				{"|| ( ( !cat/a cat/a ) cat/b )", []string{"cat/b", "cat/pkg"}},
				{"|| ( ( !cat/missing cat/a ) cat/missing )", []string{"cat/a", "cat/pkg"}},
				{"|| ( ( cat/a || ( cat/b cat/c ) ) cat/missing )", []string{"cat/a", "cat/b", "cat/pkg"}},
				{"|| ( ( cat/a || ( cat/missing cat/absent ) ) cat/b )", []string{"cat/b", "cat/pkg"}},
				{"|| ( ( cat/missing || ( cat/b cat/c ) ) cat/absent )", nil},
				{"|| ( ( cat/a || ( off? ( cat/b ) ) ) cat/missing )", nil},
				{"|| ( ( cat/a off? ( || ( cat/b cat/c ) ) ) cat/missing )", []string{"cat/a", "cat/pkg"}},
				{"|| ( on? ( cat/a || ( cat/b cat/c ) ) cat/missing )", []string{"cat/a", "cat/b", "cat/pkg"}},
				{"|| ( ( || ( cat/a cat/missing ) || ( cat/missing cat/c ) ) cat/missing )", []string{"cat/a", "cat/c", "cat/pkg"}},
			} {
				g := makeGraph()
				vi := pkg(g, "cat/pkg", "1", "0", "0", false, map[string]bool{"on": true, "off": false})
				vi.EAPI, vi.Rdepend = eapi, tc.expr
				for _, cp := range []string{"cat/a", "cat/b", "cat/c", "cat/present"} {
					pkg(g, cp, "1", "0", "0", cp == "cat/present", nil)
				}
				got, err := Resolve(g, []string{"cat/pkg"}, DefaultResolveConfig())
				if tc.want == nil {
					if err == nil {
						t.Errorf("%s: accepted an unsatisfiable expression", tc.expr)
					}
					continue
				}
				if err != nil {
					t.Errorf("%s: %v", tc.expr, err)
					continue
				}
				var installed []string
				for _, a := range got.Install {
					installed = append(installed, a.Atom.CP())
				}
				slices.Sort(installed)
				if !got.Verified || !slices.Equal(installed, tc.want) || len(got.Uninstall) != 0 {
					t.Errorf("%s: installed %v, removed %v, verified %v, want %v", tc.expr, installed, got.Uninstall, got.Verified, tc.want)
				}
			}
		})
	}
}

func TestPMSVerifyDependencyChoices(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, tc := range []struct {
				expr  string
				valid bool
			}{
				{"|| ( ( cat/a || ( cat/b cat/c ) ) cat/missing )", false},
				{"|| ( ( cat/a !cat/b ) cat/missing )", true},
				{"|| ( ( cat/a !!cat/a ) cat/missing )", false},
				{"|| ( !!cat/b cat/missing )", true},
				{"!cat/pkg", true},
				{"!!cat/pkg", false},
				{"|| ( !cat/pkg cat/missing )", true},
				{"|| ( !!cat/pkg cat/missing )", false},
			} {
				g := makeGraph()
				vi := pkg(g, "cat/pkg", "1", "0", "0", false, nil)
				vi.EAPI, vi.Rdepend = eapi, tc.expr
				pkg(g, "cat/a", "1", "0", "0", true, nil)
				pkg(g, "cat/b", "1", "0", "0", false, nil)
				action := PkgAction{Atom: bestVersionAtom(g.Packages["cat/pkg"].Atom, vi), Slot: "0", Subslot: "0", Action: "install"}
				result, err := VerifyTransaction(g, []PkgAction{action}, nil, DefaultResolveConfig())
				if err != nil {
					t.Fatal(err)
				}
				if result.Verified != tc.valid || len(result.Install) != 1 {
					t.Errorf("%s: got verified=%v installs=%v conflicts=%v", tc.expr, result.Verified, result.Install, result.Conflicts)
				}
			}
		})
	}
}
