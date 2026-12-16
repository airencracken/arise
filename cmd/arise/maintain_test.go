package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/worldmaint"
)

func TestMaintainWorldPlanSchemaAndDigestAreDeterministic(t *testing.T) {
	originalWorld := *worldFile
	*worldFile = "/test/world"
	t.Cleanup(func() { *worldFile = originalWorld })
	report := worldmaint.Report{
		Entries: []string{"cat/missing"},
		Issues:  []worldmaint.Issue{{Entry: "cat/missing", Kind: worldmaint.Unavailable, Message: `"cat/missing" has no available ebuilds`}},
		Actions: []worldmaint.Action{{Action: "remove", Entry: "cat/missing", Reason: worldmaint.Unavailable}},
	}
	first := newMaintainWorldDocument(report, strings.Repeat("a", 64))
	second := newMaintainWorldDocument(report, strings.Repeat("a", 64))
	if first.PlanSHA256 != second.PlanSHA256 || len(first.PlanSHA256) != 64 {
		t.Fatalf("non-deterministic digest: %q %q", first.PlanSHA256, second.PlanSHA256)
	}
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var decoded maintainWorldDocument
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Schema != 1 || decoded.Operation != "maintain-world" || !decoded.Complete ||
		decoded.Summary != (maintainWorldSummary{Entries: 1, Issues: 1, Actions: 1}) {
		t.Fatalf("schema contract=%#v", decoded)
	}
}

func TestMaintainWorldPlanDigestBindsStateAndActions(t *testing.T) {
	base := maintainWorldDocument{
		Schema: 1, Operation: "maintain-world", Complete: true, StateSHA256: strings.Repeat("a", 64),
		Entries: []string{"cat/missing"},
		Actions: []worldmaint.Action{{Action: "remove", Entry: "cat/missing", Reason: worldmaint.Unavailable}},
	}
	first := maintainWorldPlanSHA256(base)
	changedState := base
	changedState.StateSHA256 = strings.Repeat("b", 64)
	changedAction := base
	changedAction.Actions = []worldmaint.Action{{Action: "remove", Entry: "cat/other", Reason: worldmaint.Unavailable}}
	if first == maintainWorldPlanSHA256(changedState) || first == maintainWorldPlanSHA256(changedAction) {
		t.Fatal("authorization digest did not bind state and actions")
	}
}

func TestMaintainCommandExists(t *testing.T) {
	command, args := selectCommand([]string{"maintain", "world", "--check"})
	if command != "maintain" || !reflect.DeepEqual(args, []string{"world", "--check"}) {
		t.Fatalf("selectCommand=%q %v", command, args)
	}
}

