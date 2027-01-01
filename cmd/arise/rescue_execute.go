package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

type rescueStep struct {
	rescueStage
	operation string
	findings  int
}

func (p rescueApproval) steps() []rescueStep {
	var steps []rescueStep
	if c := p.Cleanup; c != nil {
		step := rescueStep{operation: "uninstall", findings: c.After}
		step.Targets = c.Targets
		for _, item := range c.Results {
			step.Actions = append(step.Actions, jsonAction{Action: "uninstall", CPV: item.CPV, Slot: item.Slot, Subslot: item.Subslot, Repository: item.Repository, Domain: "ROOT"})
		}
		steps = append(steps, step)
	}
	for _, stage := range p.Stages {
		if len(stage.Actions) > 0 {
			steps = append(steps, rescueStep{rescueStage: stage, operation: "install", findings: len(stage.Deferred)})
		}
	}
	return steps
}

// Keep native approval, locking, journaling and lifecycle handling in the
// normal CLI paths. Pin the running executable even when upgrading Arise.
func (p rescueApproval) command(ctx context.Context, s rescueStep, flags ...string) *exec.Cmd {
	args := slices.Clone(p.Options)
	if s.operation == "install" {
		args = append(args, "--complete-graph", "--oneshot")
		if p.Search != nil && p.Search.InstalledDependencies {
			args = append(args, "--deep", "--dynamic-deps=false")
		}
	}
	args = append(args, flags...)
	args = append(args, s.operation)
	args = append(args, s.Targets...)
	cmd := exec.CommandContext(ctx, "/proc/self/exe", args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.Stderr = os.Stderr
	return cmd
}

// The native preview also includes diagnostics about pre-existing damage.
// Compare the hook risks separately so an unrelated diagnostic cannot
// invalidate the review or mask a newly endangered package.
func removalWarnings(warnings []string) []string {
	var result []string
	for _, w := range warningsForDisplay(warnings, false) {
		if strings.HasPrefix(w, resolve.RemovalWarningPrefix) {
			result = append(result, w)
		}
	}
	slices.Sort(result)
	return result
}

func (s rescueStep) matches(plan jsonPlan) error {
	if !plan.Complete || !plan.Resolution.Verified || plan.Resolution.Verification != resolve.VerificationVerified || len(plan.Conflicts) > 0 || plan.Error != "" || plan.Operation != s.operation || !slices.Equal(s.Targets, plan.Targets) {
		return fmt.Errorf("no complete verified %s plan for the reviewed targets", s.operation)
	}
	actions, extra := plan.Actions, plan.Uninstall
	if s.operation == "uninstall" {
		actions, extra = extra, actions
	}
	// The child prints previewActions for installs. Compare the same fields
	// as jsonActions in the approval, without modifying the child's preview.
	if len(extra) != 0 || !slices.EqualFunc(actions, s.Actions, func(actual, reviewed jsonAction) bool {
		if s.operation == "install" {
			actual.ID = ""
			actual.PhaseEnvRepair = false
		}
		return reflect.DeepEqual(actual, reviewed)
	}) {
		return fmt.Errorf("%s actions differ from the reviewed rescue stage. Replan before continuing", s.operation)
	}
	if !slices.Equal(removalWarnings(plan.Warnings), removalWarnings(s.Warnings)) {
		return fmt.Errorf("removal hook warnings differ from the reviewed rescue stage. Replan before continuing")
	}
	if len(plan.PlanSHA256) != 64 {
		return fmt.Errorf("missing stage approval digest")
	}
	return nil
}

func (p rescueApproval) review(ctx context.Context, s rescueStep, before rescueState) (string, error) {
	data, err := p.command(ctx, s, "--pretend", "--json").Output()
	if err != nil {
		return "", fmt.Errorf("%s preview: %w", s.operation, err)
	}
	var plan jsonPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		return "", err
	}
	if err := s.matches(plan); err != nil {
		return "", err
	}
	// Bind the child approval to the reviewed VDB, policy and recipes. Child
	// transactions recheck their own digest at the mutation boundary.
	state, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, s.sources)
	if err != nil {
		return "", err
	}
	current, err := p.snapshot()
	if err != nil {
		return "", err
	}
	if state != plan.StateSHA256 || current.digest() != before.digest() {
		return "", fmt.Errorf("state changed during %s preview", s.operation)
	}
	return plan.PlanSHA256, nil
}

