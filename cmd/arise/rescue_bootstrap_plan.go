package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/resolve"
)

// Deliberately separate from apply-capable repair plans. An intermediate
// package.use exception is valid for one simulated stage only.
type worldBootstrap struct {
	Schema    int           `json:"schema"`
	Verified  bool          `json:"verified"`
	Attempts  int           `json:"attempts"`
	Problem   string        `json:"problem,omitempty"`
	Temporary string        `json:"temporary_package_use,omitempty"`
	Stages    []rescueStage `json:"stages"`
	Next      string        `json:"next"`
}

func (p worldBootstrap) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Read-only @world bootstrap preview  |  %d resolver attempts\n", p.Attempts)
	if p.Problem != "" {
		fmt.Fprintln(&b, reportText(p.Problem))
	}
	if p.Temporary != "" {
		fmt.Fprintln(&b, "\nTemporary package.use for stage 1 only\n  "+reportText(p.Temporary))
	}
	for i, s := range p.Stages {
		if i == 1 {
			fmt.Fprintln(&b, "\nRemove the temporary rule before stage 2.")
		}
		fmt.Fprintf(&b, "\n%d. %s  |  %d actions\n", i+1, reportText(strings.Join(s.Targets, " ")), len(s.Actions))
		for _, a := range s.Actions {
			fmt.Fprintln(&b, "  "+reportText(a.Action+" "+a.CPV))
		}
		printStageWarnings(&b, s.Warnings)
	}
	fmt.Fprintln(&b, "\n"+reportText(p.Next))
	return b.String()
}

func runWorldBootstrap(ctx context.Context, args []string) int {
	if !slices.Equal(args, []string{"@world"}) {
		fmt.Fprintln(os.Stderr, "use arise rescue bootstrap-plan @world")
		return 2
	}
	p, err := previewWorldBootstrap(ctx)
	if err == nil {
		if *jsonOutput {
			err = json.NewEncoder(os.Stdout).Encode(p)
		} else {
			_, err = fmt.Print(p.text())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap-plan:", err)
		return 1
	}
	if !p.Verified {
		return 1
	}
	return 0
}

func previewWorldBootstrap(ctx context.Context) (worldBootstrap, error) {
	var p worldBootstrap
	if *savePlan != "" || *approvePlan != "" || *approvePlanSHA256 != "" || ctx.Value(recoveryPolicyKey{}) == targetedRepair {
		return p, fmt.Errorf("use a strict read-only preview without saved plans or approvals")
	}
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		return p, err
	}
	_, err := withRepairScenario(ctx, []string{"@world"}, func(ctx context.Context, s repairScenario) (repairPlan, error) {
		if _, err := cleanupRoots(*worldFile, s.cfg.PortageConfig); err != nil {
			return repairPlan{}, err
		}
		var err error
		p, err = bootstrapWorld(ctx, s)
		return repairPlan{}, err
	})
	return p, err
}