func TestMaintainWorldFixRepairsDirectlyAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	worldPath := filepath.Join(root, "world")
	vdbRoot := filepath.Join(root, "vdb")
	repoRoot := filepath.Join(root, "repo")
	configRoot := filepath.Join(root, "etc", "portage")
	plans := filepath.Join(root, "plans")
	for _, directory := range []string{vdbRoot, filepath.Join(repoRoot, "metadata", "md5-cache"), configRoot, plans} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(worldPath, []byte("cat/missing\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	restore := setMaintainGlobals(t, worldPath, vdbRoot, repoRoot, configRoot, plans)
	defer restore()

	if code := runMaintain([]string{"world", "--fix"}); code != 0 {
		t.Fatalf("direct repair exit=%d", code)
	}
	data, err := os.ReadFile(worldPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("world after repair=%q", data)
	}
	info, err := os.Stat(worldPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("world mode=%#o, want 0640", info.Mode().Perm())
	}
	if code := runMaintain([]string{"world", "--check"}); code != 0 {
		t.Fatalf("clean second check exit=%d", code)
	}
}

func TestMaintainWorldFixAcceptsFreshApprovedPlan(t *testing.T) {
	root := t.TempDir()
	worldPath := filepath.Join(root, "world")
	vdbRoot := filepath.Join(root, "vdb")
	repoRoot := filepath.Join(root, "repo")
	configRoot := filepath.Join(root, "etc", "portage")
	plans := filepath.Join(root, "plans")
	for _, directory := range []string{vdbRoot, filepath.Join(repoRoot, "metadata", "md5-cache"), configRoot, plans} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(worldPath, []byte("cat/missing\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	restore := setMaintainGlobals(t, worldPath, vdbRoot, repoRoot, configRoot, plans)
	defer restore()

	*pretend = true
	*savePlan = "repair"
	if code := runMaintain([]string{"world", "--fix"}); code != 0 {
		t.Fatalf("pretend plan exit=%d", code)
	}
	planPath := filepath.Join(plans, "repair.json")
	if _, err := os.Stat(planPath); err != nil {
		t.Fatalf("saved plan: %v", err)
	}

	*pretend = false
	*savePlan = ""
	*approvePlan = planPath
	if code := runMaintain([]string{"world", "--fix"}); code != 0 {
		t.Fatalf("approved repair exit=%d", code)
	}
	data, err := os.ReadFile(worldPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("world after repair=%q", data)
	}
}

func TestMaintainWorldRejectsStaleApprovedPlan(t *testing.T) {
	root := t.TempDir()
	worldPath := filepath.Join(root, "world")
	vdbRoot := filepath.Join(root, "vdb")
	repoRoot := filepath.Join(root, "repo")
	configRoot := filepath.Join(root, "config")
	plans := filepath.Join(root, "plans")
	for _, directory := range []string{vdbRoot, filepath.Join(repoRoot, "metadata", "md5-cache"), configRoot, plans} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(worldPath, []byte("cat/missing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	restore := setMaintainGlobals(t, worldPath, vdbRoot, repoRoot, configRoot, plans)
	defer restore()
	*pretend, *savePlan = true, "stale"
	if code := runMaintain([]string{"world", "--fix"}); code != 0 {
		t.Fatalf("save plan exit=%d", code)
	}
	if err := os.WriteFile(worldPath, []byte("cat/missing\ncat/other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	*pretend, *savePlan, *approvePlan = false, "", filepath.Join(plans, "stale.json")
	if code := runMaintain([]string{"world", "--fix"}); code == 0 {
		t.Fatal("stale plan unexpectedly authorized repair")
	}
	data, err := os.ReadFile(worldPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "cat/missing\ncat/other\n" {
		t.Fatalf("stale repair mutated world: %q", data)
	}
}

func TestMaintainWorldRejectsConcurrentChangeAtLockBoundary(t *testing.T) {
	root := t.TempDir()
	worldPath, vdbRoot := filepath.Join(root, "world"), filepath.Join(root, "vdb")
	repoRoot, configRoot, plans := filepath.Join(root, "repo"), filepath.Join(root, "config"), filepath.Join(root, "plans")
	for _, directory := range []string{vdbRoot, filepath.Join(repoRoot, "metadata", "md5-cache"), configRoot, plans} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(worldPath, []byte("cat/missing\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	restore := setMaintainGlobals(t, worldPath, vdbRoot, repoRoot, configRoot, plans)
	defer restore()
	previousHook := maintainWorldBeforeLock
	maintainWorldBeforeLock = func() error {
		return os.WriteFile(worldPath, []byte("cat/missing\ncat/concurrent\n"), 0o640)
	}
	defer func() { maintainWorldBeforeLock = previousHook }()
	if code := runMaintain([]string{"world", "--fix"}); code == 0 {
		t.Fatal("concurrent change was accepted")
	}
	data, err := os.ReadFile(worldPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "cat/missing\ncat/concurrent\n" {
		t.Fatalf("concurrent state was overwritten: %q", data)
	}
}

func TestMaintainWorldInterruptionBeforeLockHasZeroMutation(t *testing.T) {
	root := t.TempDir()
	worldPath, vdbRoot := filepath.Join(root, "world"), filepath.Join(root, "vdb")
	repoRoot, configRoot, plans := filepath.Join(root, "repo"), filepath.Join(root, "config"), filepath.Join(root, "plans")
	for _, directory := range []string{vdbRoot, filepath.Join(repoRoot, "metadata", "md5-cache"), configRoot, plans} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	original := []byte("cat/missing\n")
	if err := os.WriteFile(worldPath, original, 0o640); err != nil {
		t.Fatal(err)
	}
	restore := setMaintainGlobals(t, worldPath, vdbRoot, repoRoot, configRoot, plans)
	defer restore()
	previousHook := maintainWorldBeforeLock
	maintainWorldBeforeLock = func() error { return errors.New("interrupted") }
	defer func() { maintainWorldBeforeLock = previousHook }()
	if code := runMaintain([]string{"world", "--fix"}); code == 0 {
		t.Fatal("interruption was ignored")
	}
	data, err := os.ReadFile(worldPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data, original) {
		t.Fatalf("interrupted repair mutated world: %q", data)
	}
}

func setMaintainGlobals(t *testing.T, worldPath, vdbRoot, repoRoot, configRoot, plans string) func() {
	t.Helper()
	oldWorld, oldVDB, oldRepo, oldConfig, oldPlans := *worldFile, *vdbDir, *repoPath, *portageConfigRoot, *planDir
	oldPretend, oldJSON, oldSave, oldApprove, oldDigest := *pretend, *jsonOutput, *savePlan, *approvePlan, *approvePlanSHA256
	*worldFile, *vdbDir, *repoPath, *portageConfigRoot, *planDir = worldPath, vdbRoot, repoRoot, configRoot, plans
	*pretend, *jsonOutput, *savePlan, *approvePlan, *approvePlanSHA256 = false, false, "", "", ""
	return func() {
		*worldFile, *vdbDir, *repoPath, *portageConfigRoot, *planDir = oldWorld, oldVDB, oldRepo, oldConfig, oldPlans
		*pretend, *jsonOutput, *savePlan, *approvePlan, *approvePlanSHA256 = oldPretend, oldJSON, oldSave, oldApprove, oldDigest
	}
}

func TestMaintainWorldUnknownEAPI(t *testing.T) {
	root := t.TempDir()
	repo, worldPath := filepath.Join(root, "repo"), filepath.Join(root, "world")
	vdbRoot, config := filepath.Join(root, "vdb"), filepath.Join(root, "etc/portage")
	for _, dir := range []string{vdbRoot, config, filepath.Join(repo, "cat/tool")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "cat/tool/tool-1.ebuild"), []byte("EAPI=future\n"), 0644); err != nil {
		t.Fatal(err)
	}
	original := "=cat/tool-1:2\n"
	if err := os.WriteFile(worldPath, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	defer setMaintainGlobals(t, worldPath, vdbRoot, repo, config, t.TempDir())()
	for _, mode := range []string{"--check", "--fix"} {
		run := func() int { return runMaintain([]string{"world", mode}) }
		*jsonOutput = false
		*pretend = mode == "--fix"
		text, code := captureInfoOutput(t, run)
		if (code == 0) != *pretend || !strings.Contains(text, "unverified") || !strings.Contains(text, "future") || strings.Contains(text, "World file is clean") {
			t.Errorf("%s text %q status %d", mode, text, code)
		}
		*jsonOutput = true
		text, code = captureInfoOutput(t, run)
		var doc maintainWorldDocument
		if err := json.Unmarshal([]byte(text), &doc); err != nil || doc.Complete || len(doc.Actions) != 0 || len(doc.Issues) != 1 || doc.Issues[0].Kind != "unverified" || !reflect.DeepEqual(doc.ResultEntries, []string{"=cat/tool-1:2"}) {
			t.Errorf("%s json %q status %d (%v)", mode, text, code, err)
		}
	}
	*pretend, *jsonOutput = false, false
	text, code := captureInfoOutput(t, func() int { return runMaintain([]string{"world", "--fix"}) })
	if code != 1 || !strings.Contains(text, "unverified") {
		t.Errorf("unresolved fix %q status %d", text, code)
	}
	if data, err := os.ReadFile(worldPath); err != nil || string(data) != original {
		t.Errorf("world %q: %v", data, err)
	}
	// The incomplete result must remain machine readable when a separate
	// repair succeeds in the same invocation.
	if err := os.WriteFile(worldPath, []byte(original+"cat/gone\n"), 0644); err != nil {
		t.Fatal(err)
	}
	*jsonOutput = true
	text, code = captureInfoOutput(t, func() int { return runMaintain([]string{"world", "--fix"}) })
	var doc maintainWorldDocument
	if err := json.Unmarshal([]byte(text), &doc); err != nil || code != 1 || doc.Complete || len(doc.Actions) != 1 || doc.Actions[0].Entry != "cat/gone" {
		t.Errorf("mixed fix %q status %d: %v", text, code, err)
	}
	if data, err := os.ReadFile(worldPath); err != nil || string(data) != original {
		t.Errorf("mixed world %q: %v", data, err)
	}
	if err := os.WriteFile(worldPath, []byte(original+"cat/gone\n"), 0644); err != nil {
		t.Fatal(err)
	}
	*jsonOutput = false
	text, code = captureInfoOutput(t, func() int { return runMaintain([]string{"world", "--fix"}) })
	if code != 1 || !strings.Contains(text, "Unverified entries remain") || strings.Contains(text, "Repaired world file:") {
		t.Errorf("partial success %q status %d", text, code)
	}
}

func TestWorldPlanBindsEclasses(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	for _, name := range []string{"eclass/base.eclass", "metadata/layout.conf"} {
		path := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		state := func() string {
			hash, err := maintainWorldStateSHA256(filepath.Join(root, "world"), filepath.Join(root, "vdb"), filepath.Join(root, "etc/portage"), []string{repo})
			if err != nil {
				t.Fatal(err)
			}
			return hash
		}
		if err := os.WriteFile(path, []byte("a"), 0644); err != nil {
			t.Fatal(err)
		}
		initial := state()
		if err := os.WriteFile(path, []byte("b"), 0644); err != nil {
			t.Fatal(err)
		}
		if state() == initial {
			t.Errorf("state ignored change in %s", name)
		}
	}
}