func (p rescueApproval) execute(ctx context.Context, before rescueState, path string) error {
	steps := p.steps()
	for i, s := range steps {
		fmt.Printf("\nStage %d of %d  |  %s  |  %s\n", i+1, len(steps), s.operation, reportCount(len(s.Actions), "package"))
		if err := checkRescueQueues(p.Root); err != nil {
			return err
		}
		old, err := checkedRescueInventory(ctx, *vdbDir)
		if err != nil {
			return err
		}
		digest, err := p.review(ctx, s, before)
		if err != nil {
			return err
		}
		checkpoint := filepath.Join(*workDir, fmt.Sprintf("rescue-%s-%d.resume", filepath.Base(path), i+1))
		cmd := p.command(ctx, s, "--approve-plan-sha256="+digest, "--resume-file="+checkpoint)
		cmd.Stdout = os.Stdout
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("stage %d %s: %w", i+1, s.operation, err)
		}
		before, err = p.validateStep(ctx, s, before, old)
		if err != nil {
			return fmt.Errorf("stage %d validation: %w", i+1, err)
		}
		fmt.Printf("Verified installed records. Dependency findings remaining  %d\n", s.findings)
	}
	return p.verifyResult(ctx)
}

func (p rescueApproval) verifyResult(ctx context.Context) error {
	report, err := diagnoseRescue(ctx, p.Root, *vdbDir)
	if err != nil {
		return err
	}
	if err := p.checkReport(report); err != nil {
		return err
	}
	if len(report.Findings) == 0 {
		fmt.Println("Package records and static checks passed.")
	} else {
		fmt.Println("Package records match the plan. Review the remaining findings below.")
		fmt.Print(report.summary(*verbose, false))
	}
	fmt.Println("Functional checks pending. Test the repaired programs and services on the trusted system.")
	for _, target := range p.runtimeChecks() {
		fmt.Println("  arise rescue verify " + target)
	}
	return nil
}

func (p rescueApproval) checkReport(report rescueReport) error {
	if !report.DependenciesChecked {
		return fmt.Errorf("final installed state could not be validated")
	}
	var expected []planvalidate.Violation
	if p.RecoveryPolicy == targetedRepair && len(p.Stages) > 0 {
		expected = p.Stages[len(p.Stages)-1].Deferred
	}
	if !slices.Equal(expected, report.dependencies) {
		return fmt.Errorf("installed dependencies differ from the reviewed rescue plan. Run arise doctor deps")
	}
	for _, f := range report.Findings {
		if f.Area == "deps" && len(expected) > 0 {
			continue
		}
		if !p.separateFinding(f) {
			return fmt.Errorf("after rescue: %s %s. Run arise doctor rescue", reportText(f.Subject), reportText(f.Problem))
		}
	}
	return nil
}

func (p rescueApproval) separateFinding(f rescueFinding) bool {
	switch f.Area {
	case "deps", "portage", "vdb":
		return false
	default:
		if len(p.Targets) == 0 && !f.manualReview() {
			return false
		}
	}
	// A targeted reinstall can retain the same CPV and the same damage.
	// Only unrelated pre-existing failures are eligible for deferral.
	for _, stage := range p.Stages {
		for _, a := range stage.Actions {
			if (a.Domain == "" || a.Domain == "ROOT") && a.CPV == f.Subject {
				return false
			}
		}
	}
	return slices.Contains(p.Problems, f.Subject+" "+f.Problem)
}

