package rebuild

import (
	"strings"
	"testing"
)

func TestPMSBuiltFlagDomain(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			cfg, _ := prefixFixture(t)
			cfg.UseFlags = map[string]bool{"bad": true}
			for _, required := range []string{"off", "off? ( bad )", "!off implicit"} {
				meta := map[string]string{"EAPI": eapi, "IUSE": "+off", "IUSE_EFFECTIVE": "off implicit", "USE": "implicit", "REQUIRED_USE": required}
				err := expandBuiltSlotOperators(meta, &cfg)
				if required == "!off implicit" && err != nil || required != "!off implicit" && (err == nil || !strings.Contains(err.Error(), "REQUIRED_USE")) {
					t.Errorf("built %q: %v", required, err)
				}
			}
			for _, field := range []string{"BDEPEND", "DEPEND", "RDEPEND", "PDEPEND", "IDEPEND"} {
				meta := map[string]string{"EAPI": eapi, "IUSE_EFFECTIVE": "off implicit", field: "off? ( cat/lib[bad(-)=] )"}
				err := expandBuiltSlotOperators(meta, &cfg)
				if field == "IDEPEND" && eapi == "7" {
					if err != nil || meta[field] != "" {
						t.Errorf("preserved IDEPEND in EAPI 7: %q, %v", meta[field], err)
					}
					continue
				}
				if err == nil || !strings.Contains(err.Error(), field) || !strings.Contains(err.Error(), "bad") {
					t.Errorf("accepted undeclared flag in %s: %v", field, err)
				}
				meta[field] = "off? ( cat/lib[!implicit(-)=] ) cat/other[target(+)]"
				if err := expandBuiltSlotOperators(meta, &cfg); err != nil {
					t.Errorf("disabled declarations: %v", err)
				}
			}
		})
	}
}
