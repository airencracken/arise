package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

// This is a projection, never an authorization. Each transaction needs
// its own fresh preview against the actual installed state.
type cycleProjection struct {
	Schema    int          `json:"schema"`
	Consumers []string     `json:"cycle_consumers"`
	Remove    []string     `json:"temporary_removals"`
	Restore   []string     `json:"restore_targets"`
	Actions   []jsonAction `json:"projected_actions"`
	Existing  int          `json:"pre_existing_violations"`
}

func recommendCycleCheck(r *resolve.ResolveResult, cfg resolve.ResolveConfig) bool {
	// The suggested command checks a separate ordinary update before
	// retrying the rebuild. Never preview a partial empty-tree plan.
	cfg.EmptyTree = false
	return (r.ReplacementCycle || r.DeferredUpdates != nil) && r.Incomplete == nil &&
		previewSupported(cfg) && !cfg.UsePkg && !cfg.UsePkgOnly && !cfg.GetBinPkg && !cfg.GetBinPkgOnly &&
		cfg.IgnoreBuiltSlotOperatorDeps != "y"
}

func rescueCycles(ctx context.Context, args []string) error {
	if len(args) != 0 || *savePlan != "" || *approvePlan != "" || *approvePlanSHA256 != "" {
		return fmt.Errorf("rescue cycles only previews a deep source update of @world. It takes no targets or approvals")
	}
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		return err
	}
	var p cycleProjection
	_, err := withRepairScenario(ctx, []string{"@world"}, func(ctx context.Context, s repairScenario) (repairPlan, error) {
		var err error
		p, err = projectCycles(ctx, s)
		return repairPlan{}, err
	})
	if err != nil {
		return err
	}
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(p)
	}
	if len(p.Remove) == 0 {
		fmt.Println("No replacement cycles found in the verified @world plan.")
		return nil
	}
	fmt.Printf("Read-only @world rehearsal  |  %d cycle consumers  |  %d temporary removals  |  %d projected installs\n", len(p.Consumers), len(p.Remove), len(p.Actions))
	fmt.Println("These packages would be unavailable until rebuilt. A failed build can leave them missing.")
	fmt.Println("Use a disposable clone first. Check your backup and recovery media before any removal.")
	fmt.Println("\n1. Review the removal order with the old providers still installed.")
	fmt.Println("   arise --pretend uninstall =" + strings.Join(p.Remove, " \\\n      ="))
	fmt.Println("\n2. Only after removal, replan and confirm every replacement before installing.")
	fmt.Println("   arise --pretend --oneshot --update --deep --newuse @world " + strings.Join(p.Restore, " \\\n      "))
	fmt.Println("\n3. Recheck with arise doctor rescue and arise -puDN @world.")
	if p.Existing != 0 {
		fmt.Printf("%d pre-existing validation findings remain. Inspect arise doctor deps.\n", p.Existing)
	}
	return nil
}

func projectCycles(ctx context.Context, s repairScenario) (cycleProjection, error) {
	p := cycleProjection{Schema: 1}
	if _, err := cleanupRoots(*worldFile, s.cfg.PortageConfig); err != nil {
		return p, err
	}
	cfg := resolveFlagsToConfig(true, true)
	if cfg.EmptyTree || cfg.Reinstall || cfg.FetchOnly || cfg.BuildPkgOnly || cfg.UsePkg || cfg.UsePkgOnly || cfg.GetBinPkg || cfg.GetBinPkgOnly || cfg.IgnoreBuiltSlotOperatorDeps != "n" || cfg.NoReplace {
		return p, fmt.Errorf("rescue cycles requires a normal source update with slot bindings")
	}
	cfg.PortageConfig, cfg.SystemSet, cfg.WorldSet = s.cfg.PortageConfig, s.cfg.SystemSet, s.cfg.WorldSet
	cfg.Pretend, cfg.NewUse, cfg.CompleteGraph, cfg.Oneshot = true, true, true, true
	before := s.nodes.ToResolveGraph()
	original, seeds, err := resolve.InspectWorldCycles(ctx, before, cfg)
	if err != nil {
		if hints := repairHints(repairSuggestions(ctx, nil, before, []string{"@world"}, cfg, original), []string{"@world"}, cfg); len(hints) > 0 {
			return p, fmt.Errorf("%w\n%s", err, strings.Join(hints, "\n"))
		}
		return p, err
	}
	if len(seeds) == 0 {
		return p, installStageError(original)
	}
	p.Consumers = seeds
	removed, err := cycleClosure(ctx, planadapter.InstalledState(s.pkgs), seeds)
	if err != nil {
		return p, err
	}
	old, targets, err := cycleTargets(s.pkgs, removed, original.Install, cfg.SystemSet.Entries)
	if err != nil {
		return p, err
	}
	unmerge, err := checkUninstall(s.pkgs, old, uninstallConfig(cfg.PortageConfig), make(map[string]*rebuild.SavedRemoval))
	if err != nil {
		return p, err
	}
	for _, a := range unmerge.Uninstall {
		p.Remove = append(p.Remove, a.Atom.CPV())
	}
	p.Restore = targets
	g := withoutCleanup(s.nodes, removed).ToResolveGraph()
	roots := append([]string{"@world"}, targets...)
	next, err := resolve.ResolveContext(ctx, g, roots, cfg)
	if err != nil {
		return p, err
	}
	if err := installStageError(next); err != nil {
		return p, err
	}
	if err := checkCycleRestoration(original.Install, next.Install, targets); err != nil {
		return p, err
	}
	audit, err := prepareIndependentPlanAudit(g, next, roots, cfg)
	if err != nil {
		return p, err
	}
	if audit == nil {
		return p, fmt.Errorf("missing world validation evidence")
	}
	if err := planvalidate.ValidateRepairOrder(audit.fixture, audit.plan); err != nil {
		return p, err
	}
	impact := audit.validate()
	if !impact.Valid {
		return p, fmt.Errorf("projected world update failed validation: %v", impact.Violations)
	}
	p.Existing = impact.PreExisting
	p.Actions = jsonActions(next.Install)
	return p, ctx.Err()
}

