package planvalidate

import (
	"reflect"
	"testing"
)

func TestProviderFlagGapsRespectInstalledConstraints(t *testing.T) {
	for _, tc := range []struct {
		need string
		want bool
	}{
		{"cat/lib[ssl]", true},
		{"cat/lib[ssl=]", true},
		{"cat/lib[ssl(-)?]", true},
		{"cat/lib[ssl(+)]", false},
		{"cat/lib[-ssl]", false},
		{"cat/lib[!ssl=]", false},
		{"cat/lib[ssl,debug]", false},
		{"cat/lib:0/7=[ssl]", false},
		{"cat/lib::other[ssl]", false},
		{"<cat/lib-1[ssl]", false},
		{"|| ( cat/lib[ssl] cat/alternative )", false},
	} {
		t.Run(tc.need, func(t *testing.T) {
			installed := []Package{
				{CPV: "cat/app-1", Slot: "0", Dependencies: map[string]string{"RDEPEND": tc.need}, Use: map[string]bool{"ssl": true}},
				{CPV: "cat/lib-1", Slot: "0", Subslot: "8", Repository: "main", Use: map[string]bool{"ssl": true}, IUseEffectiveKnown: true, IUse: map[string]bool{}},
			}
			before := InstalledFindings(installed)
			gaps := ProviderFlagGaps(installed, before)
			if tc.want {
				want := []ProviderFlagGap{{Provider: "cat/lib-1", Declaration: "IUSE_EFFECTIVE", Flags: []string{"ssl"}, Consumers: []string{"cat/app-1"}, Findings: 1}}
				if !reflect.DeepEqual(gaps, want) {
					t.Fatalf("got %+v, findings %+v", gaps, before)
				}
			} else if len(gaps) != 0 {
				t.Fatalf("unexpected diagnosis %+v", gaps)
			}
			if len(installed[1].IUse) != 0 || !reflect.DeepEqual(before, InstalledFindings(installed)) {
				t.Fatal("diagnosis changed provider state or findings")
			}
		})
	}
}
