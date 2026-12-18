package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// PMS 12.3.3. Narrow only the fixture's policy, since Gentoo normally
// allows reading / and writing /tmp. Exercise real child processes.
func TestPMSSandboxCommands(t *testing.T) {
	if _, err := exec.LookPath("sandbox"); err != nil {
		t.Skip("Gentoo sandbox unavailable")
	}
	const setup = `# Ordinary globals must not interfere with any policy update.
readonly variable=untouched path=untouched
src_install() {
	local input="$WORKDIR/input file" output="$WORKDIR/output file"
	local -x SANDBOX_WRITE="$T:/dev/null" SANDBOX_PREDICT="$T"
	local -x SANDBOX_READ="/bin:/usr:/lib:/lib64:/etc:/proc:/dev:$T:$S"
`
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct{ name, denied, body string }{
				{"read-control", "input file", `cat "$input" >/dev/null && die "unexpected read"`},
				{"write-control", "output file", `touch "$output" && die "unexpected write"`},
				{"addread", "", `addread "$input" || die
	[[ $(cat "$input") == original ]] || die "read denied"`},
				{"addwrite", "", `addwrite "$output" || die
	touch "$output" || die "write denied"`},
				{"addpredict", "", `addpredict "$output" || die
	touch "$output" 2>/dev/null && die "predicted write succeeded"`},
				{"adddeny", "input file", `addread "$input" || die
	[[ $(cat "$input") == original ]] || die "read already denied"
	adddeny "$input" || die
	cat "$input" >/dev/null && die "denied read succeeded"`},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := stagedBuild(t, api, setup+tc.body+`
	printf done > "$T/done"
}`)
					writeBuildFile(t, filepath.Join(r.WorkDir, "input file"), "original", 0644)
					r.ID, r.Command, r.Phase = "sandbox-probe", "run_phase", "src_install"
					// This raw request bypasses ApplyPackagePolicy. Allow the
					// worker to create its sequence file in T even outside /tmp.
					// Leave WORKDIR under the controls exercised above.
					r.Env = map[string]string{"SANDBOX_WRITE": r.TempDir}
					events, err := RunBashWorker(t.Context(), r)
					if tc.denied != "" {
						if err == nil || !strings.Contains(err.Error(), filepath.Join(r.WorkDir, tc.denied)) {
							t.Fatalf("missing violation for %s: %v %+v", tc.denied, err, events)
						}
					} else if err != nil {
						t.Fatalf("%s: %v %+v", tc.name, err, events)
					}
					checkBuildFile(t, filepath.Join(r.TempDir, "done"), "done")
					output := filepath.Join(r.WorkDir, "output file")
					if tc.name == "addwrite" {
						checkBuildFile(t, output, "")
					} else if _, err := os.Lstat(output); !os.IsNotExist(err) {
						t.Errorf("%s: output file present (%v)", tc.name, err)
					}
				})
			}
		})
	}
}
