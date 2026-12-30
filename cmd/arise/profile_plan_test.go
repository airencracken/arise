package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/plandiff"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
)

func TestProfilePlanReview(t *testing.T) {
	active := &portage.Config{MakeConf: map[string]string{"CHOST": "x86_64-pc-linux-gnu"}, USE: []string{"split-usr"}}
	candidate := &portage.Config{MakeConf: map[string]string{"CHOST": "x86_64-pc-linux-musl"}, USE: []string{"systemd"}}
	r := profilePlan{Review: profileReview(active, candidate)}
	r.Before.Problem = "unsatisfied dependency\ncommand to edit active system | second reason"
	r.After.Problem = "masked"
	r.Before.Warnings = []string{"shared"}
	r.After.Warnings = []string{"shared"}
	text := r.overview()
	for _, expected := range []string{"CHOST", "split-usr   on → off", "systemd   off → on", "unsatisfied dependency", "second reason", "masked", "Comparison withheld"} {
		if !strings.Contains(text, expected) {
			t.Errorf("missing %q in %s", expected, text)
		}
	}
	if strings.Count(text, "shared") != 1 || strings.Contains(text, "command to edit") || strings.Contains(text, "0 builds") {
		t.Fatal(text)
	}
}

func TestProfilePlanChanges(t *testing.T) {
	old := &planvalidate.Action{Kind: "install", Package: planvalidate.Package{CPV: "app-misc/foo-1", Use: map[string]bool{"x": true, "y": false}}}
	next := &planvalidate.Action{Kind: "install", Package: planvalidate.Package{CPV: "app-misc/foo-1", Use: map[string]bool{"x": false, "y": true}}}
	_, _, detail := profileChange(plandiff.Change{Kind: "changed", Before: old, After: next})
	if !strings.Contains(detail, "USE +y -x") {
		t.Fatal(detail)
	}
	name, kind, _ := profileChange(plandiff.Change{Kind: "removed", Before: old})
	if name != "app-misc/foo-1" || kind != "- Dropped" {
		t.Fatal(name, kind)
	}
	name, kind, _ = profileChange(plandiff.Change{Kind: "added", After: &planvalidate.Action{Kind: "remove", Package: old.Package}})
	if name != "unmerge app-misc/foo-1" || kind != "+ Added" {
		t.Fatal(name, kind)
	}
}

func TestProfileWhyOutput(t *testing.T) {
	profileCommandFixture(t)
	t.Setenv("USE", "local")
	var out, stderr bytes.Buffer
	if rc := runProfileWithWriters([]string{"why", "USE"}, &out, &stderr); rc != 0 {
		t.Fatalf("%d %s", rc, stderr.String())
	}
	for _, s := range []string{"make.defaults:2", `USE="ssl"`, "Environment", `"local"`} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("missing %q in %s", s, out.String())
		}
	}
}

func TestProfilePlanNamesChangedPrerequisites(t *testing.T) {
	r := profilePlan{}
	r.Before.Actions = []jsonAction{{ID: "old", CPV: "app-misc/old-1"}}
	r.After.Actions = []jsonAction{{ID: "new", CPV: "app-misc/new-1"}}
	r.Diff = &plandiff.Diff{Changes: []plandiff.Change{{
		Kind: "changed", Fields: []string{"prerequisites"},
		Before: &planvalidate.Action{Prerequisites: []string{"common", "old"}},
		After:  &planvalidate.Action{Prerequisites: []string{"common", "new"}},
	}}}
	rows := r.changes()
	if len(rows) != 1 || rows[0].detail != "prerequisites   -app-misc/old-1 +app-misc/new-1" {
		t.Fatal(rows)
	}
}
