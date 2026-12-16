package phaseproto

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSEnvironmentCorpus(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.EnvironmentCases(api) {
			for _, mode := range []string{"batch", "split"} {
				t.Run(api+"/"+tc.Name+"/"+mode, func(t *testing.T) {
					t.Parallel()
					r := configuredPhaseRequest(t, api, strings.TrimPrefix(tc.Ebuild, "EAPI="+api+"\n"), tc.Defaults, nil)
					r.Env["A"] = ""
					if len(tc.Eclasses) > 0 {
						dir := t.TempDir()
						r.EclassDirs = []string{dir}
						for name, text := range tc.Eclasses {
							if err := os.WriteFile(filepath.Join(dir, name+".eclass"), []byte(text), 0644); err != nil {
								t.Fatal(err)
							}
						}
					}
					phases := []string{"pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_install"}
					var want, got []string
					for _, phase := range phases {
						want = append(want, "PMS_ENV_PHASE "+phase)
					}
					want = append(want, "PMS_ENV_OK")
					for _, ev := range runPhaseStateSequence(t, r, mode == "split", phases...) {
						if ev.Kind == "log" && strings.HasPrefix(ev.Message, "PMS_ENV_") {
							got = append(got, ev.Message)
						}
					}
					if !slices.Equal(got, want) {
						t.Fatalf("phase markers %q, want %q", got, want)
					}
				})
			}
		}
	}
}
