package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/pythoncleaner"
	"github.com/airencracken/arise/internal/resolve"
)

func TestParsePythonCleanerOptions(t *testing.T) {
	tests := []struct {
		args []string
		want pythonCleanerOptions
	}{
		{[]string{"--check"}, pythonCleanerOptions{Check: true}},
		{[]string{"--pretend"}, pythonCleanerOptions{Pretend: true}},
		{[]string{"--fix"}, pythonCleanerOptions{Fix: true}},
		{[]string{"--resume"}, pythonCleanerOptions{Resume: true}},
	}
	for _, test := range tests {
		got, err := parsePythonCleanerOptions(test.args)
		if err != nil {
			t.Fatal(err)
		}
		if got != test.want {
			t.Fatalf("%v = %#v, want %#v", test.args, got, test.want)
		}
	}
	for _, args := range [][]string{nil, {"--check", "--fix"}, {"--fix", "--resume"}, {"--unknown"}} {
		if _, err := parsePythonCleanerOptions(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestPythonConsumerAvailabilityUsesConfiguredRepositories(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "dev-python", "Available")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "Available-1.ebuild"), []byte("EAPI=8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !pythonConsumerAvailable("dev-python/Available:0", []string{root}) {
		t.Fatal("available package reported missing")
	}
	for _, target := range []string{"dev-python/Gone:0", "../../escape", "bad"} {
		if pythonConsumerAvailable(target, []string{root}) {
			t.Fatalf("unavailable target accepted: %q", target)
		}
	}
}

func TestPythonConsumerRepairTargetPinsExactThenFallsBack(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "dev-python", "Available")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "Available-1.ebuild"), []byte("EAPI=8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	consumer := pythoncleaner.Consumer{
		CPV: "dev-python/Available-1", Atom: "dev-python/Available:0",
		SupportedTargets: []string{"python3_14"},
	}
	if got, ok := pythonConsumerRepairTarget(consumer, []string{"python3_14"}, pythonSourceReaders([]string{root})); !ok || got != "=dev-python/Available-1" {
		t.Fatalf("exact repair target = %q, %v", got, ok)
	}
	consumer.CPV = "dev-python/Available-0"
	if got, ok := pythonConsumerRepairTarget(consumer, []string{"python3_14"}, pythonSourceReaders([]string{root})); !ok || got != "dev-python/Available:0" {
		t.Fatalf("fallback repair target = %q, %v", got, ok)
	}
	consumer.CPV = "dev-python/Available-1"
	consumer.SupportedTargets = []string{"python3_13"}
	if got, ok := pythonConsumerRepairTarget(consumer, []string{"python3_14"}, pythonSourceReaders([]string{root})); !ok || got != "dev-python/Available:0" {
		t.Fatalf("unsupported exact target did not fall back = %q, %v", got, ok)
	}
	consumer = pythoncleaner.Consumer{CPV: "dev-python/Gone-1", Atom: "dev-python/Gone:0"}
	if got, ok := pythonConsumerRepairTarget(consumer, []string{"python3_14"}, pythonSourceReaders([]string{root})); ok || got != "" {
		t.Fatalf("missing repair target = %q, %v", got, ok)
	}
}

func TestPythonCleanerRepairCohortsRemainAtomic(t *testing.T) {
	plan := pythoncleaner.Plan{Stages: []pythoncleaner.Stage{
		{Name: "bootstrap-interpreters", Targets: []string{"dev-lang/python:3.14"}},
		{Name: "repair-cohort", Targets: []string{"=dev-python/A-1"}},
		{Name: "unavailable-consumers", Targets: []string{"dev-python/Gone-1"}},
		{Name: "validate-runtime"},
	}}
	got := pythonCleanerRepairCohorts(plan)
	want := [][]string{{"dev-lang/python:3.14"}, {"=dev-python/A-1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cohorts = %v, want %v", got, want)
	}
	got[0][0] = "mutated"
	if plan.Stages[0].Targets[0] != "dev-lang/python:3.14" {
		t.Fatal("cohort aliases immutable plan")
	}
}

