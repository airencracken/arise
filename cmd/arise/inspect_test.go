package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/packageinspect"
	"github.com/airencracken/gentooling"
)

func TestParseInspectOptions(t *testing.T) {
	options, query, err := parseInspectOptions([]string{"--json", "--strict", "--locked", "--target-kernel", "6.13", "sys-fs/zfs"})
	if err != nil {
		t.Fatal(err)
	}
	if !options.JSON || !options.Strict || !options.Locked || options.TargetKernel != "6.13" || query != "sys-fs/zfs" {
		t.Fatalf("options = %+v, query = %q", options, query)
	}
}

func TestParseInspectOptionsRequiresExactlyOneAtom(t *testing.T) {
	for _, args := range [][]string{nil, {"one", "two"}, {"--unknown", "one"}} {
		if _, _, err := parseInspectOptions(args); err == nil {
			t.Fatalf("parseInspectOptions(%v) succeeded", args)
		}
	}
}

func TestWriteInspectReportHumanContract(t *testing.T) {
	report := packageinspect.Report{
		Schema: packageinspect.Schema, Query: "sys-fs/zfs", Consistency: "stabilized-lockless",
		Installed: []packageinspect.Installed{{Package: gentooling.PackageID{
			Category: "sys-fs", Name: "zfs", Version: "2.3", Slot: "0", Repository: "gentoo",
		}, EAPI: "8", EnabledUse: []string{"kernel-builtin"}}},
		Candidates: []packageinspect.Candidate{{Package: gentooling.PackageID{
			Category: "sys-fs", Name: "zfs", Version: "2.3", Slot: "0", Repository: "gentoo",
		}, EAPI: "8", Keywords: []string{"amd64"}, Visibility: gentooling.VisibilityResult{
			Visible: true, Status: gentooling.VisibilityVisible,
		}, Use: gentooling.UseEvaluation{Decisions: []gentooling.UseDecision{{Name: "kernel-builtin", Enabled: true}}},
			KernelRequirements: gentooling.EvaluatedKernelRequirements{Complete: true, Requirements: []gentooling.EvaluatedKernelRequirement{{
				Symbol: "ZFS", Expectation: gentooling.KernelConfigDisabled, Severity: gentooling.KernelRequirementWarning, Applicability: gentooling.Applicable,
			}}},
		}},
		RequiredBy: []string{}, Modules: []gentooling.InstalledKernelModulePackage{}, Diagnostics: []packageinspect.Diagnostic{},
	}
	var output bytes.Buffer
	writeInspectReport(&output, report)
	for _, expected := range []string{
		"Package inspection: sys-fs/zfs", "Snapshot: stabilized-lockless",
		"sys-fs/zfs-2.3:0::gentoo", "USE enabled: kernel-builtin",
		"CONFIG_ZFS=disabled (recommended, applicable)", "Required by: none",
	} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("output missing %q:\n%s", expected, output.String())
		}
	}
}

func TestWriteInspectReportUsesSemanticColor(t *testing.T) {
	previous := color.UseColor
	color.UseColor = true
	t.Cleanup(func() { color.UseColor = previous })
	var output bytes.Buffer
	writeInspectReport(&output, packageinspect.Report{
		Query: "firefox", Consistency: "stabilized-lockless",
		Installed: []packageinspect.Installed{}, Candidates: []packageinspect.Candidate{},
		RequiredBy: []string{}, Modules: []gentooling.InstalledKernelModulePackage{},
		Diagnostics: []packageinspect.Diagnostic{{Code: "unreadable_record", Message: "evidence unavailable"}},
	})
	for _, sequence := range []string{"\x1b[1m\x1b[36m", "\x1b[1m\x1b[33m"} {
		if !strings.Contains(output.String(), sequence) {
			t.Fatalf("color sequence %q missing from %q", sequence, output.String())
		}
	}
}

func TestInspectRepositoryRoots(t *testing.T) {
	root := t.TempDir()
	paths := inspectionPaths(root, filepath.Join(root, "etc", "portage"))
	shipped := filepath.Join(root, "usr/share/portage/config/repos.conf")
	if err := os.MkdirAll(filepath.Dir(shipped), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shipped, []byte("[gentoo]\nlocation = /var/db/repos/gentoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	repos, err := gentooling.ReadRepositories(t.Context(), paths)
	if err != nil || len(repos) != 1 || repos[0].Location != filepath.Join(root, "var/db/repos/gentoo") {
		t.Fatalf("shipped repositories: %v %v", repos, err)
	}
	custom := inspectionPaths(root, filepath.Join(root, "custom"))
	repos, err = gentooling.ReadRepositories(t.Context(), custom)
	if err != nil || len(repos) != 0 {
		t.Fatalf("custom config inherited repositories: %v %v", repos, err)
	}
}

func TestInspectConstraintReason(t *testing.T) {
	previous := color.UseColor
	color.UseColor = false
	t.Cleanup(func() { color.UseColor = previous })
	var output bytes.Buffer
	writeInspectReport(&output, packageinspect.Report{
		Query: "app-misc/tool",
		Candidates: []packageinspect.Candidate{{
			Package: gentooling.PackageID{Category: "app-misc", Name: "tool", Version: "1", Slot: "0", Repository: "gentoo"},
			EAPI:    "9",
			Visibility: gentooling.VisibilityResult{
				Status:   gentooling.VisibilityRequiredUseMasked,
				Evidence: []gentooling.VisibilityEvidence{{Kind: "required-use", Value: "^^ ( a b )", Reason: "effective USE does not satisfy REQUIRED_USE"}},
			},
		}},
	})
	if got := output.String(); !strings.Contains(got, "REQUIRED_USE: ^^ ( a b )") || !strings.Contains(got, "effective USE does not satisfy REQUIRED_USE") || strings.Contains(got, " at :0") {
		t.Errorf("missing constraint reason or misleading location: %s", got)
	}
}