// Include transitive consumers only when the last working alternative
// disappears. Existing unrelated failures must never trigger a removal.
func cycleClosure(ctx context.Context, state []planvalidate.Package, seeds []string) (map[string]bool, error) {
	before := planvalidate.InstalledFindings(state)
	removed := map[string]bool{}
	for _, id := range seeds {
		removed[id] = true
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		left := make([]planvalidate.Package, 0, len(state))
		for _, pkg := range state {
			if !removed[pkg.CPV] {
				left = append(left, pkg)
			}
		}
		if len(left)+len(removed) != len(state) {
			return nil, fmt.Errorf("missing or ambiguous removal target")
		}
		added := additionalIssues(before, planvalidate.InstalledFindings(left))
		if len(added) == 0 {
			return removed, nil
		}
		for _, v := range added {
			removed[v.Package] = true
		}
	}
}

func cycleTargets(pkgs []vdb.Package, removed map[string]bool, actions []resolve.PkgAction, system []string) ([]string, []string, error) {
	protected := map[string]bool{"sys-apps/arise": true, "sys-apps/portage": true}
	for _, entry := range system {
		a, err := atom.ParsePackageAtom(entry)
		if err != nil {
			return nil, nil, err
		}
		protected[a.CP()] = true
	}
	var old, targets []string
	for _, pkg := range pkgs {
		if !removed[pkg.CPV()] {
			continue
		}
		if protected[pkg.CP()] || kernelSources(pkg) {
			return nil, nil, fmt.Errorf("refusing temporary removal of protected package %s", pkg.CPV())
		}
		cpv, repo := pkg.CPV(), pkg.Repository
		for _, a := range actions {
			if a.Atom.CP() == pkg.CP() && a.Slot == pkg.Slot {
				cpv, repo = a.Atom.CPV(), a.Repository
				break
			}
		}
		target := "=" + cpv + ":" + pkg.Slot + "::" + repo
		if a, err := atom.ParsePackageAtom(target); err != nil || repo == "" || a.Slot != pkg.Slot || a.CPV() != cpv || a.Repo != repo {
			return nil, nil, fmt.Errorf("invalid restoration target %q", target)
		}
		old = append(old, pkg.CPV())
		targets = append(targets, target)
	}
	slices.Sort(old)
	slices.Sort(targets)
	return old, targets, nil
}

func checkCycleRestoration(original, next []resolve.PkgAction, targets []string) error {
	planned := map[string]bool{}
	fresh := map[string]bool{}
	for _, a := range next {
		planned[resolve.ActionIdentity(a)] = true
		if a.InstalledVersion == "" {
			fresh["="+a.Atom.CPV()+":"+a.Slot+"::"+a.Repository] = true
		}
	}
	for _, a := range original {
		if !planned[resolve.ActionIdentity(a)] {
			return fmt.Errorf("staged update would lose %s", a.Atom.CPV())
		}
	}
	for _, target := range targets {
		if !fresh[target] {
			return fmt.Errorf("missing fresh install of %s", target)
		}
	}
	return nil
}
