package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/configdoctor"
	"github.com/airencracken/arise/internal/portage"
)

func TestWriteDoctorReportHumanAndJSONContracts(t *testing.T) {
	report := configdoctor.Report{Schema: 1, Findings: []configdoctor.Finding{{Kind: "stale-atom", Severity: "warning", Family: "package.use", Atom: "cat/pkg", Rule: 2, Message: "unused"}}}
	var human bytes.Buffer
	if err := writeDoctorReport(&human, report, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"warning", "stale-atom", "rule 2", "cat/pkg"} {
		if !strings.Contains(human.String(), want) {
			t.Fatalf("human report %q lacks %q", human.String(), want)
		}
	}
	var machine bytes.Buffer
	if err := writeDoctorReport(&machine, report, nil, true); err != nil {
		t.Fatal(err)
	}
	var decoded configdoctor.Report
	if err := json.Unmarshal(machine.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Schema != configdoctor.SchemaVersion || len(decoded.Findings) != 1 {
		t.Fatalf("JSON report = %#v", decoded)
	}
}

func TestWriteDoctorReportEmptyStateIsExplicit(t *testing.T) {
	var output bytes.Buffer
	if err := writeDoctorReport(&output, configdoctor.Report{Schema: 1, Findings: []configdoctor.Finding{}}, nil, false); err != nil {
		t.Fatal(err)
	}
	if output.String() != "No configuration findings.\n" {
		t.Fatalf("empty report = %q", output.String())
	}
}

func TestDoctorConfigLocationsAndInheritedMasks(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	local := filepath.Join(config, "package.use")
	mask := filepath.Join(repo, "profiles", "package.mask")
	for _, file := range []string{local, mask} {
		if err := os.WriteFile(file, []byte("# ignored\n\ncat/pkg\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &portage.Config{PackageMaskRules: []portage.PackageMaskRule{{Atom: "cat/pkg", Source: mask}}}
	r := configdoctor.Report{Findings: []configdoctor.Finding{
		{Family: "package.mask", Severity: "warning", Kind: "stale-atom", Atom: "cat/pkg", Rule: 1},
		{Family: "package.use", Severity: "warning", Kind: "stale-atom", Atom: "cat/pkg", Rule: 1},
		{Family: "package.use", Severity: "error", Kind: "invalid-atom", Atom: "broken\nname", Rule: 2, Message: "bad\x1b"},
	}}
	var out bytes.Buffer
	if err := writeDoctorReport(&out, r, cfg, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{local + ":3", mask + ":3", "Inherited package.mask", "Resolve 1 error", `broken\nname`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if strings.Contains(text, "\x1b") || strings.Index(text, local) > strings.Index(text, mask) || strings.Index(text, "bad") > strings.Index(text, local) {
		t.Fatal(text)
	}
}

func TestLinkageExplainsReadErrors(t *testing.T) {
	r := rescueReport{Records: 2, Findings: []rescueFinding{
		{"unreadable", "cat/a-1", "/bin/a (openat bin/a: permission denied)", "check a"},
		{"unreadable", "cat/b-1", "/bin/b (openat bin/b: permission denied)", "check b"},
	}}
	brief, full := linkageSummary(r, false), linkageSummary(r, true)
	for _, want := range []string{"Check permissions", "/bin/a (permission denied)", "arise --verbose doctor linkage"} {
		if !strings.Contains(brief, want) {
			t.Errorf("missing %q in %s", want, brief)
		}
	}
	if strings.Contains(brief, "openat") || !strings.Contains(full, "openat bin/b") {
		t.Fatal(brief, full)
	}
}

func TestDoctorPortageEmptyQueue(t *testing.T) {
	var out bytes.Buffer
	if code := runPortageDoctor(&out, t.TempDir(), false); code != 0 || !strings.Contains(out.String(), "No pending Portage actions") || strings.Contains(out.String(), "--resume") {
		t.Fatal(code, out.String())
	}
}

func TestStorageSummaryDistinguishesSerialFromBlocked(t *testing.T) {
	r := storageReport{Serial: 1 << 30, Second: 19 << 30, Paths: []storagePath{{Role: "work", Available: 7 << 30}}}
	if got := storageSummary(r); !strings.Contains(got, "one package") || !strings.Contains(got, "12.0 GiB") {
		t.Fatal(got)
	}
	r.Blocked = true
	if got := storageSummary(r); !strings.Contains(got, "failed") {
		t.Fatal(got)
	}
}
