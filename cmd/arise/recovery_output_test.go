package main

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/moveinst"
	"github.com/airencracken/arise/internal/vdbrepair"
)

func TestRecoveryTextKeepsDetailsAvailable(t *testing.T) {
	r := rescueReport{Records: 4, Findings: []rescueFinding{
		{"vdb", "one", "broken", "arise doctor vdb"},
		{"elf", "cat/tool-1", "/bin/tool (openat bin/tool: permission denied)", "inspect"},
		{"vdb", "two", "bad\x1b[0m", "arise doctor vdb"},
	}}
	brief, full := rescueSummary(r, false), rescueSummary(r, true)
	for _, want := range []string{"Installed database (2 findings)", "ELF files (1 finding)", "checks were skipped", "--verbose doctor rescue", "/bin/tool (permission denied)"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("missing %q in %s", want, brief)
		}
	}
	if strings.Contains(brief, "two") || !strings.Contains(full, "openat") || !strings.Contains(full, "two") || strings.Contains(full, "\x1b") {
		t.Fatalf("brief %q, full %q", brief, full)
	}
}

func TestRepairPreviewPreservesApprovalAndWarning(t *testing.T) {
	d := vdbrepair.Document{Request: vdbrepair.Request{Repo: "/snapshot"}, PlanSHA256: strings.Repeat("a", 64), Warning: "Rebuild after repair.", Actions: []moveinst.Action{{CPV: "cat/pkg-1", Files: map[string]string{"RDEPEND": "cat/b", "DEPEND": "cat/a"}, Reasons: []string{"damaged expression"}}}}
	brief := vdbRepairSummary(d, false, true, false)
	for _, want := range []string{"no changes made", "2 fields across 1 package", "DEPEND, RDEPEND", "/snapshot", d.PlanSHA256, d.Warning} {
		if !strings.Contains(brief, want) {
			t.Fatalf("missing %q in %s", want, brief)
		}
	}
	if strings.Contains(brief, "damaged expression") || !strings.Contains(vdbRepairSummary(d, true, false, true), "damaged expression") || strings.Contains(vdbRepairSummary(d, false, false, false), "preview") {
		t.Fatal("unexpected mode or detail")
	}
}
func TestRescueSummaryDefersPlanningUntilInventoryReady(t *testing.T) {
	r := rescueReport{Records: 2, Findings: []rescueFinding{{Area: "deps", Subject: "cat/app-1"}}}
	if strings.Contains(rescueSummary(r, false), "rescue plan") {
		t.Fatal("offered plan before dependency checks")
	}
	r.DependenciesChecked = true
	if !strings.Contains(rescueSummary(r, false), "arise rescue plan") {
		t.Fatal("missing plan preview")
	}
	r.Findings = append(r.Findings, rescueFinding{Area: "portage"})
	if strings.Contains(rescueSummary(r, false), "rescue plan") {
		t.Fatal("pending Portage work should be inspected first")
	}
}