func TestPythonCleanerResolveConfigDoesNotExpandToCompleteGraph(t *testing.T) {
	cfg := pythonCleanerResolveConfig()
	if !cfg.Update || !cfg.Reinstall || !cfg.ExplicitReinstall || !cfg.Oneshot || !cfg.Pretend {
		t.Fatalf("incomplete recovery flags: %#v", cfg)
	}
	if cfg.CompleteGraph {
		t.Fatal("recovery cohort expanded to complete graph")
	}
	live := pythonCleanerResolveConfig(false)
	if live.Pretend || !live.Reinstall || !live.Oneshot {
		t.Fatalf("live recovery config = %#v", live)
	}
}

func TestPythonCleanerResumeHelpersPreserveBoundariesAndIgnorePreferenceDrift(t *testing.T) {
	left := pythoncleaner.Policy{
		Targets: []string{"python3_14"}, SingleTarget: "python3_14",
		Preference: []string{"python3_13"},
	}
	right := left
	right.Preference = []string{"python3_14"}
	if !samePythonRepairPolicy(left, right) {
		t.Fatal("preference publication treated as repair policy drift")
	}
	right.Targets = []string{"python3_15"}
	if samePythonRepairPolicy(left, right) {
		t.Fatal("target policy drift accepted")
	}
	cohorts := [][]string{{"dev-python/A"}, {"dev-python/B", "dev-python/C"}}
	cloned := cloneStringCohorts(cohorts)
	flat := flattenStringCohorts(cloned)
	if !reflect.DeepEqual(flat, []string{"dev-python/A", "dev-python/B", "dev-python/C"}) {
		t.Fatalf("flat cohorts = %v", flat)
	}
	cloned[0][0] = "mutated"
	if cohorts[0][0] != "dev-python/A" {
		t.Fatal("cloned cohorts alias source")
	}
}

func TestPythonCleanerUnavailableIsCopied(t *testing.T) {
	plan := pythoncleaner.Plan{Stages: []pythoncleaner.Stage{{
		Name: "unavailable-consumers", Targets: []string{"dev-python/Gone-1"},
	}}}
	got := pythonCleanerUnavailable(plan)
	if !reflect.DeepEqual(got, []string{"dev-python/Gone-1"}) {
		t.Fatalf("unavailable = %v", got)
	}
	got[0] = "mutated"
	if plan.Stages[0].Targets[0] != "dev-python/Gone-1" {
		t.Fatal("unavailable result aliases plan")
	}
}

func TestPythonCleanerSelectUnavailableRemovalsIsExactAtomicAndBounded(t *testing.T) {
	action := func(raw string) resolve.PkgAction {
		parsed, err := atom.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return resolve.PkgAction{Atom: parsed, Action: "uninstall", Reason: "orphaned dependency"}
	}
	depclean := []resolve.PkgAction{
		action("dev-python/nspektr-0.4.0"),
		action("sys-kernel/kergen-0.1.5-r1"),
		action("app-misc/unrelated-1"),
		{},
	}
	got, err := pythonCleanerSelectUnavailableRemovals([]string{
		"sys-kernel/kergen-0.1.5-r1", "dev-python/nspektr-0.4.0",
	}, depclean)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"=dev-python/nspektr-0.4.0", "=sys-kernel/kergen-0.1.5-r1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removals = %v, want %v", got, want)
	}
	if _, err := pythonCleanerSelectUnavailableRemovals([]string{
		"dev-python/nspektr-0.4.0", "dev-python/not-orphaned-1",
	}, depclean); err == nil {
		t.Fatal("partial unavailable-removal cohort was accepted")
	}
}

func TestPythonCleanerRejectsStructuredMutationBeforeStateAccess(t *testing.T) {
	original := *jsonOutput
	*jsonOutput = true
	t.Cleanup(func() { *jsonOutput = original })
	for _, option := range []string{"--fix", "--resume"} {
		if code := runPythonCleaner([]string{option}); code != 2 {
			t.Fatalf("%s exit = %d", option, code)
		}
	}
}

