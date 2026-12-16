package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Change the source after the request was planned. A final-value check
// alone cannot protect against a different header followed by a reset.
func TestPMSWorkerEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"valid", "future", "changed", "missing", "reassigned", "unset", "eclass"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				for _, command := range []string{"evaluate_metadata", "run_phase"} {
					r := phaseStateRequestForEAPI(t, api, "")
					r.ID, r.Command = "check", command
					if command == "run_phase" {
						r.Phase = "pkg_setup"
					}
					r.Policy = ExecutionPolicy{Configured: true}
					r.Env = map[string]string{"EAPI": "99"}
					header, tail := "EAPI="+api, ""
					switch mode {
					case "future":
						header = "EAPI=0" + api
						tail = "EAPI=" + api
					case "changed":
						header = "EAPI=" + map[string]string{"7": "8", "8": "9", "9": "7"}[api]
						tail = "EAPI=" + api
					case "missing":
						header = ": # no header"
						tail = "EAPI=" + api
					case "reassigned":
						tail = "EAPI=unknown"
					case "unset":
						tail = "unset EAPI"
					case "eclass":
						r.EclassDirs = []string{r.TempDir}
						if err := os.WriteFile(filepath.Join(r.TempDir, "bad.eclass"), []byte("EAPI=unknown\n"), 0644); err != nil {
							t.Fatal(err)
						}
						tail = "inherit bad"
					}
					body := "# comment\n\t\n" + header + "\n: > \"$T/sourced\"\n" + tail + "\nSLOT=0\npkg_setup() { : > \"$T/ran\"; }\n"
					if err := os.WriteFile(r.Ebuild, []byte(body), 0644); err != nil {
						t.Fatal(err)
					}
					events, err := RunBashWorker(t.Context(), r)
					if (err == nil) != (mode == "valid") {
						t.Errorf("%s: unexpected result %v %v", command, err, events)
					}
					before := mode == "future" || mode == "changed" || mode == "missing"
					if before && err != nil && !strings.Contains(err.Error(), "EAPI") {
						t.Errorf("wrong failure %v", err)
					}
					for path, want := range map[string]bool{"sourced": !before, "ran": command == "run_phase" && mode == "valid"} {
						_, e := os.Stat(filepath.Join(r.TempDir, path))
						if (e == nil) != want || e != nil && !os.IsNotExist(e) {
							t.Errorf("%s %s: %v, want present=%v", command, path, e, want)
						}
					}
				}
			})
		}
	}
}
