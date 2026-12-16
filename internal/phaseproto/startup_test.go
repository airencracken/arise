package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSWorkerStartup(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"metadata", "phase", "unset", "snapshot", "compat", "batch", "split"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "pkg_prerm() { die sourced_ebuild; }")
				switch mode {
				case "metadata", "phase", "unset":
					// Instrument the point immediately before the first assignment.
					// This fixture bypasses the independent ebuild header parser.
					probe := "[[ ! -v EAPI || $EAPI == " + api + " ]] || die stale_EAPI"
					r.ID, r.Command, r.Phase = "startup", "run_phase", "pkg_setup"
					r.Env = map[string]string{"EAPI": "999"}
					if mode == "metadata" {
						r.Command, r.Phase = "evaluate_metadata", ""
						probe = "[[ ! -v EAPI || $EAPI == 0 ]] || die stale_metadata_EAPI"
					}
					if mode == "unset" {
						r.Env = map[string]string{"ENV_UNSET": "DROP_ONE\t DROP_TWO\nDROP_THREE", "DROP_ONE": "a", "DROP_TWO": "b", "DROP_THREE": "c", "DROP_ONE_MORE": "keep", "GLOBIGNORE": "*", "GZIP": "bad"}
						probe = `[[ ! -v DROP_ONE && ! -v DROP_TWO && ! -v DROP_THREE && ! -v GZIP && ! -v GLOBIGNORE && $DROP_ONE_MORE == keep ]] || die initial_unset`
					}
					body := probe + "\nEAPI=" + api + "\nSLOT=0\nDESCRIPTION=test\npkg_setup() { :; }\n"
					if err := os.WriteFile(r.Ebuild, []byte(body), 0644); err != nil {
						t.Fatal(err)
					}
					cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker)
					if events, err := runWorkerCommand(cmd, r); err != nil {
						t.Fatalf("startup: %v %v", err, events)
					}
				case "snapshot", "compat":
					body := "EAPI=" + api + "\nexport ORDINARY=retained\n"
					if mode == "snapshot" {
						body += `export GZIP=old BZIP=old BZIP2=old CDPATH=old GREP_OPTIONS=old GREP_COLOR=old GLOBIGNORE=old
pkg_prerm() {
	local name
	for name in GZIP BZIP BZIP2 CDPATH GREP_OPTIONS GREP_COLOR GLOBIGNORE; do
		[[ ! -v $name ]] || die "stale $name"
	done
	[[ $(printenv ORDINARY) == retained ]] || die lost_export
}`
					} else {
						body += "export BASH_COMPAT=4.1\npkg_prerm() { check_compat; }\n" + compatibilityProbe(api)
					}
					r.Environment = filepath.Join(r.TempDir, "installed")
					if err := os.WriteFile(r.Environment, []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
					runPhaseStateSequence(t, r, true, "pkg_prerm")
				case "batch", "split":
					r = phaseStateRequestForEAPI(t, api, compatibilityProbe(api)+`
pkg_setup() {
	check_compat
	export ORDINARY=retained
	export BASH_COMPAT=4.1
}
src_unpack() {
	check_compat
	[[ $(printenv ORDINARY) == retained ]] || die lost_export
}`)
					runPhaseStateSequence(t, r, mode == "split", "pkg_setup", "src_unpack")
				}
			})
		}
	}
}

func compatibilityProbe(api string) string {
	return strings.ReplaceAll(`
check_compat() {
	[[ $BASH_COMPAT == LEVEL ]] || die "stale compatibility $BASH_COMPAT"
	[[ ! $(declare -p BASH_COMPAT) =~ ^declare\ -[^[:space:]]*x ]] || die exported_compat
	printenv BASH_COMPAT >/dev/null && die child_compat
	return 0
}
`, "LEVEL", map[string]string{"7": "4.2", "8": "5.0", "9": "5.3"}[api])
}