func TestPythonCleanerFixPublishesPreferenceOnlyAfterRuntimeValidation(t *testing.T) {
	root, preference, companion := pythonCleanerFixFixture(t, "# keep\npython3.13\n", "#!/bin/sh\nexit 0\n")
	if code := runPythonCleaner([]string{"--fix"}); code != 0 {
		t.Fatalf("fix exit = %d", code)
	}
	data, err := os.ReadFile(preference)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "python3.14\n") || !strings.Contains(string(data), "# keep\n") {
		t.Fatalf("preference = %q", data)
	}
	if _, err := os.Stat(companion); !os.IsNotExist(err) {
		t.Fatalf("completed resume context remains under %s: %v", root, err)
	}
}

func TestPythonCleanerResumeRetiresOnlyCompletedExecutorCheckpoint(t *testing.T) {
	_, preference, companion := pythonCleanerFixFixture(t, "# keep\npython3.13\n", "#!/bin/sh\nexit 0\n")
	report, _, err := loadPythonCleanerState(preference)
	if err != nil {
		t.Fatal(err)
	}
	state := pythoncleaner.NewResumeState(report.Policy, pythoncleaner.ResumeStageValidate, nil, nil)
	if err := pythoncleaner.SaveResume(companion, state); err != nil {
		t.Fatal(err)
	}
	parsed, err := atom.Parse("dev-python/completed-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := resolve.SaveResume(*resumeFile, &resolve.ResolveResult{Install: []resolve.PkgAction{{Atom: parsed}}}); err != nil {
		t.Fatal(err)
	}
	if err := resolve.MarkResumeComplete(*resumeFile, parsed.String()); err != nil {
		t.Fatal(err)
	}
	if code := runPythonCleaner([]string{"--resume"}); code != 0 {
		t.Fatalf("resume exit = %d", code)
	}
	if _, err := os.Stat(*resumeFile); !os.IsNotExist(err) {
		t.Fatalf("completed executor checkpoint remains: %v", err)
	}
}

func TestPythonCleanerResumePreservesIncompleteExecutorCheckpoint(t *testing.T) {
	_, preference, companion := pythonCleanerFixFixture(t, "# keep\npython3.13\n", "#!/bin/sh\nexit 0\n")
	report, _, err := loadPythonCleanerState(preference)
	if err != nil {
		t.Fatal(err)
	}
	if err := pythoncleaner.SaveResume(companion,
		pythoncleaner.NewResumeState(report.Policy, pythoncleaner.ResumeStageValidate, nil, nil)); err != nil {
		t.Fatal(err)
	}
	parsed, err := atom.Parse("dev-python/incomplete-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := resolve.SaveResume(*resumeFile, &resolve.ResolveResult{Install: []resolve.PkgAction{{Atom: parsed}}}); err != nil {
		t.Fatal(err)
	}
	if code := runPythonCleaner([]string{"--resume"}); code != 1 {
		t.Fatalf("resume exit = %d", code)
	}
	remaining, err := resolve.LoadResume(*resumeFile)
	if err != nil || !reflect.DeepEqual(remaining, []string{parsed.String()}) {
		t.Fatalf("incomplete executor checkpoint changed: %v, %v", remaining, err)
	}
}

