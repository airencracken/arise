package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/plandiff"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/world"
)

// A session owns the graph. Only one solve may use its lazy caches at a time.
// No executor, plan authorization, or configuration writer is involved.
type exploreSession struct {
	mu                sync.Mutex
	graph             *resolve.DepGraph
	cfg               resolve.ResolveConfig
	target            string
	estimates         mergeEstimates
	recheckBuildRoots func() error
}

type buildCost struct {
	elapsed      time.Duration
	bytes        int64
	timed, sized bool
}

type explorePlan struct {
	Keyword       string `json:"package_accept_keywords,omitempty"`
	conflicts     []resolve.ConflictDetail
	deferred      bool
	costs         []buildCost
	Verified      bool         `json:"verified"`
	ElapsedMS     int64        `json:"elapsed_ms"`
	Problem       string       `json:"problem,omitempty"`
	Warnings      []string     `json:"warnings,omitempty"`
	Builds        int          `json:"builds"`
	Removals      int          `json:"removals"`
	DownloadBytes int64        `json:"known_download_bytes"`
	Sized         int          `json:"sized_builds"`
	MergeSeconds  int64        `json:"estimated_serial_merge_seconds"`
	Timed         int          `json:"timed_builds"`
	Actions       []jsonAction `json:"actions"`
	Uninstall     []jsonAction `json:"uninstall,omitempty"`
	plan          planvalidate.Plan
	choices       []resolve.PkgAction
}

func openExplorer(target string) (*exploreSession, error) {
	isWorld := target == "@world"
	cfg := resolveFlagsToConfig(isWorld || *updateMode, isWorld)
	if cfg.NoDeps || cfg.OnlyDeps || cfg.Resume || cfg.SkipFirst || cfg.AutoUnmaskWrite ||
		cfg.UsePkg || cfg.UsePkgOnly || cfg.GetBinPkg || cfg.GetBinPkgOnly || cfg.BuildPkgOnly ||
		cfg.FetchOnly || *savePlan != "" || *approvePlan != "" || *approvePlanSHA256 != "" {
		return nil, fmt.Errorf("explore accepts read-only source previews with full dependency checks")
	}
	cfg.Pretend, cfg.Quiet, cfg.NewUse, cfg.AllowWorldHolds = true, true, true, true
	cfg.CompleteGraph = cfg.CompleteGraph || isWorld
	policy, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return nil, err
	}
	cfg.PortageConfig = policy
	cfg.SystemSet = &resolve.WorldSet{Entries: policy.SystemSet}
	state, err := world.LoadWorld(*worldFile)
	cfg.WorldSet = &resolve.WorldSet{LoadError: err}
	if err == nil {
		cfg.WorldSet.Entries = state.Atoms
	}
	recheck, err := prepareBuildDatabases(commandBuildRoots(), &cfg)
	if err != nil {
		return nil, err
	}
	g, err := loadExploreGraph()
	if err != nil {
		return nil, err
	}
	return &exploreSession{graph: g, cfg: cfg, target: target, estimates: loadMergeEstimates(*emergeLog), recheckBuildRoots: recheck}, nil
}

// Edits are immutable snapshots, indexed by package:slot and flag.
type useEdit struct{ atom, flag string }
type useDraft map[useEdit]bool

func (d useDraft) rules() []portage.PackageUseRule {
	group := map[string][]string{}
	for key, on := range d {
		name := key.flag
		if !on {
			name = "-" + name
		}
		group[key.atom] = append(group[key.atom], name)
	}
	var rules []portage.PackageUseRule
	for _, cp := range slices.Sorted(maps.Keys(group)) {
		slices.Sort(group[cp])
		rules = append(rules, portage.PackageUseRule{Atom: cp, Flags: group[cp]})
	}
	return rules
}

func (s *exploreSession) solve(ctx context.Context, draft useDraft) explorePlan {
	return s.solveTargets(ctx, []string{s.target}, draft)
}

func (s *exploreSession) solveTargets(ctx context.Context, targets []string, draft useDraft) explorePlan {
	return s.solveConfig(ctx, targets, s.withDraft(draft))
}

func (s *exploreSession) solveConfig(ctx context.Context, targets []string, cfg resolve.ResolveConfig) (p explorePlan) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := time.Now()
	defer func() { p.ElapsedMS = time.Since(start).Milliseconds() }()
	if *resolverTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *resolverTimeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return explorePlan{Problem: err.Error()}
	}
	result, err := resolve.ResolveContext(ctx, s.graph, targets, cfg)
	if result != nil {
		p.choices = result.Install
		p.Warnings = slices.Clone(result.Warnings)
		if result.DeferredUpdates != nil {
			p.deferred = true
			p.Warnings = append([]string{result.DeferredUpdates.Summary()}, p.Warnings...)
		}
	}
	switch {
	case ctx.Err() != nil:
		p.Problem = ctx.Err().Error()
	case result != nil && len(result.Conflicts) > 0:
		p.Problem = strings.Join(result.Conflicts, " | ")
		if result.Incomplete == nil {
			p.conflicts = result.ConflictDetails
		}
	case err != nil:
		p.Problem = err.Error()
	case result == nil || result.Incomplete != nil || !result.Verified:
		p.Problem = "Resolver could not verify this plan"
	}
	if p.Problem != "" {
		return p
	}
	if !p.validate(s.graph, result, targets, cfg) {
		return p
	}
	p.Actions = previewActions(result.Install)
	p.Uninstall = jsonActions(result.Uninstall)
	p.estimate(result, s.estimates)
	return p
}

