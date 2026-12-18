package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyEmptyPostrm(t *testing.T) {
	const hook = "EAPI=8\npkg_postrm() {\n\t:\n}\n"
	const vars = "export CATEGORY='app-misc'\nexport PF='probe-1'\nexport EAPI='8'\n"
	for _, tc := range []struct{ name, source, snapshot, abi string }{
		{"empty", hook, vars, "4"},
		{"expansion", "EAPI=8\npkg_postrm() {\n\t: $(true)\n}\n", vars, "4"},
		{"redefined", hook + hook, vars, "4"},
		{"wrong-package", hook, "export PF='other-1'\n", "4"},
		{"overridden", hook, vars + "export PF='other-1'\n", "4"},
		{"saved-function", hook, vars + "pkg_postrm () { echo changed; }\n", "4"},
		{"shell", hook, vars + "export A='x'; true\n", "4"},
		{"unknown", hook, vars, "999"},
		{"extra-phase", hook, vars, "4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app-misc/probe-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			phases := "pkg_postrm"
			if tc.name == "extra-phase" {
				phases += " pkg_prerm"
			}
			for name, content := range map[string]string{"CONTENTS": "", "probe-1.ebuild": tc.source, "DEFINED_PHASES": phases, "EAPI": "8", "ARISE_PHASE_ENV_ABI": tc.abi} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			removalEnvironment(t, filepath.Join(dir, "environment.bz2"), tc.snapshot)
			if err := validateUninstallVDB(dir); (err == nil) != (tc.name == "empty") {
				t.Fatalf("inspection: %v", err)
			}
		})
	}
}
