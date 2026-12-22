package main

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/resolve"
)

func TestStrictnessPrecedence(t *testing.T) {
	system, user := isolateHistoryConfig(t)
	saved := *strictnessMode
	t.Cleanup(func() { *strictnessMode = saved })
	t.Setenv("NO_COLOR", "1")
	t.Setenv("ARISE_STRICTNESS", "")
	check := func(want resolve.Strictness, explicit map[string]bool) {
		t.Helper()
		*strictnessMode = "portage"
		if explicit["strictness"] {
			*strictnessMode = string(want)
		}
		if err := applyCommandPreferences("install", nil, explicit); err != nil {
			t.Fatal(err)
		}
		if got := resolveFlagsToConfig(false, false).Strictness; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check(resolve.StrictnessPortage, nil)
	writeHistoryConfig(t, system, "resolver.strictness=pms\n")
	check(resolve.StrictnessPMS, nil)
	writeHistoryConfig(t, user, "resolver.strictness=portage\n")
	check(resolve.StrictnessPortage, nil)
	t.Setenv("ARISE_STRICTNESS", "pms")
	check(resolve.StrictnessPMS, nil)
	check(resolve.StrictnessPortage, map[string]bool{"strictness": true})

	rows, err := effectivePreferences("resolver.strictness")
	if err != nil || rows[0].Value != "pms" || rows[0].Source != "environment ARISE_STRICTNESS" {
		t.Fatalf("config show hides the environment: %+v %v", rows, err)
	}
	t.Setenv("ARISE_STRICTNESS", "loose")
	if err := applyCommandPreferences("install", nil, nil); err == nil || !strings.Contains(err.Error(), "ARISE_STRICTNESS") {
		t.Fatalf("invalid environment: %v", err)
	}
	if err := applyCommandPreferences("search", nil, nil); err != nil {
		t.Fatalf("unrelated command read the setting: %v", err)
	}
	*strictnessMode = "loose"
	if err := applyCommandPreferences("install", nil, map[string]bool{"strictness": true}); err == nil || !strings.Contains(err.Error(), "--strictness") {
		t.Fatalf("invalid option: %v", err)
	}
}

func TestStrictnessBindsPlansAndResume(t *testing.T) {
	digest := func(s resolve.Strictness) string {
		return canonicalPlanSHA256([]string{"cat/a"}, resolve.ResolveConfig{Strictness: s}, &resolve.ResolveResult{}, "state")
	}
	if digest("") != digest(resolve.StrictnessPMS) || digest(resolve.StrictnessPMS) == digest(resolve.StrictnessPortage) {
		t.Fatal("approval must cover strictness and keep older digests valid")
	}
	current := &resolve.ResumeOptions{Strictness: "portage"}
	for recorded, want := range map[string]resolve.Strictness{"": resolve.StrictnessPMS, "portage": resolve.StrictnessPortage} {
		cfg := resolve.ResolveConfig{Strictness: resolve.StrictnessPortage}
		saved := &resolve.ResumeOptions{Strictness: recorded}
		if err := restoreResumeOptions(&cfg, current, saved, nil); err != nil || cfg.Strictness != want {
			t.Errorf("saved %q: %q %v", recorded, cfg.Strictness, err)
		}
		err := restoreResumeOptions(&cfg, current, saved, map[string]bool{"strictness": true})
		if (err != nil) != (recorded == "") {
			t.Errorf("explicit conflict with %q: %v", recorded, err)
		}
	}
}

func TestStrictnessHint(t *testing.T) {
	order := []string{"phase order: a needs b"}
	if strictnessHint(resolve.ResolveConfig{}, order) == "" {
		t.Error("missing hint")
	}
	if strictnessHint(resolve.ResolveConfig{Strictness: resolve.StrictnessPortage}, order) != "" ||
		strictnessHint(resolve.ResolveConfig{}, append(order, "package masked: c")) != "" {
		t.Error("the hint would not help here")
	}
}
