package rebuild

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Document the current source worker boundary independently of the solver.
// The recipes never prompt. Preflight checks the property before execution.
func TestInteractiveSourcePreflight(t *testing.T) {
	const conditional = "cdinstall? ( interactive )"
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, properties  string
			cdinstall, reject bool
		}{
			{"none", "", false, false},
			{"inactive", conditional, false, false},
			{"active", conditional, true, true},
			{"always", "interactive", false, true},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				cfg, file := prefixFixture(t)
				cfg.UseFlags = map[string]bool{"cdinstall": tc.cdinstall}
				body := fmt.Sprintf("EAPI=%s\nSLOT=0\nIUSE=cdinstall\nPROPERTIES=%q\nS=$WORKDIR\nsrc_compile() { :; }\n", api, tc.properties)
				if err := os.WriteFile(file, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				err := PreflightPackage("app-misc/probe-1", &cfg)
				if tc.reject {
					if err == nil || !strings.Contains(err.Error(), "interactive") {
						t.Fatalf("expected refusal for interactive property, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
