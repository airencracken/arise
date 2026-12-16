//go:build live_portage

package phaseproto

import (
	"bytes"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Report differences against explicit examples. Keep the references out of
// the worker and isolate each invocation so an error cannot hide later calls.
func TestCompareListVersion(t *testing.T) {
	for _, ref := range []struct{ name, locate, setup string }{
		{"Portage", "from portage.const import PORTAGE_BIN_PATH; print(PORTAGE_BIN_PATH)", `
PORTAGE_BIN_PATH=$1
source "$1/isolated-functions.sh" && source "$1/phase-helpers.sh" || exit 2`},
		{"pkgcore", "from pkgcore.const import EBD_PATH; print(EBD_PATH)", `
PKGCORE_EBD_PATH=$1
PKGCORE_IUSE_EFFECTIVE='^(foo|Foo|prefix|suffix)$'
source "$1/isolated-functions.bash" && source "$1/eapi/depend.bash" || exit 2
for ((i=0; i<=EAPI; i++)); do
	for file in "$1/eapi/$i/"{global,phase}.bash; do
		if [[ -f $file ]]; then source "$file" || exit 2; fi
	done
done`},
	} {
		t.Run(ref.name, func(t *testing.T) {
			dir, err := exec.CommandContext(t.Context(), "python3", "-B", "-c", ref.locate).Output()
			if err != nil {
				t.Fatalf("locate %s: %v", ref.name, err)
			}
			for _, api := range []string{"7", "8", "9"} {
				t.Run(api, func(t *testing.T) {
					script, examples := referenceExamples(ref.setup)
					cmd := exec.CommandContext(t.Context(), "bash", "--norc", "--noprofile", "-s", "--", strings.TrimSpace(string(dir)))
					cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "EBUILD_PHASE=setup", "EAPI=" + api, "PV=1", "PVR=1", "IUSE=foo Foo prefix suffix"}
					cmd.Stdin = strings.NewReader(script)
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					out, err := cmd.Output()
					if err != nil {
						t.Fatalf("reference setup: %v: %.500s", err, stderr.String())
					}
					fields := strings.Split(string(out), "\x00")
					if len(fields) != len(examples)*2+1 || fields[len(fields)-1] != "" {
						t.Fatalf("incomplete reference results: %.300q: %.300s", out, stderr.String())
					}
					var different int
					for i, ex := range examples {
						got, code := fields[2*i], fields[2*i+1]
						if code == "127" || code == "126" {
							t.Fatalf("missing helper for %s", ex.call)
						}
						// The configure helpers specify their text, not an exit code.
						textOnly := strings.HasPrefix(ex.call, "use_enable ") || strings.HasPrefix(ex.call, "use_with ")
						if got != ex.stdout || (!textOnly && code != fmt.Sprint(ex.status)) {
							different++
							t.Logf("%s: output %q status %s, expected output %q status %d (text only %t)", ex.call, got, code, ex.stdout, ex.status, textOnly)
						}
					}
					if stderr.Len() > 0 {
						t.Logf("diagnostics: %.500s", stderr.String())
					}
					t.Logf("%d examples, %d differences", len(examples), different)
				})
			}
		})
	}
}

func referenceExamples(setup string) (string, []helperExample) {
	var script strings.Builder
	script.WriteString(setup)
	script.WriteString(`
die() { exit 42; }
for helper in has use usev usex use_with use_enable ver_cut ver_rs ver_test; do
	declare -F "$helper" >/dev/null || exit 2
done
`)
	var examples []helperExample
	for _, group := range []map[string][]helperExample{listExamples(), versionExamples()} {
		var modes []string
		for mode := range group {
			modes = append(modes, mode)
		}
		slices.Sort(modes)
		for _, mode := range modes {
			script.WriteString("probe() {\n" + exampleSetup(mode))
			for _, ex := range group[mode] {
				script.WriteString("( " + ex.call + " )\nprintf '\\0%d\\0' \"$?\"\n")
				examples = append(examples, ex)
			}
			script.WriteString("}\n( probe ) || exit 2\n")
		}
	}
	return script.String(), examples
}
