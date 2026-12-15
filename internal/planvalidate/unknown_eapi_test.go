package planvalidate

import "testing"

func TestPMSUnknownPlanEAPI(t *testing.T) {
	for _, policy := range []Policy{{}, {SupportedEAPIs: []string{"7", "8", "9", "next"}}} {
		var issues []Violation
		validateActionPolicy(policy, []Action{{Kind: ActionInstall, Package: Package{CPV: "cat/pkg-1", EAPI: "next"}}}, &issues)
		if len(issues) != 1 || issues[0].Kind != "unsupported-eapi" {
			t.Errorf("unknown EAPI accepted: %v", issues)
		}
	}
}
