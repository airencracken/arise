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

// Generate the expected output independently of all three implementations.
// The real pipeline must immediately precede the helper in each shell.
func pipelineProbes() (string, string) {
	var script, want strings.Builder
	for mode, args := range []string{"", " -v", " -v"} {
		if mode == 2 {
			script.WriteString("local IFS=:\n")
		}
		var visit func([]string, int)
		visit = func(values []string, last int) {
			for _, status := range []int{0, 1, 17, 255} {
				vector := append(values, fmt.Sprint(status))
				code := last
				if status != 0 {
					code = status
				}
				fmt.Fprintf(&script, "(exit %s)\npipestatus%s\n", strings.Join(vector, ") | (exit "), args)
				script.WriteString("printf '@%d\\n' \"$?\"\n")
				if args != "" {
					fmt.Fprintln(&want, strings.Join(vector, " "))
				}
				fmt.Fprintf(&want, "@%d\n", code)
				if len(vector) < 4 {
					visit(vector, code)
				}
			}
		}
		visit(nil, 0)
	}
	return script.String(), want.String()
}

func TestComparePipestatus(t *testing.T) {
	probes, want := pipelineProbes()
	check := func(t *testing.T, got []byte) {
		t.Helper()
		if string(got) == want {
			t.Logf("matched %d pipelines", strings.Count(want, "@"))
			return
		}
		lines := strings.Split(string(got), "\n")
		for i, expected := range strings.Split(want, "\n") {
			if i >= len(lines) {
				t.Fatalf("missing output at line %d", i+1)
			}
			if lines[i] != expected {
				t.Fatalf("line %d: got %q, want %q", i+1, lines[i], expected)
			}
		}
		t.Fatal("unexpected trailing output")
	}
	t.Run("Arise", func(t *testing.T) {
		r := phaseStateRequestForEAPI(t, "9", "pkg_setup() {\n"+probes+"} > \"$T/results\"")
		runPhaseStateSequence(t, r, false, "pkg_setup")
		got, err := os.ReadFile(filepath.Join(r.TempDir, "results"))
		if err != nil {
			t.Fatal(err)
		}
		check(t, got)
	})
	for _, ref := range []struct{ name, locate, source string }{
		{"Portage", "from portage.const import PORTAGE_BIN_PATH; print(PORTAGE_BIN_PATH)", `
contains_word() { return 1; }
source "$1/eapi.sh" && source "$1/phase-helpers.sh" || exit 2`},
		{"pkgcore", "from pkgcore.const import EBD_PATH; print(EBD_PATH)", `
source "$1/eapi/9/global.bash" || exit 2`},
	} {
		t.Run(ref.name, func(t *testing.T) {
			dir, err := exec.CommandContext(t.Context(), "python3", "-B", "-c", ref.locate).Output()
			if err != nil {
				t.Fatalf("cannot locate installed %s helpers: %v", ref.name, err)
			}
			cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-s", "--", strings.TrimSpace(string(dir)))
			cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "EAPI=9"}
			cmd.Stdin = strings.NewReader("die() { exit 2; }\n" + ref.source + "\nprobe() {\n" + probes + "}\nprobe\n")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("helper probe: %v: %.250s", err, out)
			}
			check(t, out)
		})
	}
}
