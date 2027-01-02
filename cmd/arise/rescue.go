package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/worklease"
)

func printStageWarnings(w io.Writer, warnings []string) {
	for _, warning := range warnings {
		fmt.Fprintf(w, "  Warning  %s\n", reportText(warning))
	}
}

type rescueStage struct {
	Warnings []string                 `json:"warnings,omitempty"`
	Deferred []planvalidate.Violation `json:"deferred_findings,omitempty"`
	sources  []resolve.PkgAction
	Targets  []string     `json:"targets"`
	Actions  []jsonAction `json:"actions"`
}

var errManualRescueReview = errors.New("only manual checks remain. No package changes proposed. Run arise --verbose doctor rescue for details.")

type repairPlan struct {
	RecoveryPolicy string              `json:"recovery_policy,omitempty"`
	Search         *repairSearchReport `json:"search,omitempty"`
	Schema         int                 `json:"schema"`
	Source         string              `json:"source"`
	Verified       bool                `json:"verified"`
	Attempts       int                 `json:"attempts"`
	Problems       []string            `json:"problems,omitempty"`
	Changes        []string            `json:"policy_changes,omitempty"`
	Unresolved     int                 `json:"unresolved_checks,omitempty"`
	Cleanup        *cleanupPreview     `json:"cleanup,omitempty"`
	Stages         []rescueStage       `json:"stages"`
	Limits         []string            `json:"limitations,omitempty"`
}

func runRescue(args []string) int {
	var err error
	switch {
	case targetPrefix() != "":
		return runPrefixRepair(commandContext, args)
	case len(args) == 0:
		switch {
		case !*pretend:
			err = guideRescue(commandContext)
		case !localRescueRoot():
			err = fmt.Errorf("use doctor rescue to inspect an alternate root or database")
		default:
			err = applyRescue(commandContext, nil)
		}
	case args[0] == "bootstrap-plan":
		return runWorldBootstrap(commandContext, args[1:])
	case args[0] == "cycles":
		err = rescueCycles(commandContext, args[1:])
	case args[0] == "history":
		return runGitRescue(commandContext, args[1:], os.Stdout, os.Stderr)
	case args[0] == "verify":
		return verifyRescueProgram(commandContext, args[1:], os.Stdout)
	case args[0] == "bootstrap":
		err = rescueBootstrap(commandContext, args[1:])
	case args[0] == "tools":
		err = rescuePrograms(commandContext, "tools", args[1:])
	case args[0] == "launchers":
		err = rescueLaunchers(commandContext, args[1:])
	case args[0] == "apply":
		err = applyRescue(commandContext, args[1:])
	case args[0] == "plan":
		var p repairPlan
		p, err = planRepairs(commandContext, args[1:])
		if err == nil {
			if *jsonOutput {
				err = json.NewEncoder(os.Stdout).Encode(p)
			} else {
				printRepairPlan(p)
			}
			if err == nil && (!p.Verified || p.interrupted()) {
				return 1
			}
		}
	case args[0] == "cache":
		err = rescueCache(commandContext, args[1:])
	case args[0] == "work":
		err = rescueWork(args[1:])
	default:
		writeCommandHelp(os.Stderr, "rescue")
		return 2
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "rescue: %v\n", err)
		return 1
	}
	return 0
}

func printRepairPlan(p repairPlan) {
	fmt.Printf("Read-only %s repair plan  |  %d attempts\n", p.Source, p.Attempts)
	if p.RecoveryPolicy != "" {
		fmt.Println("Recovery policy  " + p.RecoveryPolicy)
	}
	p.printSearch(os.Stdout)
	if p.Verified {
		if p.RecoveryPolicy == targetedRepair {
			fmt.Println("Targeted dependency checks passed.")
		} else {
			fmt.Println("Dependency validation passed.")
		}
	} else {
		fmt.Println("No verified repair plan.")
	}
	if p.Cleanup == nil || *verbose {
		printRepairProblems(p.Problems)
	}
	if p.Cleanup != nil {
		fmt.Println("\nReview cleanup first. No packages have been changed.")
		p.Cleanup.print()
		if p.Verified {
			fmt.Println("Projected dependency findings after all stages  0")
		}
		if !*verbose {
			fmt.Println("Use --verbose for the original findings and exact cleanup targets.")
		}
	}
	if len(p.Changes) > 0 {
		fmt.Println("  Recommended policy edits")
		printPolicyReview(os.Stdout, p.Changes)
	}
	for i, s := range p.Stages {
		fmt.Printf("\nRebuild stage %d  |  %d actions\n", i+1, len(s.Actions))
		fmt.Printf("  Targets  %s\n", strings.Join(s.Targets, " "))
		printStageWarnings(os.Stdout, s.Warnings)
		for _, v := range s.Deferred {
			fmt.Printf("  Deferred  %s  %s  %s  %s\n", reportText(v.Package), v.Kind, reportText(v.DependencyClass), reportText(v.Requirement))
		}
		for _, a := range s.Actions {
			fmt.Printf("  %s %s:%s  %s\n", a.Action, a.CPV, a.Slot, a.Reason)
		}
	}
	for _, l := range p.Limits {
		fmt.Println(reportText(l))
	}
}

