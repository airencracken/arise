package phaseproto

import (
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
	"github.com/airencracken/gentooling/pmscheck"
)

// Encode the scopes actually exercised by the worker. Extra variables
// outside their legal scope are unspecified. They cannot broaden a scope.
func phaseScope(t *testing.T, api, name string, phases []string) string {
	t.Helper()
	var src, pkg, global []string
	for _, p := range phases {
		switch {
		case strings.HasPrefix(p, "src_"):
			src = append(src, p)
		case strings.HasPrefix(p, "pkg_"):
			pkg = append(pkg, p)
		default:
			global = append(global, p)
		}
	}
	if len(src) == 6 && len(pkg) == 9 && len(global) == 1 {
		return "All"
	}
	if len(src) == 6 {
		src = []string{"src_*"}
	}
	if len(pkg) == 9 {
		pkg = []string{"pkg_*"}
	}
	if len(global) > 0 {
		if !slices.Equal(global, []string{"global"}) {
			t.Fatal(global)
		}
		global = []string{"global scope3"}
		if api == "7" {
			global[0] = "global scope4"
		}
	}
	scope := strings.Join(slices.Concat(src, pkg, global), ", ")
	// Follow the edition's shorthand and footnote markers only after
	// verifying the corresponding set of phases.
	if api != "9" && (name == "WORKDIR" || name == "DISTDIR") && strings.HasPrefix(scope, "src_*, global scope") {
		return "Ditto"
	}
	if api == "8" && (name == "BROOT" || name == "ESYSROOT") && scope == "src_*, pkg_setup" {
		return "Ditto"
	}
	if scope == "src_*, pkg_setup" {
		return scope + "4"
	}
	if scope == "src_*, pkg_setup, pkg_preinst, pkg_postinst, pkg_prerm, pkg_postrm" && name == "BROOT" {
		return "src_*, pkg_setup,4 pkg_preinst, pkg_postinst, pkg_prerm, pkg_postrm5"
	}
	if name == "REPLACING_VERSIONS" && scope == "pkg_preinst, pkg_postinst" {
		if api == "9" {
			return scope + " (pkg_pretend, pkg_setup)"
		}
		return "pkg_* (see text)"
	}
	return scope
}

func variableConsistency(t *testing.T, api, name string, values []string) (string, string) {
	t.Helper()
	switch name {
	case "P", "PF", "PN", "CATEGORY":
		if api != "9" && name != "P" {
			return "Ditto", "permission"
		}
		if api == "7" {
			return "No2", "permission"
		}
		return "No1", "permission"
	case "ROOT", "EROOT", "SYSROOT", "ESYSROOT", "BROOT", "EBUILD_PHASE", "EBUILD_PHASE_FUNC", "MERGE_TYPE":
		return "No", "permission"
	case "D":
		if api != "9" {
			return "No", "permission"
		}
	case "D (continued)":
		if api == "9" {
			return "No7", "permission"
		}
	case "ED":
		// checkVariableEvents compares ED with D + EPREFIX in each
		// applicable phase. ED follows the two separate D scopes.
		return "See D", "observed"
	}
	if len(values) < 2 || len(slices.Compact(slices.Clone(values))) != 1 {
		t.Fatalf("%s inconsistent across phases: %q", name, values)
	}
	return "Yes", "observed"
}

func TestPMSVariableTable(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			table := "11.1"
			if api == "9" {
				table = "11.2"
			}
			phases, values := map[string][]string{}, map[string][]string{}
			for _, tc := range pmscheck.PhaseVariableCases(api) {
				tc.Inaccessible = append(slices.Clone(tc.Inaccessible), "AA", "KV", "PORTDIR", "ECLASSDIR")
				r, want := variableRequest(t, tc, true)
				r.Phases = []string{want["EBUILD_PHASE_FUNC"]}
				if err := r.preparePrefixImage(); err != nil {
					t.Fatal(err)
				}
				got := checkVariableEvents(t, tc, want, runPhaseStateSequence(t, r, false, r.Phases...))
				for _, name := range slices.Concat(tc.Exported, tc.ShellOnly) {
					v, ok := got[name]
					if !ok {
						t.Fatalf("%s missing %s", tc.Phase, name)
					}
					// The phase fixtures live under separate disposable directories.
					v = strings.ReplaceAll(v, r.BuildDir, "<build>")
					if name == "D" && strings.HasPrefix(tc.Phase, "pkg_") {
						name = "D (continued)"
					}
					phases[name] = append(phases[name], tc.Phase)
					values[name] = append(values[name], v)
				}
			}
			for name, ps := range phases {
				tabletest.Observe(t, api, table, name, "Legal in", phaseScope(t, api, name, ps), "observed")
				if name == "T" || name == "TMPDIR" || name == "HOME" {
					continue
				} // ConnectedVariables
				value, kind := variableConsistency(t, api, name, values[name])
				tabletest.Observe(t, api, table, name, "Consistent?", value, kind)
			}
			for _, key := range strings.Fields("MERGE_TYPE REPLACING_VERSIONS REPLACED_BY_VERSION EBUILD_PHASE_FUNC SYSROOT BROOT EPREFIX EROOT ED ESYSROOT") {
				tabletest.Feature(t, api, key+"?", tabletest.Yes(len(phases[key]) > 0))
			}
			// The shell and child probes above require these names to be
			// absent. Their historical scope and consistency rows are inert.
			aa, legal := "AA2", "Ditto"
			if api == "7" {
				aa = "AA3"
			}
			if api == "9" {
				legal = "src_*, pkg_nofetch"
			}
			for _, removed := range [][3]string{{aa, legal, "Yes"}, {"KV", "All", "Yes"}, {"PORTDIR", "src_*", "No"}, {"ECLASSDIR", "src_*", "No"}, {"DESTTREE", "src_install", "No"}, {"INSDESTTREE", "src_install", "No"}} {
				name := removed[0]
				tabletest.Feature(t, api, strings.TrimRight(name, "23")+"?", "No")
				tabletest.Observe(t, api, table, name, "Legal in", removed[1], "inactive")
				tabletest.Observe(t, api, table, name, "Consistent?", removed[2], "inactive")
			}
			for _, pair := range []string{"ROOT, EROOT", "D, ED"} {
				for _, key := range strings.Split(pair, ", ") {
					for _, v := range values[key] {
						if strings.HasSuffix(v, "/") {
							t.Errorf("%s: %q", key, v)
						}
					}
				}
				tabletest.Feature(t, api, pair, "never")
			}
			tabletest.Feature(t, api, "Supports offset-prefix?", tabletest.Yes(values["EROOT"][0] == "/target/opt/gentoo"))
		})
	}
}
