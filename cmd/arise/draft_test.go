package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDraftStorage(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	names, err := listDrafts()
	if err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	set, err := draftArgs([]string{"@world", "=cat/tool-1:2::overlay", "--use", "cat/lib:0 -foo bar", "--remove", "=cat/left-3::gentoo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../test", "/tmp/escaped", "-opt", "a\nb", strings.Repeat("a", 65)} {
		if saveDraft(name, set) == nil {
			t.Fatal(name)
		}
	}
	if _, err := os.Stat(filepath.Join(base, "arise")); !os.IsNotExist(err) {
		t.Fatal("unexpected write", err)
	}
	if err := saveDraft("test.1", set); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "arise/drafts/test.1.json")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if err := saveDraft("test.1", pendingSet{"@world": {target: "@world"}}); err == nil {
		t.Fatal("overwrote existing draft")
	}
	got, err := loadDraft("test.1")
	if err != nil || !reflect.DeepEqual(got, set) {
		t.Fatal(got, err)
	}
	if err := os.Symlink("test.1.json", filepath.Join(filepath.Dir(file), "link.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDraft("link"); err == nil {
		t.Fatal("followed symlink")
	}
	if got, err := listDrafts(); err != nil || !slices.Equal(got, []string{"test.1"}) {
		t.Fatal(got, err)
	}
	for _, data := range []string{
		`{"schema":1,"requests":[{"target":"cat/a"}],"digest":"old"}`,
		`{"schema":1,"requests":[{"target":"cat/a","approved":true}]}`,
		`{"schema":2,"requests":[{"target":"cat/a"}]}`,
		`{"schema":1,"requests":[{"target":"cat/a"}]}{}`,
		strings.Repeat(" ", maxDraftBytes) + `{"schema":1,"requests":[{"target":"cat/a"}]}`,
	} {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadDraft("test.1"); err == nil {
			t.Fatal("accepted malformed draft")
		}
	}
}

func TestDraftRejectsUnsafeRequests(t *testing.T) {
	for _, args := range [][]string{
		{}, {"--remove", "@world"}, {"--remove", "cat/tool"}, {"--remove", "=cat/a-1", "--use", "cat/a:0 foo"},
		{"cat/a", "--remove", "=cat/a-2"}, {"--nodeps"}, {"cat/a", "--use", "cat/a flag"},
		{"cat/a", "--use", "cat/a:0 flag -flag"}, {"cat/a", "--use", "cat/a:0 bad?"},
		{"cat/a", "--use", "cat/a:0 foo", "cat/b", "--use", "cat/a:0 -foo"},
	} {
		if _, err := draftArgs(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestDraftCLI(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p, j := *pretend, *jsonOutput
	defer func() { *pretend, *jsonOutput = p, j }()
	*pretend, *jsonOutput = true, true
	var out bytes.Buffer
	args := []string{"save", "test", "cat/a"}
	if runDraft(t.Context(), &out, args) == nil {
		t.Fatal("saved while pretending")
	}
	if _, err := loadDraft("test"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	*pretend = false
	if err := runDraft(t.Context(), &out, args); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) {
		t.Fatal(out.String())
	}
	saved := out.String()
	out.Reset()
	if err := runDraft(t.Context(), &out, []string{"show", "test"}); err != nil || out.String() != saved {
		t.Fatal(err, out.String())
	}
	if err := runDraft(t.Context(), &out, []string{"preview", "test", "--without", "cat/missing"}); err == nil {
		t.Fatal("missing request")
	}
}

func TestDecisionCostIdentityAndCoverage(t *testing.T) {
	a := jsonAction{CPV: "cat/tool-1", Slot: "0", Repository: "gentoo", Domain: "ROOT", UseEnabled: []string{"foo"}}
	full := pendingReview{plan: jsonPlan{Actions: []jsonAction{a, a}}, cost: explorePlan{costs: []buildCost{{}, {timed: true, elapsed: 42 * time.Second}}}}
	other := pendingReview{plan: jsonPlan{Actions: []jsonAction{a}}}
	other.plan.Actions[0].Reason = "shared dependency"
	d := decisionCosts{Without: "cat/tool", Dropped: uniqueBuilds(full, other), Added: uniqueBuilds(other, full)}
	if len(d.Dropped) != 1 || len(d.Added) != 0 || !strings.Contains(d.summary(), "42s saved") {
		t.Fatal(d.text())
	}
	for _, change := range []func(*jsonAction){
		func(b *jsonAction) { b.Repository = "local" }, func(b *jsonAction) { b.Domain = "BROOT" },
		func(b *jsonAction) { b.CPV = "cat/tool-2" }, func(b *jsonAction) { b.UseEnabled = nil },
		func(b *jsonAction) { b.Slot = "2" },
	} {
		b := a
		change(&b)
		other.plan.Actions[0] = b
		d.Dropped = uniqueBuilds(full, other)
		d.Added = uniqueBuilds(other, full)
		if len(d.Dropped) != 2 || len(d.Added) != 1 || !strings.Contains(d.text(), "42s estimated") || !strings.Contains(d.summary(), "net time unknown") || strings.Contains(d.summary(), "saved") {
			t.Fatal(d.text())
		}
	}
}