type repairScenario struct {
	nodes     graph.ResolverNodes
	pkgs      []vdb.Package
	needs     map[string]bool
	payload   map[string]bool
	targets   []string
	automatic bool
	cfg       resolve.ResolveConfig
	baseline  repairPlan
}

func (s repairScenario) plan(ctx context.Context) (repairPlan, error) {
	if s.automatic {
		return s.planAutomatic(ctx)
	}
	return solveRepairs(ctx, s.nodes, s.targets, s.cfg, s.baseline)
}

func defaultRepairConfig() resolve.ResolveConfig {
	cfg := resolve.DefaultResolveConfig()
	cfg.Strictness = resolve.Strictness(*strictnessMode)
	return cfg
}

func planRepairs(ctx context.Context, args []string) (repairPlan, error) {
	return withRepairScenario(ctx, args, func(ctx context.Context, s repairScenario) (repairPlan, error) { return s.plan(ctx) })
}

func withRepairScenario(ctx context.Context, args []string, plan func(context.Context, repairScenario) (repairPlan, error)) (repairPlan, error) {
	p := repairPlan{Schema: 1, Source: "repository", Stages: []rescueStage{}}
	p.RecoveryPolicy, _ = ctx.Value(recoveryPolicyKey{}).(string)
	binary := len(args) > 0 && args[0] == "--binary"
	if binary {
		args = args[1:]
		p.Source = "local binary"
	}
	if *nodeps || *onlydeps || *resume || *autoUnmaskW || *skipFirst {
		return p, fmt.Errorf("repair planning requires a fresh, complete dependency graph without policy writes")
	}
	for _, target := range args {
		if knownSet(target) && !binary {
			continue
		}
		a, err := atom.ParsePackageAtom(target)
		if err != nil || a.Category == "" {
			return p, fmt.Errorf("expected a category-qualified repair target, got %q", target)
		}
	}
	automatic := len(args) == 0 && !binary
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return p, err
	}
	findings := planvalidate.InstalledFindings(planadapter.InstalledState(pkgs))
	repair := map[string]bool{}
	payload := map[string]bool{}
	for _, f := range findings {
		repair[f.Package] = true
		p.Problems = append(p.Problems, f.Package+" "+f.Message)
	}
	if len(args) == 0 {
		root := commandRootPath("/")
		tree, err := os.OpenRoot(root)
		if err != nil {
			return p, err
		}
		defer tree.Close()
		var static rescueReport
		static.inspectLaunchers(tree, pkgs)
		if len(static.Findings) > 0 {
			p.Limits = append(p.Limits, "Preview missing Python and Portage launchers with arise rescue launchers. For temporary access without a backup, try arise rescue bootstrap.")
		}
		for _, pkg := range pkgs {
			static.inspectRuntime(tree, root, pkg)
		}
		if err := static.inspectLinkage(ctx, tree, *vdbDir, pkgs); err != nil {
			return p, err
		}
		for _, f := range static.Findings {
			p.Problems = append(p.Problems, f.Subject+" "+f.Problem)
			if f.manualReview() {
				p.Unresolved++
				continue
			}
			repair[f.Subject] = true
			payload[f.Subject] = true
		}
		if len(findings) == 0 && static.manualOnly() {
			p.Limits = []string{errManualRescueReview.Error()}
			return p, nil
		}
		if p.Unresolved > 0 {
			p.Limits = append(p.Limits, fmt.Sprintf("For manual review  %s. Use arise --verbose doctor rescue.", reportCount(p.Unresolved, "finding")))
		}
		if len(payload) > 0 {
			p.Limits = append(p.Limits, "Recheck files and linkage after rebuilding their owners. Dependency validation cannot prove payload repair.")
		}
		for _, pkg := range pkgs {
			if repair[pkg.CPV()] {
				args = append(args, pkg.CP()+":"+pkg.Slot)
			}
		}
		if len(args) == 0 {
			if len(pkgs) == 0 || len(p.Problems) != 0 {
				return p, fmt.Errorf("no reliable installed target found. Check ROOT or supply an atom")
			}
			p.Verified = true
			p.Limits = []string{"No installed runtime dependency findings. Use arise doctor rescue for file and runtime checks."}
			return p, nil
		}
	}
	cfg := defaultRepairConfig()
	cfg.CompleteGraph = true
	cfg.ExplicitReinstall = true
	cfg.Backtrack = *backtrackVal
	cfg.Pretend = true
	cfg.Oneshot = true
	cfg.BinpkgDir = *binpkgDir
	if *resolverTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *resolverTimeout)
		defer cancel()
	}
	if binary {
		return binaryRepairPlan(ctx, pkgs, args, cfg, p)
	}
	cfg.PortageConfig, err = portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return p, fmt.Errorf("load profile: %w. Try rescue plan --binary with trusted local archives", err)
	}
	cfg.SystemSet = &resolve.WorldSet{Entries: cfg.PortageConfig.SystemSet}
	if targetsNeedCompleteGraph(args) {
		configureSets(&cfg)
		if cfg.WorldSet.LoadError != nil {
			return p, cfg.WorldSet.LoadError
		}
		cfg.Update = true
		cfg.ExplicitReinstall = false
	}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return p, err
	}
	defer db.Close()
	nodes, err := graph.LoadInstallSnapshot(db, pkgs)
	if err != nil {
		return p, err
	}
	return plan(ctx, repairScenario{nodes, pkgs, repair, payload, args, automatic, cfg, p})
}

