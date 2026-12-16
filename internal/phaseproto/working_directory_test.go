package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSWorkingDirectory(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.WorkingDirectoryCases(api) {
			t.Run(api+"/"+tc.Name, func(t *testing.T) {
				t.Parallel()
				r := phaseStateRequestForEAPI(t, api, strings.TrimPrefix(tc.Ebuild, "EAPI="+api+"\n"))
				r.ID, r.Command, r.Phase = "cwd-"+tc.Name, "run_phase", tc.Phase
				r.Env = map[string]string{"A": tc.Archive, "FEATURES": "test"}
				if len(tc.Eclasses) > 0 {
					dir := t.TempDir()
					r.EclassDirs = []string{dir}
					for name, body := range tc.Eclasses {
						writeBuildFile(t, filepath.Join(dir, name+".eclass"), body, 0644)
					}
				}
				writeBuildFile(t, filepath.Join(r.WorkDir, "Makefile"), tc.Makefile, 0644)
				switch tc.Source {
				case "directory":
					if err := os.Mkdir(r.SourceDir, 0755); err != nil {
						t.Fatal(err)
					}
					writeBuildFile(t, filepath.Join(r.SourceDir, "Makefile"), tc.Makefile, 0644)
				case "file":
					writeBuildFile(t, r.SourceDir, "regular file", 0644)
				case "missing":
				default:
					t.Fatalf("unknown source fixture %q", tc.Source)
				}
				events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), r)
				var markers []string
				rejected := false
				for _, e := range events {
					if e.Kind != "log" {
						continue
					}
					if strings.HasPrefix(e.Message, "PMS_CWD ") {
						markers = append(markers, e.Message)
					}
					if e.Message == "source directory does not exist before "+tc.Phase+": "+r.SourceDir {
						rejected = true
					}
				}
				if tc.Want == "reject" {
					if err == nil || !rejected || len(markers) > 0 {
						t.Fatalf("expected directory rejection before entry, got %v %+v", err, events)
					}
					return
				}
				dir := map[string]string{"S": r.SourceDir, "WORKDIR": r.WorkDir}[tc.Want]
				if err != nil || rejected || dir == "" || !slices.Equal(markers, []string{"PMS_CWD " + dir}) {
					t.Fatalf("expected %s, got %v %+v", tc.Want, err, events)
				}
			})
		}
	}
}
