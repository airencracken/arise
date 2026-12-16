package resolve

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestLicenseResetClearsPriorDecisions(t *testing.T) {
	for _, license := range []string{"MIT", "EULA"} {
		for _, rules := range [][]string{{license, "-*"}, {"*", license, "-*"}, {"@EULA", "-*"}} {
			if LicenseExpressionAccepted(license, rules, nil) {
				t.Fatalf("%s accepted after reset: %v", license, rules)
			}
		}
	}
	if !LicenseExpressionAccepted("MIT", []string{"-MIT", "-*", "*"}, nil) {
		t.Fatal("reset retained a stale exclusion")
	}
}

func TestExplicitEmptyLicenseGroup(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		g := makeGraph()
		candidate := pkgWithMeta(g, "cat/client", "1", "0", "", false, nil, "", "MIT")
		candidate.EAPI = api
		cfg := DefaultResolveConfig()
		cfg.PortageConfig = &portage.Config{ACCEPT_LICENSE: []string{"@EMPTY"}, LicenseGroups: map[string][]string{"EMPTY": {}}}
		if _, err := Resolve(g, []string{"cat/client"}, cfg); err == nil || !strings.Contains(err.Error(), "license MIT not accepted") {
			t.Errorf("EAPI %s: an empty group must not grant all licenses: %v", api, err)
		}
		cfg.PortageConfig.ACCEPT_LICENSE = append(cfg.PortageConfig.ACCEPT_LICENSE, "MIT")
		if _, err := Resolve(g, []string{"cat/client"}, cfg); err != nil {
			t.Error(err)
		}
	}
}
