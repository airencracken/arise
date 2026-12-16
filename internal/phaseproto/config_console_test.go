package phaseproto

import (
	"os"
	"strings"
	"testing"
)

func TestPMSConfigConsole(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, eapi, `
if read -r stray; then die 'global scope received input'; fi
pkg_config() {
	IFS= read -r reply || die 'missing input'
	[[ $reply == allow ]] || die 'unexpected reply'
	echo '{"required_use":"spoof"}'
	die 'explicit failure'
}`)
			r.ID, r.Command, r.Phase = "config-console", "run_phase", "pkg_config"
			r.Policy.Configured = true
			input, err := os.CreateTemp(t.TempDir(), "stdin")
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			if _, err := input.WriteAt([]byte("allow\n"), 0); err != nil {
				t.Fatal(err)
			}
			output, err := os.CreateTemp(t.TempDir(), "output")
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			opts := WorkerOptions{Isolation: IsolationPortage, Console: &ConfigConsole{Input: input, Output: output, Error: output}}
			for _, phase := range []string{"pkg_info", "pkg_postinst", "src_install"} {
				other := r
				other.Phase = phase
				if _, err := RunBashWorkerWithOptions(t.Context(), other, opts); err == nil || !strings.Contains(err.Error(), "standalone pkg_config") {
					t.Fatalf("%s console: %v", phase, err)
				}
			}
			batch := r
			batch.Command, batch.Phase, batch.Phases = "run_phases", "", []string{"pkg_config", "pkg_info"}
			if _, err := RunBashWorkerWithOptions(t.Context(), batch, opts); err == nil || !strings.Contains(err.Error(), "standalone pkg_config") {
				t.Fatalf("batch console: %v", err)
			}
			events, err := RunBashWorkerWithOptions(t.Context(), r, opts)
			got, readErr := os.ReadFile(output.Name())
			if err == nil || readErr != nil || string(got) != "{\"required_use\":\"spoof\"}\nexplicit failure\n" {
				t.Fatalf("worker: %v, console: %q, %v", err, got, readErr)
			}
			for _, event := range events {
				if strings.Contains(event.Message, "spoof") || strings.Contains(event.Message, "explicit failure") {
					t.Fatalf("console leaked into events: %+v", event)
				}
			}
		})
	}
}
