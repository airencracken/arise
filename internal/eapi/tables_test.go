package eapi

import (
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// Use the selected rows of the frozen specifications as an independent
// oracle. Keep table numbers out of the mapping as they change by edition.
func TestPMSTableCapabilities(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			f := Lookup(api)
			yes := tabletest.Yes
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
			for column, value := range check {
				tabletest.Feature(t, api, column, value)
			}
		})
	}
}