func TestPythonCleanerRuntimeFailurePreservesPreferenceAndCheckpoint(t *testing.T) {
	root, preference, companion := pythonCleanerFixFixture(t, "python3.13\n", "#!/bin/sh\necho broken >&2\nexit 7\n")
	if code := runPythonCleaner([]string{"--fix"}); code != 1 {
		t.Fatalf("fix exit = %d", code)
	}
	data, err := os.ReadFile(preference)
	if err != nil || string(data) != "python3.13\n" {
		t.Fatalf("preference changed after failed probe: %q %v", data, err)
	}
	state, err := pythoncleaner.LoadResume(companion)
	if err != nil {
		t.Fatal(err)
	}
	if state.Stage != pythoncleaner.ResumeStageValidate {
		t.Fatalf("checkpoint stage = %q", state.Stage)
	}
	if err := os.WriteFile(filepath.Join(root, "usr", "bin", "python3.14"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := runPythonCleaner([]string{"--resume"}); code != 0 {
		t.Fatalf("resume exit = %d", code)
	}
	data, err = os.ReadFile(preference)
	if err != nil || !strings.HasPrefix(string(data), "python3.14\n") {
		t.Fatalf("resume did not publish preference: %q %v", data, err)
	}
}

func pythonCleanerFixFixture(t *testing.T, preference, interpreter string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	configRoot := filepath.Join(root, "etc", "portage")
	vdbRoot := filepath.Join(root, "var", "db", "pkg")
	repository := filepath.Join(root, "var", "db", "repos", "gentoo")
	resumePath := filepath.Join(root, "var", "tmp", "arise", "resume")
	for _, directory := range []string{
		configRoot, vdbRoot, repository,
		filepath.Join(root, "etc", "python-exec"),
		filepath.Join(root, "usr", "bin"),
	} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(configRoot, "make.conf"), []byte(
		"PYTHON_TARGETS=\"python3_14\"\nPYTHON_SINGLE_TARGET=\"python3_14\"\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	preferencePath := filepath.Join(root, "etc", "python-exec", "python-exec.conf")
	if err := os.WriteFile(preferencePath, []byte(preference), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "usr", "bin", "python3.14"), []byte(interpreter), 0o755); err != nil {
		t.Fatal(err)
	}
	packagePath := filepath.Join(vdbRoot, "dev-lang", "python-3.14.6")
	if err := os.MkdirAll(packagePath, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"CONTENTS": "", "EAPI": "8\n", "SLOT": "3.14\n", "repository": "gentoo\n",
	} {
		if err := os.WriteFile(filepath.Join(packagePath, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldConfigRoot, oldVDB, oldRepo, oldResume := *portageConfigRoot, *vdbDir, *repoPath, *resumeFile
	oldPretend, oldJSON := *pretend, *jsonOutput
	*portageConfigRoot, *vdbDir, *repoPath, *resumeFile = configRoot, vdbRoot, repository, resumePath
	*pretend, *jsonOutput = false, false
	t.Setenv("ROOT", root)
	t.Cleanup(func() {
		*portageConfigRoot, *vdbDir, *repoPath, *resumeFile = oldConfigRoot, oldVDB, oldRepo, oldResume
		*pretend, *jsonOutput = oldPretend, oldJSON
	})
	return root, preferencePath, resumePath + ".python-cleaner"
}

func TestPythonCleanerRouteExists(t *testing.T) {
	command, args := selectCommand([]string{"python-cleaner", "--check"})
	if command != "python-cleaner" || !reflect.DeepEqual(args, []string{"--check"}) {
		t.Fatalf("route = %q %v", command, args)
	}
}

func TestPythonCleanerNeedsWorkIncludesEverySafetyDimension(t *testing.T) {
	clean := pythoncleaner.Report{
		Policy: pythoncleaner.Policy{Targets: []string{"python3_14"}, Preference: []string{"python3_14"}},
	}
	if pythonCleanerNeedsWork(clean) {
		t.Fatal("clean report needs work")
	}
	cases := []pythoncleaner.Report{
		{Policy: clean.Policy, Missing: []string{"python3_14"}},
		{Policy: clean.Policy, Consumers: []pythoncleaner.Consumer{{CPV: "dev-python/Foo-1"}}},
		{Policy: clean.Policy, Orphans: []pythoncleaner.Orphan{{Path: "/old"}}},
		{Policy: clean.Policy, OmittedOrphans: 1},
		{Policy: pythoncleaner.Policy{Targets: []string{"python3_14"}, Preference: []string{"python3_13"}}},
		{Policy: clean.Policy, Removals: []pythoncleaner.Removal{{Safe: true}}},
	}
	for index, report := range cases {
		if !pythonCleanerNeedsWork(report) {
			t.Errorf("case %d reported clean: %#v", index, report)
		}
	}
}

func TestPrintPythonCleanerReportShowsOrderedSafetyPlan(t *testing.T) {
	report := pythoncleaner.Report{
		Policy: pythoncleaner.Policy{
			Targets: []string{"python3_14"}, SingleTarget: "python3_14",
			Preference: []string{"python3_13", "python3_14"},
		},
		Interpreters: []pythoncleaner.Interpreter{{Target: "python3_14"}},
		Consumers: []pythoncleaner.Consumer{{
			CPV: "dev-python/Foo-1", Atom: "dev-python/Foo:0",
			Reasons: []pythoncleaner.Reason{{Kind: "stale-shebang", Target: "python3_13", Evidence: "/usr/bin/foo"}},
		}},
		Removals: []pythoncleaner.Removal{{
			Interpreter: pythoncleaner.Interpreter{CPV: "dev-lang/python-3.13.13"},
			Blockers:    []string{"python-exec preference"},
		}},
	}
	plan := pythoncleaner.BuildPlan(report)
	var output bytes.Buffer
	printPythonCleanerReport(&output, report, plan)
	for _, fragment := range []string{
		"Python policy targets: python3_14",
		"python-exec preference: python3_13, python3_14",
		"stale-shebang [python3_13]: /usr/bin/foo",
		"remove dev-lang/python-3.13.13: blocked (python-exec preference)",
		"validate-runtime",
		"switch-preference",
	} {
		if !strings.Contains(output.String(), fragment) {
			t.Fatalf("output missing %q:\n%s", fragment, output.String())
		}
	}
}

func TestPrintPythonCleanerReportColorizesActionsAndStatusWithoutChangingText(t *testing.T) {
	report := pythoncleaner.Report{
		Policy: pythoncleaner.Policy{Targets: []string{"python3_14"}, Preference: []string{"python3_13"}},
		Consumers: []pythoncleaner.Consumer{{
			CPV: "dev-python/example-1", Atom: "dev-python/example:0",
			Reasons: []pythoncleaner.Reason{{Kind: "stale-python-path", Target: "python3_13", Evidence: "python3.13"}},
		}},
		Removals: []pythoncleaner.Removal{{Interpreter: pythoncleaner.Interpreter{CPV: "dev-lang/python-3.13"}, Safe: true}},
	}
	plan := pythoncleaner.BuildPlan(report)
	previous := color.UseColor
	t.Cleanup(func() { color.UseColor = previous })

	color.UseColor = false
	var plain bytes.Buffer
	printPythonCleanerReport(&plain, report, plan)
	color.UseColor = true
	var colored bytes.Buffer
	printPythonCleanerReport(&colored, report, plan)

	if !strings.Contains(colored.String(), "\x1b[") {
		t.Fatalf("colored cleaner report contains no ANSI styles: %q", colored.String())
	}
	ansi := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	if got := ansi.ReplaceAllString(colored.String(), ""); got != plain.String() {
		t.Fatalf("color changed cleaner report text:\ncolored: %q\nplain: %q", got, plain.String())
	}
}

func TestPythonCleanerCheckBrokenInterpreter(t *testing.T) {
	root, _, companion := pythonCleanerFixFixture(t, "python3.14\n", "#!/bin/sh\nexit 0\n")
	path := filepath.Join(root, "usr/bin/python3.14")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"unexecutable", "missing", "escaped"} {
		switch mode {
		case "missing":
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		case "escaped":
			if err := os.Symlink("/bin/sh", path); err != nil {
				t.Fatal(err)
			}
		}
		for _, jsonMode := range []bool{false, true} {
			*jsonOutput = jsonMode
			out, code := captureInfoOutput(t, func() int { return runPythonCleaner([]string{"--check"}) })
			if code != 1 || !strings.Contains(out, "dev-lang/python:3.14") || (jsonMode && !strings.Contains(out, "\"needs_work\": true")) {
				t.Errorf("%s JSON=%v exit %d: %s", mode, jsonMode, code, out)
			}
		}
	}
	if _, err := os.Stat(companion); !os.IsNotExist(err) {
		t.Fatalf("check wrote checkpoint: %v", err)
	}
}

func TestPythonCleanerProbeOptIn(t *testing.T) {
	root, _, _ := pythonCleanerFixFixture(t, "python3.14\n", "#!/bin/sh\necho 'cannot load encodings' >&2\ntouch \"$0.ran\"\nexit 8\n")
	if code := runPythonCleaner([]string{"--check"}); code != 0 {
		t.Fatalf("check exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "usr/bin/python3.14.ran")); !os.IsNotExist(err) {
		t.Fatal("static check executed Python")
	}
	out, code := captureInfoOutput(t, func() int { return runPythonCleaner([]string{"--check", "--probe"}) })
	if code != 1 || !strings.Contains(out, "cannot load encodings") || !strings.Contains(out, "dev-lang/python:3.14") {
		t.Fatalf("probe exit %d: %s", code, out)
	}
}

func TestPythonCleanerRecreatesMissingPreference(t *testing.T) {
	_, path, _ := pythonCleanerFixFixture(t, "python3.14\n", "#!/bin/sh\nexit 0\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if code := runPythonCleaner([]string{"--check"}); code != 1 {
		t.Fatalf("missing exit %d", code)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("check created preference directory")
	}
	if code := runPythonCleaner([]string{"--fix"}); code != 0 {
		t.Fatalf("fix exit %d", code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "python3.14\n" {
		t.Fatalf("preference=%q %v", data, err)
	}
}

func TestPythonCleanerIncompleteInventoryWithholdsPlan(t *testing.T) {
	root, _, checkpoint := pythonCleanerFixFixture(t, "python3.13\n", "#!/bin/sh\nexit 0\n")
	if err := os.Remove(filepath.Join(root, "var/db/pkg/dev-lang/python-3.14.6/CONTENTS")); err != nil {
		t.Fatal(err)
	}
	*jsonOutput = true
	out, code := captureInfoOutput(t, func() int { return runPythonCleaner([]string{"--check"}) })
	var doc struct {
		Schema   int
		Complete bool
		Plan     pythoncleaner.Plan
		Report   pythoncleaner.Report
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 1 || doc.Schema != 2 || doc.Complete || len(doc.Report.InventoryIssues) == 0 || len(doc.Plan.Stages) != 0 {
		t.Fatalf("partial inventory %d: %s %v", code, out, err)
	}
	*jsonOutput = false
	if code := runPythonCleaner([]string{"--fix"}); code != 1 {
		t.Fatalf("fix exit %d", code)
	}
	if _, err := os.Stat(checkpoint); !os.IsNotExist(err) {
		t.Fatal("started repair with incomplete VDB")
	}
}

func TestPythonCleanerPreservesForeignCheckpoint(t *testing.T) {
	_, path, checkpoint := pythonCleanerFixFixture(t, "python3.13\n", "#!/bin/sh\nexit 0\n")
	report, _, err := loadPythonCleanerState(path)
	if err != nil {
		t.Fatal(err)
	}
	state := pythoncleaner.NewResumeState(report.Policy, pythoncleaner.ResumeStageValidate, nil, nil).WithContext(t.TempDir(), *vdbDir, false)
	if err := pythoncleaner.SaveResume(checkpoint, state); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"--fix", "--resume"} {
		if code := runPythonCleaner([]string{mode}); code != 1 {
			t.Fatalf("%s exit %d", mode, code)
		}
		if saved, err := pythoncleaner.LoadResume(checkpoint); err != nil || saved.PlanSHA256 != state.PlanSHA256 {
			t.Fatalf("lost checkpoint: %v %v", saved, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "python3.13\n" {
			t.Fatal("changed preference")
		}
	}
}

func TestPythonCleanerUnavailableRequiresExplicitRemoval(t *testing.T) {
	root, path, checkpoint := pythonCleanerFixFixture(t, "python3.13\n", "#!/bin/sh\nexit 0\n")
	if _, err := parsePythonCleanerOptions([]string{"--check", "--remove-unavailable"}); err == nil {
		t.Fatal("accepted removal with check")
	}
	pkg := filepath.Join(root, "var/db/pkg/dev-python/missing-1")
	if err := os.MkdirAll(pkg, 0755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"repository": "gentoo", "SLOT": "0", "EAPI": "8", "CONTENTS": "obj /usr/lib/python3.13/site-packages/old.py digest 1\n"} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if code := runPythonCleaner([]string{"--fix"}); code != 1 {
		t.Fatalf("fix exit %d", code)
	}
	if state, err := pythoncleaner.LoadResume(checkpoint); err != nil || state.Stage != pythoncleaner.ResumeStageValidate {
		t.Fatalf("checkpoint %v %v", state, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "python3.13\n" {
		t.Fatal("changed preference")
	}
	if _, err := os.Stat(pkg); err != nil {
		t.Fatal(err)
	}
}
func TestUnavailableRequiresReadableOrigin(t *testing.T) {
	db, repo := t.TempDir(), t.TempDir()
	const cpv = "dev-python/retired-1"
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(stage string, wantOK bool) {
		t.Helper()
		if err := requireConsumerOrigins(db, []string{repo}, []string{cpv}); (err == nil) != wantOK {
			t.Fatalf("%s: %v", stage, err)
		}
	}
	write(filepath.Join(db, cpv, "repository"), "overlay\n")
	write(filepath.Join(repo, "profiles/repo_name"), "gentoo\n")
	check("wrong origin", false)
	write(filepath.Join(repo, "profiles/repo_name"), "overlay\n")
	check("missing category", false)
	write(filepath.Join(repo, "dev-python/other/other-1.ebuild"), "EAPI=8")
	check("retired", true)
	write(filepath.Join(repo, "dev-python/retired/retired-2.ebuild"), "EAPI=8")
	check("source returned during repair", false)
}
func TestCleanerCannotRetirePendingWorldSelection(t *testing.T) {
	_, preference, companion := pythonCleanerFixFixture(t, "# keep\npython3.13\n", "#!/bin/sh\nexit 0\n")
	report, _, err := loadPythonCleanerState(preference)
	if err != nil {
		t.Fatal(err)
	}
	if err := pythoncleaner.SaveResume(companion, pythoncleaner.NewResumeState(report.Policy, pythoncleaner.ResumeStageValidate, nil, nil)); err != nil {
		t.Fatal(err)
	}
	a := planTestAtom(t, "cat/other-1")
	if err := resolve.SaveResumeWithWorldSelections(*resumeFile, &resolve.ResolveResult{Install: []resolve.PkgAction{{Atom: a}}}, []string{"cat/other"}); err != nil {
		t.Fatal(err)
	}
	if err := resolve.MarkResumeComplete(*resumeFile, a.String()); err != nil {
		t.Fatal(err)
	}
	if code := runPythonCleaner([]string{"--resume"}); code == 0 {
		t.Fatal("accepted foreign checkpoint")
	}
	if _, selections, err := resolve.LoadResumeWithWorldSelections(*resumeFile); err != nil || !reflect.DeepEqual(selections, []string{"cat/other"}) {
		t.Fatalf("world selection lost: %v %v", selections, err)
	}
}

func TestPythonRepairSourceEvidence(t *testing.T) {
	root := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	c := pythoncleaner.Consumer{Atom: "dev-python/probe:0", CPV: "dev-python/probe-1", SupportedTargets: []string{"python3_14"}}
	check := func(want string) {
		t.Helper()
		target, ok := pythonConsumerRepairTarget(c, c.SupportedTargets, pythonSourceReaders([]string{root}))
		if target != want || ok != (want != "") {
			t.Errorf("got %q, %v, want %q", target, ok, want)
		}
	}
	write("dev-python/probe/other-1.ebuild", "EAPI=8\n")
	write("dev-python/probe/probe-2junk.ebuild", "EAPI=8\n")
	check("")
	write("dev-python/probe/probe-1.ebuild", "EAPI=99\n")
	check("")
	write("recipe", "EAPI=9\n")
	if err := os.Symlink("../../recipe", filepath.Join(root, "dev-python/probe/probe-2.ebuild")); err != nil {
		t.Fatal(err)
	}
	check(c.Atom)
	write("dev-python/probe/probe-1.ebuild", "EAPI=8\n")
	check("=" + c.CPV)
	write("profiles/categories", "other\n")
	check("")
	// A blocked rebuild is never sufficient evidence that the package is gone.
	if !pythonConsumerAvailable(c.Atom, []string{root}) {
		t.Fatal("lost removal guard for excluded package")
	}
}