func bootstrapWorld(ctx context.Context, s repairScenario) (worldBootstrap, error) {
	p := worldBootstrap{Schema: 1, Attempts: 1, Stages: []rescueStage{}, Next: "No verified one-flag bootstrap found. Review the original conflict with arise -pvuDN @world. No changes proposed."}
	cfg := s.cfg
	cfg.Deep, cfg.NewUse, cfg.Update, cfg.CompleteGraph, cfg.Pretend, cfg.Oneshot = true, true, true, true, true, true
	g := s.nodes.ToResolveGraph()
	direct, audit, problem := checkedStage(ctx, g, s.targets, cfg)
	if ctx.Err() != nil {
		return p, ctx.Err()
	}
	if problem == nil && direct.DeferredUpdates == nil && direct.Incomplete == nil && len(previewDowngrades(direct.Install)) == 0 {
		p.Verified = true
		p.Stages = []rescueStage{stageFor(s.targets, direct, audit)}
		p.Next = "No temporary rule needed. Confirm the ordinary update with arise -pvuDN @world."
		return p, nil
	}
	if problem == nil {
		p.Problem = "The direct update defers actions, is incomplete, or includes downgrades."
		return p, nil
	}
	p.Problem = problem.Error()
	if direct == nil || direct.Incomplete != nil || len(direct.Uninstall) != 0 || direct.DeferredUpdates != nil || !slices.ContainsFunc(direct.Conflicts, func(msg string) bool { return strings.HasPrefix(msg, "phase order:") }) {
		return p, nil
	}
	settings := effortFor(ctx)
	limit := settings.budget.attempts
	if settings.adaptive {
		limit = deepSearch.attempts
	}
	// Try only a selected recipe's enabled build conditionals. The words
	// generate candidates, never evidence that disabling one fixes the graph.
	for _, a := range direct.Install {
		if a.Atom == nil || a.Atom.Version == nil || !atom.ValidRepositoryName(a.Repository) || a.InstalledVersion != "" {
			continue
		}
		node := s.nodes[a.Atom.CP()]
		if node == nil {
			continue
		}
		for _, v := range node.AvailableVersions {
			if v.Repository != a.Repository || v.Version != a.Atom.Version.Raw {
				continue
			}
			seen := map[string]bool{}
			for _, token := range strings.Fields(v.DEPEND + " " + v.BDEPEND + " " + v.IDEPEND) {
				flag, ok := strings.CutSuffix(token, "?")
				if !ok || !depstring.ValidUseName(flag) || seen[flag] || !a.UseFlags[flag] || a.ForcedUseFlags[flag] {
					continue
				}
				seen[flag] = true
				if ctx.Err() != nil {
					return p, ctx.Err()
				}
				if p.Attempts+2 > limit {
					p.Next = "Search limit reached. Review the conflict or retry with a higher rescue effort."
					return p, nil
				}
				if p.tryBootstrap(ctx, s, cfg, a, flag) {
					return p, nil
				}
			}
		}
	}
	return p, ctx.Err()
}

func (p *worldBootstrap) tryBootstrap(ctx context.Context, s repairScenario, cfg resolve.ResolveConfig, a resolve.PkgAction, flag string) bool {
	exact := "=" + a.Atom.CPV() + "::" + a.Repository
	trial := cfg
	trial.Update, trial.Deep, trial.NewUse = false, false, false
	trial.PortageConfig = configWithPackageUse(cfg.PortageConfig, exact, []string{"-" + flag})
	target := []string{exact}
	matches := func(result *resolve.ResolveResult, enabled bool) bool {
		return result.Incomplete == nil && result.DeferredUpdates == nil && len(previewDowngrades(result.Install)) == 0 && slices.ContainsFunc(result.Install, func(b resolve.PkgAction) bool {
			return b.Atom.CPV() == a.Atom.CPV() && b.Slot == a.Slot && b.Repository == a.Repository && b.Domain == a.Domain && b.UseFlags[flag] == enabled
		})
	}
	p.Attempts++
	first, audit, err := checkedStage(ctx, s.nodes.ToResolveGraph(), target, trial)
	if err != nil || !matches(first, false) {
		return false
	}
	next, err := projectRepair(s.nodes, audit)
	if err != nil {
		return false
	}
	p.Attempts++
	final, restored, err := checkedStage(ctx, next.ToResolveGraph(), s.targets, cfg)
	if err != nil || !matches(final, true) || ctx.Err() != nil {
		return false
	}
	p.Verified = true
	p.Temporary = exact + " -" + flag
	p.Stages = []rescueStage{stageFor(target, first, audit), stageFor(s.targets, final, restored)}
	p.Next = "Both simulated stages passed validation. Review the temporary rule and preview stage 1 with arise --pretend --complete-graph --oneshot " + exact + ". After stage 1 remove the rule, replan with arise -pvuDN @world, and verify the flag is restored. Nothing was written."
	return true
}
