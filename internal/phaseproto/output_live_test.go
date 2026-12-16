//go:build live_portage

package phaseproto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// PMS 12.3.5. Compare the same calls in an Arise phase and the installed
// reference helpers. Decorations are implementation-specific, so check for
// the payload within stderr. Report peer differences separately from errors
// that prevent running the comparison.
func TestCompareOutput(t *testing.T) {
	probes := []struct {
		name, script, payload string
		status                int
	}{
		{"plain", `einfo 'plain message'`, "plain message", 0},
		{"tab", `ewarn 'before\tafter'`, "before\tafter", 0},
		{"literal", `eqawarn 'left\123right'`, `left\123right`, 0},
		{"octal", `elog 'left\0123right'`, "leftSright", 0},
		{"nul", `eerror 'left\0right'`, "left\x00right", 0},
		{"separator", `local IFS=:
einfon first second`, "first second", 0},
		{"stop", `einfo 'keep\cdiscard'`, "keep", 0},
		{"success", `ebegin checking
eend 0 ignored`, "ok", 0},
		{"failure", `ebegin checking
eend 17 'bad input'`, "bad input", 17},
	}
	var script strings.Builder
	for _, p := range probes {
		fmt.Fprintf(&script, "probe() {\n%s\n}\nprobe > \"$T/%s.out\" 2> \"$T/%s.err\"\nprintf '%%d' \"$?\" > \"$T/%s.status\" || return 125\n", p.script, p.name, p.name, p.name)
	}
	for _, ref := range []struct{ name, locate, source string }{
		{"Arise", "", ""},
		{"Portage", "from portage.const import PORTAGE_BIN_PATH; print(PORTAGE_BIN_PATH)", `PORTAGE_BIN_PATH=$1
source "$1/isolated-functions.sh" || exit 1`},
		{"pkgcore", "from pkgcore.const import EBD_PATH; print(EBD_PATH)", `source "$1/isolated-functions.bash" && source "$1/eapi/depend.bash" || exit 1`},
	} {
		for _, api := range []string{"7", "8", "9"} {
			t.Run(ref.name+"/"+api, func(t *testing.T) {
				body := "pkg_setup() {\n" + script.String() + "}\n"
				r := phaseStateRequestForEAPI(t, api, body)
				if err := os.Mkdir(filepath.Join(r.TempDir, "logging"), 0755); err != nil {
					t.Fatal(err)
				}
				if ref.name == "Arise" {
					runPhaseStateSequence(t, r, false, "pkg_setup")
				} else {
					path, err := exec.CommandContext(t.Context(), "python3", "-B", "-c", ref.locate).Output()
					if err != nil {
						t.Fatalf("locate helpers: %v", err)
					}
					cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-s", "--", strings.TrimSpace(string(path)))
					cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "EAPI=" + api, "NOCOLOR=true", "EBUILD_PHASE=setup", "T=" + r.TempDir}
					cmd.Stdin = strings.NewReader(ref.source + "\n" + body + "pkg_setup\n")
					if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
						t.Fatalf("helper setup: %v, %q", err, out)
					}
				}
				read := func(name string) string {
					t.Helper()
					data, err := os.ReadFile(filepath.Join(r.TempDir, name))
					if err != nil {
						t.Fatal(err)
					}
					return string(data)
				}
				matched := 0
				for _, p := range probes {
					out, errout, status := read(p.name+".out"), read(p.name+".err"), read(p.name+".status")
					ok := strings.Contains(errout, p.payload) && out == "" && status == fmt.Sprint(p.status)
					switch p.name {
					case "stop":
						ok = ok && !strings.Contains(errout, "discard") && !strings.HasSuffix(errout, "\n")
					case "separator":
						ok = ok && !strings.HasSuffix(errout, "\n")
					case "success":
						ok = ok && !strings.Contains(errout, "ignored")
					}
					if ok {
						matched++
						continue
					}
					t.Logf("%s stdout=%q stderr=%q status=%q", p.name, out, errout, status)
					if ref.name == "Arise" || p.name == "plain" || status == "127" || status == "126" {
						t.Errorf("%s: unexpected result", p.name)
					}
				}
				t.Logf("matched %d of %d output probes", matched, len(probes))
			})
		}
	}
}
