//go:build tui

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/airencracken/gentooling"
)

func TestDashboardBinaryPlan(t *testing.T) {
	saved := 55.0
	build := &auditBinary{Source: "local", CPV: "cat/app-1", Verification: "local_unverified", Size: 2048, Timing: &binaryTiming{Source: 60, Binary: 5, SourceSamples: 2, BinarySamples: 1, Saved: &saved}}
	report := planComparison{Targets: []string{"@world"}, Switches: 1, Jobs: 1, SourceTimed: 2, Elapsed: &planElapsed{Source: 90, Mixed: 35, Saved: 55}, Rows: []planChoice{
		{CPV: "cat/source-1", SourceSeconds: 30, Reason: "No binary"},
		{CPV: build.CPV, Slot: "0", Switch: true, Candidate: build, SourceSeconds: 60},
	}}
	page := binaryPlanPage(report)
	page.request.name = "binaries"
	if len(page.rows) != 3 || page.rows[1].tag != "binary" || !strings.Contains(page.rows[0].text, "Mixed") || !strings.Contains(page.rows[1].text, "█") || !strings.Contains(page.rows[1].text, "Signature verification was not required") {
		t.Fatalf("%+v", page.rows)
	}
	page.order = deskOrder{"Savings", true}
	page.applyOrder()
	page.localOnly = true
	page.refilter()
	if len(page.visible) != 1 || page.current().name != "cat/app-1" {
		t.Fatal(page.visible)
	}
	if binaryBars(0, 12, "Binary") != "" {
		t.Fatal("unknown duration rendered as zero")
	}
}

func TestDashboardBinaryHostedIsExplicit(t *testing.T) {
	db := cleanupFixture(t)
	for name, text := range map[string]string{"USE": "foo bar", "CFLAGS": "-O3"} {
		if err := os.WriteFile(filepath.Join(db, "cat/client-1", name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var count atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "GET" || r.RequestURI != "/Packages" {
			t.Errorf("unexpected request %s", r.RequestURI)
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "VERSION: 0\nPACKAGES: 1\nCFLAGS: -O2\n\nCPV: cat/client-2\nREPO: gentoo\nPATH: cat/client-2.gpkg.tar\nUSE: foo baz\nEAPI: 8\nSIZE: 100\nSHA512: %s\n\n", strings.Repeat("a", 128))
	}))
	defer server.Close()
	old := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = old }()
	if err := os.WriteFile(filepath.Join(*portageConfigRoot, "make.conf"), []byte("PORTAGE_BINHOST=\""+server.URL+"\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	req, err := dashboardRequest("audit", []string{"binary", "--tui", "cat/client"})
	if err != nil {
		t.Fatal(err)
	}
	local, err := deskBinaries(t.Context(), req)
	if err != nil || count.Load() != 0 || len(local.rows) != 1 || len(local.rows[0].extra) != 1 {
		t.Fatal(err, count.Load(), local.rows)
	}
	hosted, err := deskBinaries(t.Context(), local.rows[0].extra[0].target)
	if err != nil || count.Load() != 1 {
		t.Fatal(err, count.Load())
	}
	var text string
	for _, row := range hosted.rows {
		text += row.text
	}
	for _, want := range []string{"+ baz", "- bar", `- "-O3"`, `+ "-O2"`, "Index only", "CFLAGS", "Missing metadata"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s in %s", want, text)
		}
	}
}

func TestDashboardBinaryRejectsAmbiguousAndUnsafeInput(t *testing.T) {
	for _, args := range [][]string{{"binary", "--tui"}, {"plan", "--tui", "--json"}, {"plan", "--tui", "--inspect"}, {"plan", "--tui", "--fix"}, {"cleanup", "--tui"}} {
		if _, err := dashboardRequest("audit", args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	var b strings.Builder
	writeBinaryDetail(&b, auditBinary{CPV: "cat/demo-1", Source: "local", Settings: []auditSetting{{Name: "CFLAGS", Status: gentooling.BuildChanged, Local: "-O2", Binary: "\x1b[2J"}}})
	if strings.Contains(b.String(), "\x1b") {
		t.Fatal("rendered terminal control sequence")
	}
}
