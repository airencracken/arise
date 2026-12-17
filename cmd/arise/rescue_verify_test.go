package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
)

func TestRuntimeChecksUseInstalledSlotsOnly(t *testing.T) {
	p := rescueFixture()
	p.Stages[0].Actions = []jsonAction{
		{CPV: "llvm-core/clang-19.1.7", Slot: "19/19.1"},
		{CPV: "dev-lang/perl-5.44", Slot: "0/5.44"},
		{CPV: "perl-core/Getopt-Long-2", Slot: "0"},
		{CPV: "dev-python/cffi-1", UseEnabled: []string{"python_targets_python3_14", "other", "python_targets_python3_14 && whoami"}},
		{CPV: "dev-lang/rust-bin-1.94.1", Slot: "1.94.1"},
		{CPV: "llvm-core/clang-20", Slot: "20", Domain: "BROOT"},
		{CPV: "llvm-core/clang-18", Slot: "18", Action: "uninstall"},
		{CPV: "llvm-core/clang-22", Slot: "22 --help"},
	}
	if got := p.runtimeChecks(); !slices.Equal(got, []string{"clang:19", "perl", "python-cffi:3.14", "rust-bin:1.94.1"}) {
		t.Fatal(got)
	}
}

func TestRuntimeVerificationRefusesAlternateRoot(t *testing.T) {
	t.Setenv("ROOT", t.TempDir())
	var out bytes.Buffer
	if code := verifyRescueProgram(t.Context(), []string{"perl"}, &out); code != 1 || out.Len() != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestRuntimeVerificationPreviewContract(t *testing.T) {
	oldPretend, oldJSON, db, config := *pretend, *jsonOutput, *vdbDir, *portageConfigRoot
	t.Cleanup(func() {
		*pretend, *jsonOutput, *vdbDir, *portageConfigRoot = oldPretend, oldJSON, db, config
	})
	*pretend, *jsonOutput = true, true
	*vdbDir, *portageConfigRoot = "/var/db/pkg", "/etc/portage"
	t.Setenv("ROOT", "/")
	t.Setenv("EPREFIX", "")
	t.Setenv("PORTAGE_CONFIGROOT", "/")
	t.Setenv("TMPDIR", "/dev/null")
	var out bytes.Buffer
	if code := verifyRescueProgram(t.Context(), []string{"clang:19"}, &out); code != 0 {
		t.Fatal(code)
	}
	var result struct {
		Schema            int
		Preview, Verified bool
		Stage, Program    string
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Schema != 1 || !result.Preview || result.Verified || result.Stage != "preview" || result.Program != "/usr/lib/llvm/19/bin/clang-19" {
		t.Fatalf("unexpected preview %q: %v", out.String(), err)
	}
	out.Reset()
	if code := verifyRescueProgram(t.Context(), []string{"perl", "extra"}, &out); code != 2 || out.Len() > 0 {
		t.Fatalf("unexpected usage result %d: %s", code, out.String())
	}
	for _, key := range []string{"EPREFIX", "PORTAGE_CONFIGROOT"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "/mnt/other")
			if code := verifyRescueProgram(t.Context(), []string{"perl"}, &out); code != 1 || out.Len() > 0 {
				t.Fatalf("accepted %s: %d %s", key, code, out.String())
			}
		})
	}
}