func (p rescueApproval) validateStep(ctx context.Context, s rescueStep, before rescueState, old []vdb.Package) (rescueState, error) {
	if err := checkRescueQueues(p.Root); err != nil {
		return rescueState{}, err
	}
	current, err := p.snapshot()
	if err != nil {
		return current, err
	}
	if before.policy != current.policy || before.extra != current.extra {
		return current, fmt.Errorf("world, policy or recipe changed")
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return current, err
	}
	if err := s.verifyInventory(before, current, old, pkgs); err != nil {
		return current, err
	}
	findings := planvalidate.InstalledFindings(planadapter.InstalledState(pkgs))
	if len(findings) != s.findings {
		return current, fmt.Errorf("expected %d dependency findings, got %d", s.findings, len(findings))
	}
	if s.operation == "install" && !slices.Equal(s.Deferred, findings) {
		return current, fmt.Errorf("dependency findings differ from the reviewed rescue stage")
	}
	if s.operation == "uninstall" {
		projected := slices.DeleteFunc(slices.Clone(old), func(pkg vdb.Package) bool { return slices.Contains(s.Targets, "="+pkg.CPV()) })
		want := planvalidate.InstalledFindings(planadapter.InstalledState(projected))
		if !slices.Equal(want, findings) {
			return current, fmt.Errorf("unexpected dependency findings after cleanup")
		}
	}
	return current, nil
}

// Compare the union of VDB paths once, even on a large installation.
func changedRescueRecords(before, after map[string]string) map[string]bool {
	changed := map[string]bool{}
	inspect := func(path string) {
		if before[path] == after[path] {
			return
		}
		category, file, ok := strings.Cut(path, "/")
		if ok {
			pf, _, _ := strings.Cut(file, "/")
			changed[category+"/"+pf] = true
		}
	}
	for path := range before {
		inspect(path)
	}
	for path := range after {
		inspect(path)
	}
	return changed
}

func (s rescueStep) verifyInventory(before, after rescueState, old, now []vdb.Package) error {
	expected := map[string]jsonAction{}
	for _, action := range s.Actions {
		a, err := atom.Parse(action.CPV)
		if err != nil {
			return err
		}
		expected[a.CP()+":"+action.Slot] = action
	}
	dirty := changedRescueRecords(before.vdbEntries, after.vdbEntries)
	seen := map[string]bool{}
	for _, pkg := range now {
		seen[pkg.CPV()] = true
		a, changed := expected[pkg.CP()+":"+pkg.Slot]
		if !changed {
			continue
		}
		if s.operation == "uninstall" || a.CPV != pkg.CPV() || a.Repository != pkg.Repository || a.Subslot != pkg.Subslot {
			return fmt.Errorf("unexpected installed package %s:%s", pkg.CPV(), pkg.Slot)
		}
		if err := verifyRescueUse(a, pkg); err != nil {
			return err
		}
	}
	for _, pkg := range old {
		if _, ok := expected[pkg.CP()+":"+pkg.Slot]; ok {
			continue
		}
		if !seen[pkg.CPV()] || dirty[pkg.CPV()] {
			return fmt.Errorf("unrelated record changed: %s", pkg.CPV())
		}
		delete(seen, pkg.CPV())
	}
	if s.operation == "install" {
		for _, a := range s.Actions {
			if !seen[a.CPV] {
				return fmt.Errorf("missing expected %s", a.CPV)
			}
			delete(seen, a.CPV)
		}
	}
	for cpv := range seen {
		return fmt.Errorf("unexpected package %s", cpv)
	}
	return nil
}

// Implicit profile flags can be absent from the VDB. Check explicit IUSE
// selections and any disabled flag recorded as active.
func verifyRescueUse(a jsonAction, pkg vdb.Package) error {
	for _, name := range pkg.Use {
		if slices.Contains(a.UseDisabled, name) {
			return fmt.Errorf("unexpected USE flag %s on %s", name, a.CPV)
		}
	}
	for _, raw := range pkg.IUse {
		name := strings.TrimLeft(raw, "+-")
		if slices.Contains(a.UseEnabled, name) && !slices.Contains(pkg.Use, name) {
			return fmt.Errorf("missing USE flag %s on %s", name, a.CPV)
		}
	}
	return nil
}
