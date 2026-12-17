package phaseproto

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

// Use an external process to check the actual inherited environment. Log
// only the variables listed for this observation, including empty values.
func variableProbe(tc pmscheck.PhaseVariableCase) string {
	names := slices.Concat(tc.Exported, tc.ShellOnly, tc.Optional, tc.Inaccessible)
	body := fmt.Sprintf(`probe_variables() {
	local key item
	for key in %s; do
		if [[ -v $key ]]; then printf 'PMS_SHELL %%s=%%s\n' "$key" "${!key}"; fi
	done
	while IFS= read -r -d '' item; do
		case ${item%%%%=*} in
			%s) printf 'PMS_CHILD %%s\n' "$item" ;;
		esac
	done < <(env -0)
	printf 'PMS_OBSERVED\n'
}
`, strings.Join(names, " "), strings.Join(names, "|"))
	if tc.Phase == "global" {
		return body + "probe_variables\npkg_setup() { :; }\n"
	}
	return body + tc.Phase + "() { probe_variables; }\n"
}

func variableRequest(t *testing.T, tc pmscheck.PhaseVariableCase, prefix bool) (Request, map[string]string) {
	t.Helper()
	r := phaseStateRequestForEAPI(t, tc.EAPI, variableProbe(tc))
	r.HomeDir = filepath.Join(r.BuildDir, "home dir")
	dist := filepath.Join(r.BuildDir, "distfiles")
	for _, dir := range []string{r.HomeDir, dist, r.SourceDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	r.Env = map[string]string{"USE": "alpha beta", "DISTDIR": dist, "MERGE_TYPE": "source"}
	r.RootDir, r.SysrootDir, r.BrootDir = "/", "/", "/"
	phase := tc.Phase
	if phase == "global" {
		phase = "pkg_setup"
	}
	want := map[string]string{
		"P": "state-probe-1", "PN": "state-probe", "PF": "state-probe-1", "CATEGORY": "app-misc",
		"PV": "1", "PR": "r0", "PVR": "1", "A": "", "USE": "alpha beta",
		"FILESDIR": filepath.Join(r.BuildDir, "files"), "WORKDIR": r.WorkDir, "DISTDIR": dist, "S": r.SourceDir,
		"T": r.TempDir, "TMPDIR": r.TempDir, "HOME": r.HomeDir, "EPREFIX": "", "ROOT": "", "EROOT": "",
		"SYSROOT": "", "ESYSROOT": "", "BROOT": "", "D": r.ImageDir, "ED": r.ImageDir,
		"MERGE_TYPE": "source", "REPLACING_VERSIONS": "", "REPLACED_BY_VERSION": "",
		"EBUILD_PHASE_FUNC": phase, "EBUILD_PHASE": strings.SplitN(phase, "_", 2)[1],
	}
	if prefix {
		r.Package.PR, r.Package.PVR, r.Package.PF = "r2", "1-r2", "state-probe-1-r2"
		want["PR"], want["PVR"], want["PF"] = "r2", "1-r2", "state-probe-1-r2"
		r.RootDir, r.SysrootDir, r.BrootDir, r.EPrefix = "/target", "/sysroot", "/tools", "/opt/gentoo"
		want["ROOT"], want["EROOT"], want["EPREFIX"] = "/target", "/target/opt/gentoo", "/opt/gentoo"
		want["SYSROOT"], want["ESYSROOT"], want["BROOT"] = "/sysroot", "/sysroot", "/tools"
		if tc.EAPI == "7" {
			want["ESYSROOT"] = "/sysroot/opt/gentoo"
		}
		want["ED"] = r.ImageDir + "/opt/gentoo"
		r.Env["A"], want["A"] = "first.tar second.tar", "first.tar second.tar"
		if phase == "pkg_prerm" || phase == "pkg_postrm" {
			r.Env["REPLACED_BY_VERSION"], want["REPLACED_BY_VERSION"] = "4-r2", "4-r2"
		} else {
			r.Env["REPLACING_VERSIONS"], want["REPLACING_VERSIONS"] = "2-r1 3", "2-r1 3"
		}
	}
	return r, want
}

func checkVariableEvents(t *testing.T, tc pmscheck.PhaseVariableCase, want map[string]string, events []Event) map[string]string {
	t.Helper()
	shell, child := map[string]string{}, map[string]string{}
	observations := 0
	for _, ev := range events {
		if ev.Kind != "log" {
			continue
		}
		tag, entry, _ := strings.Cut(ev.Message, " ")
		name, value, _ := strings.Cut(entry, "=")
		switch tag {
		case "PMS_SHELL":
			shell[name] = value
		case "PMS_CHILD":
			child[name] = value
		case "PMS_OBSERVED":
			observations++
		}
	}
	if observations != 1 {
		t.Fatalf("observed %d times: %+v", observations, events)
	}
	for _, name := range slices.Concat(tc.Exported, tc.ShellOnly, tc.Optional, tc.Inaccessible) {
		v, defined := shell[name]
		cv, inherited := child[name]
		required := !slices.Contains(tc.Inaccessible, name) && (!slices.Contains(tc.Optional, name) || defined)
		exported := slices.Contains(tc.Exported, name) || (required && slices.Contains(tc.Optional, name) && tc.EAPI != "9")
		value, known := want[name]
		if defined != required || (defined && (!known || v != value)) || inherited != exported || (inherited && cv != value) {
			t.Errorf("%s shell=%q (set=%t), child=%q (set=%t), want %q (set=%t, exported=%t)", name, v, defined, cv, inherited, value, required, exported)
		}
	}
	return shell
}

func TestPMSPhaseVariables(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.PhaseVariableCases(api) {
			for _, mode := range []string{"native", "prefix"} {
				t.Run(api+"/"+tc.Phase+"/"+mode, func(t *testing.T) {
					t.Parallel()
					r, want := variableRequest(t, tc, mode == "prefix")
					r.Phases = []string{want["EBUILD_PHASE_FUNC"]}
					if err := r.preparePrefixImage(); err != nil {
						t.Fatal(err)
					}
					checkVariableEvents(t, tc, want, runPhaseStateSequence(t, r, false, want["EBUILD_PHASE_FUNC"]))
				})
			}
		}
	}
}

// A resumed source phase must use the active request's distfile list,
// even if a saved shell contains an older value or export attribute.
func TestPMSResumedVariables(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.PhaseVariableCases(api) {
			if tc.Phase != "src_unpack" {
				continue
			}
			for _, mode := range []string{"empty", "ordered"} {
				t.Run(api+"/"+mode, func(t *testing.T) {
					r, want := variableRequest(t, tc, mode == "ordered")
					r.EnvironmentOverlay = filepath.Join(r.TempDir, "saved")
					stale := "A=obsolete.tar\nexport -n A\n"
					if api == "9" {
						stale = "export A=obsolete.tar\n"
					}
					writeBuildFile(t, r.EnvironmentOverlay, "EAPI="+api+"\n"+stale+variableProbe(tc), 0600)
					checkVariableEvents(t, tc, want, runPhaseStateSequence(t, r, false, tc.Phase))
				})
			}
		}
	}
}