// A line in a value can look exactly like another variable declaration.
// Retain the complete value, its export attribute and real arrays together.
func TestPMSMultilineState(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `
pkg_setup() {
	export PHASE_TEXT=$'alpha\ndeclare -x DECOY="not a variable"\nomega\n'
	PHASE_LINES=([1]="$PHASE_TEXT" [3]=$'other\nline')
	declare -gA PHASE_LABELS
	PHASE_LABELS[value]="$PHASE_TEXT"
	phase_proof() { printf kept; }
	export -f phase_proof
	phase_trace() { :; }
	declare -ft phase_trace
	readonly PHASE_KEEP=$'a\nb'
}
src_unpack() {
	[[ $(declare -F) == *"declare -ft phase_trace"* ]] || die 'lost function trace'
	[[ $(declare -Fx) == *"declare -fx phase_proof"* && $(phase_proof) == kept ]] || die 'lost exported function'
	[[ ! -v DECOY && $PHASE_TEXT == $'alpha\ndeclare -x DECOY="not a variable"\nomega\n' ]] || die 'broken scalar'
	[[ $(printenv PHASE_TEXT) == "${PHASE_TEXT%$'\n'}" ]] || die 'lost multiline export'
	[[ ${PHASE_LINES[1]} == "$PHASE_TEXT" && ${PHASE_LINES[3]} == $'other\nline' ]] || die 'broken indexed array'
	[[ ${PHASE_LABELS[value]} == "$PHASE_TEXT" && $PHASE_KEEP == $'a\nb' ]] || die 'broken associative array or constant'
}
`)
			runPhaseStateSequence(t, r, true, "pkg_setup", "src_unpack")
		})
	}
}

// PMS 11.2. Tool and session prefixes can also start ordinary variable
// names. Compare a single shell with successive saved environments.
func TestPMSPackageState(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"batch", "split"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `
pkg_setup() {
	local LOCAL_ONLY=here
	export SSH_SUPPORTED_FORMATS="one two" XDG_CONFIG_FORMAT=ini
	XDG_DATA_LAYOUT=tree
	CCACHE_TESTS=(one "two words")
	export DISTCC_HELPERS=enabled
	export SSH_CLIENT="runtime-$SSH_VENDOR_SETTING" CCACHE_DIR="runtime-$SSH_VENDOR_SETTING" XDG_DATA_HOME="runtime-$SSH_VENDOR_SETTING" DISTCC_HOSTS="runtime-$SSH_VENDOR_SETTING"
}
src_unpack() {
	[[ ! -v LOCAL_ONLY ]] || die "leaked local"
	[[ $(printenv SSH_SUPPORTED_FORMATS) == "one two" && $(printenv XDG_CONFIG_FORMAT) == ini ]] || die "lost export"
	[[ $XDG_DATA_LAYOUT == tree && ${CCACHE_TESTS[1]} == "two words" ]] || die "lost package state"
	[[ $(printenv DISTCC_HELPERS) == enabled ]] || die "lost tool export"
	SSH_SUPPORTED_FORMATS=three
	unset XDG_DATA_LAYOUT
	mkdir -p "$S" || die
}
src_prepare() {
	[[ $(printenv SSH_SUPPORTED_FORMATS) == three && ! -v XDG_DATA_LAYOUT ]] || die "stale state"
}
`)
				r.Env = map[string]string{
					"SSH_AUTH_SOCK": "ambient-sentinel", "SSH_VENDOR_SETTING": "ambient-sentinel",
					"XDG_CONFIG_HOME": "ambient-sentinel", "XDG_DATA_ROOT": "ambient-sentinel",
					"DISTCC_HOSTS": "ambient-sentinel", "CCACHE_SECRET": "ambient-sentinel",
				}
				runPhaseStateSequence(t, r, mode == "split", "pkg_setup", "src_unpack", "src_prepare")
				if mode == "split" {
					data, err := os.ReadFile(filepath.Join(r.TempDir, "phase.environment"))
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(data), "ambient-sentinel") {
						t.Fatal("saved ambient tool or session configuration")
					}
				}
			})
		}
	}
}

// Run the portable comparison recipe verbatim apart from the EAPI line.
func TestPackageStateComparison(t *testing.T) {
	data, err := os.ReadFile("testdata/state-probe-1.ebuild")
	if err != nil {
		t.Fatal(err)
	}
	body, ok := strings.CutPrefix(string(data), "EAPI=7\n")
	if !ok {
		t.Fatal("missing EAPI header")
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, body)
			runPhaseStateSequence(t, r, true, "pkg_setup", "src_unpack")
			raw, err := os.ReadFile(filepath.Join(r.TempDir, "state.result"))
			if err != nil {
				t.Fatal(err)
			}
			var want strings.Builder
			for _, name := range []string{"PROBE_LAYOUT", "SSH_SUPPORTED_FORMATS", "XDG_DATA_LAYOUT", "XDG_CONFIG_FORMAT", "DISTCC_HELPERS", "CCACHE_TESTS"} {
				want.WriteString(name + "|invariant data|invariant data\n")
			}
			if string(raw) != want.String() {
				t.Fatalf("state after restarting the worker:\n%s", raw)
			}
		})
	}
}
