//go:build live_portage

package phaseproto

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This differential check is independent of the expected relations in
// TestPMSVersionHelpers. Keep the reference scripts outside the worker.
func TestLiveVersionHelpersMatchPortage(t *testing.T) {
	bin, err := exec.Command("portageq", "envvar", "PORTAGE_BIN_PATH").Output()
	if err != nil {
		if os.Getenv("ARISE_REQUIRE_PHASE_CONTRACT") == "1" {
			t.Fatal(err)
		}
		t.Skipf("Portage reference unavailable: %v", err)
	}
	const reference = `
EAPI=$1
die() { echo "$*" >&2; exit 2; }
source "$2/eapi.sh" && source "$2/version-functions.sh" || exit 2
`
	const probes = `
local a b op v range
local -a versions=(1 01 1.0 1.000 1.0001 1.001 1.01 1.010 1.1 1.101 1.2 1.11 1.10a 1a 1b 1_alpha 1_alpha0 1_alpha0_pre 1_alpha_pre0 1_beta 1_pre 1_rc 1_rc1_p 1_p 1_p123 1-r0 1-r20 1-r100 1.1000000000000000000000 1.99999999999999999999)
for a in "${versions[@]}"; do
	for b in "${versions[@]}"; do
		for op in -eq -lt -gt -ge -ne -le; do
			ver_test "$a" "$op" "$b"
			printf '%s %s %s %d\n' "$a" "$op" "$b" "$?"
		done
	done
done
for v in 1 1.2-r3 2.0_abc1 1+ 1.2/ +A10.foo! abc -ab.1b-2 ___; do
	for range in 0 0- 1 2 1- 2- 1-2 3- 5 12 20-; do
		printf 'cut %s %s %s\n' "$v" "$range" "$(ver_cut "$range" "$v")"
		printf 'rs %s %s %s\n' "$v" "$range" "$(ver_rs "$range" / "$v")"
	done
done
`
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			command := exec.CommandContext(t.Context(), "bash", "--norc", "--noprofile", "-c", reference+"probe() {\n"+probes+"}\nprobe", "reference", eapi, strings.TrimSpace(string(bin)))
			command.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
			want, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("Portage helpers: %v: %.300s", err, want)
			}
			if n := bytes.Count(want, []byte("\n")); n != 5598 {
				t.Fatalf("reference produced %d lines: %.200s", n, want)
			}
			req := phaseStateRequestForEAPI(t, eapi, "pkg_setup() {\n"+probes+"} > \"$T/results\"")
			runPhaseStateSequence(t, req, false, "pkg_setup")
			got, err := os.ReadFile(filepath.Join(req.TempDir, "results"))
			if err != nil {
				t.Fatal(err)
			}
			actual, reference := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
			if len(actual) != len(reference) {
				t.Fatalf("worker returned %d lines, Portage %d", len(actual)-1, len(reference)-1)
			}
			for i, line := range reference {
				// PMS 12.3.14 requires an empty cut when there are no
				// components. Retain both observed strings in the report.
				if line == "cut ___ 0- ___" && actual[i] == "cut ___ 0- " {
					t.Logf("no components: Portage %q, worker %q", line, actual[i])
					continue
				}
				if line != actual[i] {
					t.Fatalf("Portage %q, worker %q", line, actual[i])
				}
			}
		})
	}
}
