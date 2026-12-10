package phaseproto

import (
	"os"
	"testing"
)

func TestStagingHelpersMatchPortage(t *testing.T) {
	// The fixture checks the helper statuses, paths, and modes observed in Portage.
	body, err := os.ReadFile("testdata/staging-helpers.ebuild")
	if err != nil {
		t.Fatal(err)
	}
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run("EAPI-"+eapi, func(t *testing.T) {
			request := phaseStateRequestForEAPI(t, eapi, string(body))
			request.SourceDir = request.WorkDir
			runPhaseStateSequence(t, request, true, "src_install")
		})
	}
}