func exploreDiff(base, next explorePlan) (*plandiff.Diff, error) {
	if !base.Verified || !next.Verified {
		return nil, nil
	}
	diff, err := plandiff.Compare(base.plan, next.plan)
	return &diff, err
}

func actionScope(a resolve.PkgAction) string { return a.Atom.CP() + ":" + a.Slot }

type useChoice struct {
	repo string
	key  useEdit
	on   bool
	lock string
}

// Keep the original controls available when an edit produces a conflict or
// drops a dependency. A profile constraint always wins over a draft.
func exploreChoices(base explorePlan, target string) [][]useChoice {
	var groups [][]useChoice
	for _, a := range base.choices {
		flags := a.UseFlags
		if a.ConfiguredUseFlags != nil {
			flags = a.ConfiguredUseFlags
		}
		var choices []useChoice
		for _, raw := range strings.Fields(a.IUse) {
			name := strings.TrimLeft(raw, "+-")
			if name == "" {
				continue
			}
			c := useChoice{repo: a.Repository, key: useEdit{actionScope(a), name}, on: flags[name]}
			switch {
			case a.MaskedUseFlags[name]:
				c.lock = "masked"
			case a.ForcedUseFlags[name]:
				c.lock = "forced"
			}
			choices = append(choices, c)
		}
		if len(choices) == 0 {
			continue
		}
		slices.SortFunc(choices, func(a, b useChoice) int {
			if (a.lock == "") != (b.lock == "") {
				if a.lock == "" {
					return -1
				}
				return 1
			}
			return strings.Compare(a.key.flag, b.key.flag)
		})
		groups = append(groups, slices.Compact(choices))
		if a.Atom.CP() == target {
			last := len(groups) - 1
			groups[0], groups[last] = groups[last], groups[0]
		}
	}
	return groups
}

func (s *exploreSession) withDraft(draft useDraft) resolve.ResolveConfig {
	cfg := s.cfg
	if len(draft) > 0 {
		policy := *cfg.PortageConfig
		policy.PackageUseRules = slices.Clone(policy.PackageUseRules)
		// Preserve the legacy map fallback when introducing the first ordered rule.
		if len(policy.PackageUseRules) == 0 {
			for _, cp := range slices.Sorted(maps.Keys(policy.PackageUse)) {
				policy.PackageUseRules = append(policy.PackageUseRules, portage.PackageUseRule{Atom: cp, Flags: policy.PackageUse[cp]})
			}
		}
		policy.PackageUseRules = append(policy.PackageUseRules, draft.rules()...)
		cfg.PortageConfig = &policy
	}
	return cfg
}

func (p *explorePlan) estimate(result *resolve.ResolveResult, estimates mergeEstimates) {
	p.Builds, p.Removals = len(result.Install), len(result.Uninstall)
	sizes := planActionDownloadSizes(result.Install, *distfilesDir, false, nil)
	p.Sized = len(sizes)
	for _, size := range sizes {
		p.DownloadBytes += size
	}
	p.costs = make([]buildCost, len(result.Install))
	for i, a := range result.Install {
		c := &p.costs[i]
		if a.Atom != nil {
			c.bytes, c.sized = sizes[resolve.ActionIdentity(a)]
		}
		c.elapsed, c.timed = estimates.forAction(a)
		if c.timed {
			p.Timed++
			p.MergeSeconds += int64(c.elapsed / time.Second)
		}
	}
}

func (p *explorePlan) validate(g *resolve.DepGraph, result *resolve.ResolveResult, targets []string, cfg resolve.ResolveConfig) bool {
	audit, err := prepareIndependentPlanAudit(g, result, targets, cfg)
	if err != nil {
		p.Problem = err.Error()
		return false
	}
	if audit == nil {
		p.Problem = "Independent validation unavailable"
		return false
	}
	check := audit.validate()
	if !check.Valid {
		p.Problem = "Independent validation failed"
		if len(check.Violations) > 0 {
			p.Problem += ": " + check.Violations[0].Message
		}
		return false
	}
	if warning := existingIssueWarning(&check); warning != "" {
		p.Warnings = append(p.Warnings, warning)
	}
	p.Verified = true
	p.plan = audit.plan
	return true
}

func loadExploreGraph() (*resolve.DepGraph, error) {
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return nil, fmt.Errorf("open resolver index: %w", err)
	}
	nodes, err := graph.LoadInstallNodes(db, *vdbDir, 0)
	closeErr := db.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return nodes.ToResolveGraph(), nil
}
