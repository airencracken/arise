package phaseproto

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/pmscheck"
)

// Test the same staged bytes as ebuild and pebuild, including the positive
// controls for a good pipeline and an external command that really ran.
func TestPMSCommandStatus(t *testing.T) {
	for _, tc := range pmscheck.CommandStatusCases() {
		t.Run(tc.EAPI, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, tc.EAPI, strings.TrimPrefix(tc.Recipe, "EAPI="+tc.EAPI+"\n"))
			runPhaseStateSequence(t, r, false, "src_install")
			checkBuildFile(t, filepath.Join(r.ImageDir, "usr/share/probe/status"), tc.Want)
		})
	}
}
