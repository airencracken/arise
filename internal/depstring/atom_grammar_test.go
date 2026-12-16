package depstring

import (
	"testing"

	"github.com/airencracken/arise/internal/atom"
)

// Historical VDB inspection uses the record's own dialect. Inactive
// branches still need valid syntax, including blockers.
func TestRecordedAtomFeatures(t *testing.T) {
	for index, api := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				expr  string
				first int
			}{
				{"!cat/pkg", 0},
				{"cat/pkg:slot", 1},
				{"!!cat/pkg", 2},
				{"cat/pkg[foo]", 2},
				{"!cat/pkg[!foo=]", 2},
				{"cat/pkg[foo(+)]", 4},
				{"!!cat/pkg[x,-foo(-)]", 4},
				{"cat/pkg:slot/sub", 5},
				{"cat/pkg:slot/sub=", 5},
				{"cat/pkg:slot=", 5},
				{"cat/pkg:*", 5},
			} {
				raw := "off? ( || ( cat/other " + tc.expr + " ) )"
				if tc.expr == "cat/pkg:slot/sub=" || tc.expr == "cat/pkg:slot=" {
					raw = "off? ( " + tc.expr + " )"
				}
				got := MetadataProblem("RDEPEND", raw, api)
				if (got == "") != (index >= tc.first) {
					t.Errorf("EAPI %s, %q requires EAPI %d: %q", api, raw, tc.first, got)
				}
			}
		})
	}
}

// The operand must remain a valid versioned atom with the wildcard
// removed. Slots precede the single USE list, including on blockers.
func TestPMSAtomGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			check := func(raw string, want bool) {
				t.Helper()
				for _, expr := range []string{raw, "off? ( " + raw + " )", "|| ( cat/other ( " + raw + " ) )"} {
					_, _, err := ParseSourceDependencies(expr, api, false)
					problem := MetadataProblem("RDEPEND", expr, api)
					if (err == nil) != want || (problem == "") != want {
						t.Errorf("%q: want valid %t, source %v, recorded %q", expr, want, err, problem)
					}
				}
			}
			for _, raw := range []string{"cat/pkg", "cat/pkg:slot/sub[foo(+),-bar]", "~cat/pkg-2-r1:0", "=cat/pkg-1.0*:0/1[x]", "!=cat/pkg-1_rc1*", "!!>=cat/pkg-1_p5-r2:*[x]"} {
				check(raw, true)
			}
			for _, raw := range []string{"cat/pkg-1", "=cat/pkg", ">=cat/pkg", "cat/pkg[x]:0", "cat/pkg[x][y]", "cat/pkg:0[x][y]", "cat/pkg:0/", "cat/pkg:0*", "cat/pkg::repo", "!!!cat/pkg", "!cat/pkg:0[]", "!!cat/pkg:0[x,]"} {
				check(raw, false)
			}
			for _, version := range []string{"", "1.", "1..0", "1_bad", "1-r", "1.2*", "1_alpha-1", "1A"} {
				check("=cat/pkg-"+version+"*", false)
			}
			for _, op := range []string{"", "~", "<", "<=", ">", ">="} {
				check(op+"cat/pkg-1*", false)
			}
			for _, raw := range []string{"off?( cat/pkg )", "off? (cat/pkg )", "( cat/pkg)", "||( cat/pkg cat/other )"} {
				check(raw, false)
			}
			for _, v := range []string{"0", "1.2", "1a", "1_rc", "1_rc2_p", "1_p2-r0", "1.01-r12"} {
				for _, suffix := range []string{"", ":slot/sub[foo(-)]"} {
					exact := "=cat/pkg-" + v + suffix
					glob := "=cat/pkg-" + v + "*" + suffix
					for _, raw := range []string{exact, glob} {
						check(raw, true)
						got, err := atom.ParsePackageAtom(raw)
						if err != nil || got.String() != raw {
							t.Errorf("round-trip %q: %v, %v", raw, got, err)
						}
					}
				}
			}
		})
	}
}
