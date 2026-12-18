package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/fetch"
)

func TestInstallPreferences(t *testing.T) {
	system, user := isolateHistoryConfig(t)
	smart, show, mode, resuming := *smartJobs, *showEstimates, *progressMode, *resume
	t.Cleanup(func() {
		*smartJobs, *showEstimates, *progressMode, *resume = smart, show, mode, resuming
	})
	t.Setenv("NO_COLOR", "1")
	writeHistoryConfig(t, system, "install.smart-jobs=yes\ninstall.show-estimates=no\noutput.progress=plain\n")
	writeHistoryConfig(t, user, "install.show-estimates=true\nrescue.effort=invalid\n")
	*smartJobs, *showEstimates, *resume = false, false, false
	if err := applyCommandPreferences("install", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !resolveFlagsToConfig(false, false).SmartJobs || !*showEstimates || *progressMode != "plain" {
		t.Fatal("missing install preferences")
	}
	*smartJobs, *showEstimates, *progressMode = false, false, "auto"
	writeHistoryConfig(t, user, "install.smart-jobs=wrong\ninstall.show-estimates=wrong\noutput.progress=wrong\n")
	explicit := map[string]bool{"show-estimates": true, "progress": true, "smart-jobs": true}
	if err := applyCommandPreferences("install", nil, explicit); err != nil || *smartJobs || *showEstimates || *progressMode != "auto" {
		t.Fatalf("explicit options did not win: %v", err)
	}
	delete(explicit, "smart-jobs")
	if err := applyCommandPreferences("install", nil, explicit); err == nil || !strings.Contains(err.Error(), user+":1") {
		t.Fatalf("expected invalid smart-jobs: %v", err)
	}
	*resume = true
	if err := applyCommandPreferences("install", nil, explicit); err != nil || *smartJobs {
		t.Fatalf("resume consulted new scheduling preference: %v", err)
	}
}

func TestRescueEffortPreferences(t *testing.T) {
	system, user := isolateHistoryConfig(t)
	writeHistoryConfig(t, system, "rescue.effort=deep\n")
	check := func(cmd string, want effortBudget, adaptive bool, args ...string) {
		t.Helper()
		ctx, _, err := commandEffort(t.Context(), cmd, args)
		if got := effortFor(ctx); err != nil || got.budget != want || got.adaptive != adaptive {
			t.Fatalf("%s %v: %+v, %v", cmd, args, got, err)
		}
	}
	check("rescue", deepSearch, false, "plan", "cat/pkg")
	writeHistoryConfig(t, user, "rescue.effort=quick\n")
	check("rescue", quickSearch, false)
	check("rescue", quickSearch, false, "apply", "cat/pkg")
	check("rescue", normalSearch, true, "plan", "--effort=auto")
	check("rescue", normalSearch, false, "--effort", "normal", "plan")
	check("solve", normalSearch, false)
	check("install", normalSearch, false)
	writeHistoryConfig(t, user, "rescue.effort=bad\n")
	check("rescue", exhaustiveSearch, false, "plan", "--effort=exhaustive")
	for _, args := range [][]string{{"plan", "--binary"}, {"bootstrap"}, {"cache"}, {"work"}, {"tools"}, {"verify"}, {"launchers"}, {"cycles"}} {
		if _, _, err := commandEffort(t.Context(), "rescue", args); err != nil {
			t.Fatalf("unrelated operation %v: %v", args, err)
		}
	}
	if _, _, err := commandEffort(t.Context(), "rescue", []string{"plan"}); err == nil || !strings.Contains(err.Error(), user+":1") {
		t.Fatalf("missing source: %v", err)
	}
}

func TestProgressPreferencesPreserveNotices(t *testing.T) {
	saved := *progressMode
	t.Cleanup(func() { *progressMode = saved })
	for _, mode := range []string{"auto", "plain", "off"} {
		*progressMode = mode
		var out bytes.Buffer
		p := startTerminalProgressWriter("loading", true, true, true, &out)
		p.setActivity("working")
		p.setStatus("status")
		p.stage("stage", "running")
		p.setProgress("measured", 1, 2)
		p.milestone("milestone")
		p.notice("WARN", "keep this warning")
		p.message("recovery path")
		p.stop()
		f := newFetchProgress(true, true, &out)
		f.Report(fetch.Progress{Stage: fetch.ProgressChecking, Artifact: "source.tar"})
		got := out.String()
		if !strings.Contains(got, "keep this warning") || !strings.Contains(got, "recovery path") ||
			strings.Contains(got, eraseProgressLine) != (mode == "auto") {
			t.Fatalf("%s: %q", mode, got)
		}
		for _, word := range []string{"working", "status", "stage", "measured", "milestone", "source.tar"} {
			if strings.Contains(got, word) != (mode != "off") {
				t.Fatalf("%s %s: %q", mode, word, got)
			}
		}
	}
}