// A normal update may include blocker removals. Rescue install stages
// cannot perform them. Identify the affected packages for manual review.
func installStageError(result *resolve.ResolveResult) error {
	if result == nil {
		return fmt.Errorf("no installation plan returned")
	}
	if len(result.Conflicts) > 0 {
		return fmt.Errorf("unresolved conflict: %s", result.Conflicts[0])
	}
	if len(result.Uninstall) > 0 {
		var removals []string
		for _, a := range result.Uninstall {
			if a.Atom == nil {
				return fmt.Errorf("repair requires a removal with no package identity")
			}
			removals = append(removals, fmt.Sprintf("%s (%s)", a.Atom.CPV(), a.Reason))
		}
		slices.Sort(removals)
		return fmt.Errorf("repair requires removals outside the install stage: %s. Inspect the blockers before considering any removal", strings.Join(removals, ", "))
	}
	if !result.Verified {
		return fmt.Errorf("no verified installation-only solution")
	}
	return nil
}

// Check the full resulting state, including previously broken packages.
// Strict by default. A targeted recovery must account for each deferred finding.
func checkedStage(ctx context.Context, g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig) (*resolve.ResolveResult, *independentPlanAudit, error) {
	result, err := resolve.ResolveContext(ctx, g, targets, cfg)
	if err != nil {
		return result, nil, err
	}
	if err := installStageError(result); err != nil {
		return result, nil, err
	}
	audit, err := prepareIndependentPlanAudit(g, result, targets, cfg)
	if err != nil {
		return result, nil, err
	}
	if audit == nil {
		return result, nil, fmt.Errorf("no independent validation evidence")
	}
	if err := planvalidate.ValidateRepairOrder(audit.fixture, audit.plan); err != nil {
		return result, nil, err
	}
	validation := planvalidate.ValidateFinalState(audit.fixture, audit.plan)
	if !validation.Valid && ctx.Value(recoveryPolicyKey{}) == targetedRepair {
		audit.deferred, err = planvalidate.DeferredRepairFindings(audit.fixture, audit.plan, validation)
		return result, audit, err
	}
	if !validation.Valid {
		if len(validation.Violations) > 0 {
			v := validation.Violations[0]
			return result, nil, fmt.Errorf("%s: %s", v.Package, v.Message)
		}
		return result, nil, fmt.Errorf("independent validation failed")
	}
	return result, audit, nil
}

func rescueWork(args []string) error {
	clean := len(args) == 1 && args[0] == "--clean"
	if len(args) > 0 && !clean {
		return fmt.Errorf("expected rescue work [--clean]")
	}
	rows, err := worklease.Inspect(commandContext, *workDir, clean && !*pretend, time.Now())
	if err != nil {
		return err
	}
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(rows)
	}
	for _, row := range rows {
		fmt.Printf("%s %q %d bytes\n", row.Status, row.Path, row.Bytes)
	}
	if len(rows) == 0 {
		fmt.Println("No tracked work directories.")
	}
	return nil
}

func checkedRescueInventory(ctx context.Context, path string) ([]vdb.Package, error) {
	pkgs, issues, err := vdb.ScanWithIssues(ctx, path, true)
	if err != nil {
		return nil, err
	}
	if len(issues) != 0 {
		return nil, fmt.Errorf("incomplete installed inventory at %s. Run arise doctor vdb", issues[0].Path)
	}
	report, err := validateVDBRecords(ctx, path, pkgs)
	if err != nil {
		return nil, err
	}
	if len(report.Findings) > 0 {
		return nil, fmt.Errorf("invalid installed metadata at %s. Run arise doctor vdb before planning", report.Findings[0].Path)
	}
	return pkgs, nil
}
