package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// The phase must abort before its next command, snapshot or successor.
func checkFatalCommand(t *testing.T, api, command, want string, metadata bool) {
	t.Helper()
	body := command + `
printf leaked > "$T/continued"`
	if !metadata {
		body = "src_install() {\n" + body + `
}
pkg_preinst() { printf leaked > "$T/preinst"; }`
	}
	r := stagedBuild(t, api, body)
	r.ID, r.Command, r.Phases = "fatal", "run_phases", []string{"src_install", "pkg_preinst"}
	r.SaveEnvironment = filepath.Join(r.TempDir, "snapshot")
	if metadata {
		r.Command, r.Phases, r.SaveEnvironment = "evaluate_metadata", nil, ""
	}
	events, err := runConstraintWorker(t, r)
	if err == nil || !strings.Contains(eventText(events), want) {
		t.Errorf("missing fatal diagnostic %q: %v %+v", want, err, events)
	}
	if len(events) == 0 || events[len(events)-1].Kind != "result" || events[len(events)-1].ExitCode == nil || *events[len(events)-1].ExitCode == 0 {
		t.Errorf("missing failure result: %+v", events)
	}
	for _, name := range []string{"continued", "preinst", "snapshot"} {
		if _, err := os.Lstat(filepath.Join(r.TempDir, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists after %s: %v", name, command, err)
		}
	}
}

func TestPMSErrorCommands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct{ name, command, message string }{
				{"direct", "die stop-now", "stop-now"},
				{"plain", "nonfatal die stop-now", "stop-now"},
				{"outside", "die -n stop-now", "stop-now"},
				{"subshell", "(die stop-now) || :", "stop-now"},
				{"capture", `local ignored=$(die stop-now)`, "stop-now"},
				{"nested", `( (die stop-now) ) || :`, "stop-now"},
				{"pipe", "die stop-now | cat", "stop-now"},
				{"process", "cat < <(die stop-now)", "stop-now"},
				{"helper", "(doins missing-input) || :", "doins"},
				{"xargs", "printf 'missing-input\\n' | xargs doins || :", "doins"},
				{"metadata", `ignored=$(die stop-now) || :`, "stop-now"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					checkFatalCommand(t, api, tc.command, tc.message, tc.name == "metadata")
					switch tc.name {
					case "helper":
						tabletest.Feature(t, api, "Command failure behaviour", "Aborts")
					case "subshell":
						key := "work in subshell?"
						if api == "9" {
							key = "die works in subshell?"
						}
						tabletest.Feature(t, api, key, "Yes")
					}
				})
			}
			t.Run("nonfatal", func(t *testing.T) {
				r := stagedBuild(t, api, `
attempt() {
	[[ $# == 3 && $1 == "argument one" && -z $2 && $3 == '*' ]] || die "changed arguments"
	die -n "recoverable $1"
}
src_install() {
	nonfatal attempt "argument one" "" '*' && die "accepted failure"
	nonfatal die -n "recoverable direct" && die "accepted direct failure"
	[[ -z ${PORTAGE_NONFATAL-} ]] || die "nonfatal leaked"
	printf recovered > "$T/result"
}`)
				r.ID, r.Command, r.Phase = "recover", "run_phase", "src_install"
				events, err := runConstraintWorker(t, r)
				log := eventText(events)
				if err != nil || !strings.Contains(log, "recoverable argument one") || !strings.Contains(log, "recoverable direct") {
					t.Fatalf("nonfatal diagnostic: %v %+v", err, events)
				}
				checkBuildFile(t, filepath.Join(r.TempDir, "result"), "recovered")
				key := "support -n?"
				if api == "9" {
					key = "Supports die -n?"
				}
				tabletest.Feature(t, api, key, "Yes")
				tabletest.Feature(t, api, "Supports nonfatal?", "Yes")
			})
		})
	}
}

func TestPMSPipeline(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			if api != "9" {
				t.Run("unavailable", func(t *testing.T) {
					r := stagedBuild(t, api, `
declare -F pipestatus >/dev/null && die "pipestatus at global scope"
src_install() {
	declare -F pipestatus >/dev/null && die "pipestatus before EAPI 9"
	true | true
	assert "successful pipe"
}`)
					runPhaseStateSequence(t, r, false, "src_install")
				})
				t.Run("backport", func(t *testing.T) {
					r := stagedBuild(t, api, `inherit backport
check_helpers() {
	[[ $(pipestatus) == my-status ]] || die "lost pipestatus"
	[[ $(edo) == my-edo ]] || die "lost edo"
	[[ $(ver_replacing) == my-version ]] || die "lost ver_replacing"
}
src_compile() { check_helpers; }
src_install() { check_helpers; }`)
					r.EclassDirs = []string{r.BuildDir}
					writeBuildFile(t, filepath.Join(r.BuildDir, "backport.eclass"), `
pipestatus() { printf my-status; }
edo() { printf my-edo; }
ver_replacing() { printf my-version; }
`, 0644)
					runPhaseStateSequence(t, r, true, "src_compile", "src_install")
				})
				t.Run("assert", func(t *testing.T) {
					checkFatalCommand(t, api, "true | false | true\nassert -n broken-pipe", "broken-pipe", false)
				})
				t.Run("wrapped", func(t *testing.T) {
					r := stagedBuild(t, api, `
probe() {
	false | true
	assert -n "broken pipe"
}
src_install() {
	nonfatal probe && die "lost earlier failure"
	false | true
	nonfatal assert -n "previous failure" && die "lost preceding pipeline"
	true | true
	nonfatal assert -n "success" || die "rejected good pipeline"
}`)
					runPhaseStateSequence(t, r, false, "src_install")
				})
				return
			}
			for _, tc := range []struct{ name, before, args, want, code string }{
				{"last", "(exit 4) | (exit 19) | true", "", "", "19"},
				{"spacing", "local IFS=:\n(exit 6) | true | (exit 9) | true", "-v", "6 0 9 0\n", "9"},
				{"success", "true | true | true", "-v", "0 0 0\n", "0"},
				{"single", "(exit 123)", "-v", "123\n", "123"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := stagedBuild(t, api, "src_install() {\n"+tc.before+"\npipestatus "+tc.args+` > "$T/statuses"
	printf '%s' "$?" > "$T/code"
}`)
					runPhaseStateSequence(t, r, false, "src_install")
					checkBuildFile(t, filepath.Join(r.TempDir, "statuses"), tc.want)
					checkBuildFile(t, filepath.Join(r.TempDir, "code"), tc.code)
					if tc.name == "last" {
						tabletest.Feature(t, api, "Supports pipestatus?", "Yes")
					}
				})
			}
		})
	}
}
