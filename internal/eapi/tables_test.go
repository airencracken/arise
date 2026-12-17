package eapi

import (
	"encoding/csv"
	"os"
	"testing"
)

// Use the selected rows of the frozen specifications as an independent
// oracle. Keep table numbers out of the mapping as they change by edition.
func TestPMSTableCapabilities(t *testing.T) {
	file, err := os.Open("../../docs/compatibility/pms-cells.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r := csv.NewReader(file)
	r.Comma = '\t'
	r.FieldsPerRecord = 6
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			f := Lookup(api)
			yes := func(b bool) string {
				if b {
					return "Yes"
				}
				return "No"
			}
			check := map[string]string{
				"package.mask can be a directory?":                       yes(f.ProfileDirectories),
				"Supports directories for profile files?":                yes(f.ProfileDirectories),
				"Supports package.provided?":                             yes(f.PackageProvided),
				"Supports masking/forcing use flags in stable versions?": yes(f.StableMasks),
				"Supports IUSE defaults?":                                yes(f.IUSEDefaults),
				"Supports REQUIRED_USE?":                                 yes(f.RequiredUse),
				"Supports BDEPEND?":                                      yes(f.BDepend),
				"Empty || and ^^ groups are matched?":                    yes(!f.ActiveAnyOf),
				"Supports sub-slots?":                                    yes(f.SlotOperators),
			}
			if f.SlotDependencies && f.SlotOperators {
				check["Supports SLOT dependencies?"] = "Named and operator"
			} else {
				t.Error("missing slot dependencies")
			}
			if f.UseDependencies && f.UseDefaults {
				check["Supports USE dependencies?"] = "4-style"
			} else {
				t.Error("missing USE dependencies")
			}
			if f.StrongBlockers {
				check["!"] = "Weak"
				check["!!"] = "Strong"
			} else {
				t.Error("missing strong blockers")
			}
			if api != "7" {
				check["Files per quarter year?"] = yes(!f.ArbitraryUpdateNames)
				check["Supports IDEPEND?"] = yes(f.IDepend)
			}
			if api == "9" {
				check["Variables exported?"] = yes(!f.ShellOnlyVariables)
				check["Supports use.stable?"] = yes(f.StableDefaults)
				check["Supports package.use.stable?"] = yes(f.StableDefaults)
				if f.InheritProfileEAPI {
					check["Default EAPI?"] = "Top-level"
				} else {
					t.Error("missing profile EAPI inheritance")
				}
			}
			for _, row := range rows {
				if row[0] != api || row[2] != "EAPI" {
					continue
				}
				if got, ok := check[row[3]]; ok {
					if got != row[4] {
						t.Errorf("table %s %s got %s, want %s", row[1], row[3], got, row[4])
					}
					delete(check, row[3])
				}
			}
			if len(check) > 0 {
				t.Errorf("missing expected PMS cells: %v", check)
			}
		})
	}
}
