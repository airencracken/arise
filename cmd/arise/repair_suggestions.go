package main

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

// Suggestions describe separate hypothetical plans. They never participate in
// plan approval, and no caller should concatenate their changes.
type repairSuggestion struct {
	Kind              string         `json:"kind"`
	Package           string         `json:"package,omitempty"`
	Repository        string         `json:"repository,omitempty"`
	PreviousPackage   string         `json:"previous_package,omitempty"`
	Source            *ruleSource    `json:"source,omitempty"`
	Change            *policyChange  `json:"proposed_change,omitempty"`
	Changes           []policyChange `json:"proposed_changes,omitempty"`
	Selected          string         `json:"selected,omitempty"`
	RemainingConflict string         `json:"remaining_conflict,omitempty"`
	Status            string         `json:"status"`
	Verified          bool           `json:"verified"`
	RequiresApproval  bool           `json:"requires_approval"`
	Impact            *repairImpact  `json:"impact,omitempty"`
	Stages            [][]string     `json:"stage_targets,omitempty"`
	PreviewOptions    []string       `json:"preview_options,omitempty"`
}

type ruleSource struct {
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Rule   string `json:"rule,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type policyChange struct {
	Family     string `json:"family"`
	Before     string `json:"before,omitempty"`
	After      string `json:"after"`
	Package    string `json:"package,omitempty"`
	RequiredBy string `json:"required_by,omitempty"`
}

type repairImpact struct {
	Installs   int                    `json:"installs"`
	Removals   int                    `json:"removals"`
	Removed    []string               `json:"removed_packages,omitempty"`
	Downgrades []string               `json:"downgrades,omitempty"`
	Deferred   *resolve.WorldDeferral `json:"deferred_updates,omitempty"`
	Existing   int                    `json:"pre_existing_violations"`
}

func impactOf(plan *resolve.ResolveResult, existing int) *repairImpact {
	impact := &repairImpact{Installs: len(plan.Install), Removals: len(plan.Uninstall), Downgrades: previewDowngrades(plan.Install), Deferred: plan.DeferredUpdates, Existing: existing}
	for _, a := range plan.Uninstall {
		impact.Removed = append(impact.Removed, a.Atom.CPV())
	}
	return impact
}

func (s repairSuggestion) cost() [6]int {
	if !s.Verified || s.Impact == nil {
		return [6]int{1}
	}
	i := s.Impact
	deferred, policy := 0, 0
	if i.Deferred != nil {
		deferred = len(i.Deferred.Packages)
	}
	if len(s.Changes) > 0 {
		policy = 2
	} else if s.Change != nil {
		policy = 1
		if s.Change.Before == "" {
			policy = 2
		}
		if s.Change.Family == "package.unmask" {
			policy = 3
		}
	}
	return [6]int{0, i.Removals, len(i.Downgrades), deferred, policy, i.Installs}
}

func rankSuggestions(a, b repairSuggestion) int {
	x, y := a.cost(), b.cost()
	return cmp.Or(slices.Compare(x[:], y[:]), strings.Compare(a.Package, b.Package), strings.Compare(a.Kind, b.Kind))
}

type suggestionSearch struct {
	ctx     context.Context
	g       *resolve.DepGraph
	targets []string
	cfg     resolve.ResolveConfig
	left    int
	found   []repairSuggestion
}

func (s *suggestionSearch) ready() bool { return s.left > 0 && s.ctx.Err() == nil }

// Return the next blocker so a keyword trial can continue without repeating
// the solve. A conflict-free trial still needs independent validation.
func (s *suggestionSearch) verify(item *repairSuggestion, cfg resolve.ResolveConfig, targets []string, required ...repairSuggestion) *resolve.ResolveResult {
	if !s.ready() || item.Status == "ambiguous" {
		return nil
	}
	s.left--
	item.Status = "unverified"
	cfg.Pretend = true
	plan, err := resolve.ResolveContext(s.ctx, s.g, targets, cfg)
	if plan != nil && len(plan.Conflicts) > 0 {
		item.RemainingConflict, _, _ = strings.Cut(plan.Conflicts[0], "\n")
		return plan
	}
	if err != nil || plan == nil || !plan.Verified || plan.Incomplete != nil {
		return nil
	}
	// Holds, backtracking, or a different repository can make an earlier
	// exception irrelevant. Every proposed recipe must be in this plan.
	for _, other := range required {
		if !slices.ContainsFunc(plan.Install, other.matches) {
			return nil
		}
	}
	i := slices.IndexFunc(plan.Install, item.matches)
	if i < 0 {
		return nil
	}
	check := validatedPreview(s.ctx, s.g, plan, targets, cfg)
	if check == nil {
		return nil
	}
	item.Selected, item.Repository = plan.Install[i].Atom.CPV(), plan.Install[i].Repository
	item.Verified, item.Status = true, "verified"
	item.Impact = impactOf(plan, check.PreExisting)
	item.Stages = [][]string{targets}
	return nil
}

func (item repairSuggestion) matches(action resolve.PkgAction) bool {
	return action.Atom != nil && action.Atom.CP() == item.Package &&
		(item.Repository == "" || action.Repository == item.Repository) &&
		(item.Selected == "" || action.Atom.CPV() == item.Selected)
}

func (s *suggestionSearch) check(item repairSuggestion, cfg resolve.ResolveConfig, targets []string) bool {
	item.RequiresApproval = true
	item.PreviewOptions = append([]string{"--pretend"}, item.PreviewOptions...)
	s.verify(&item, cfg, targets)
	// A confirmed move is useful evidence even if no solution was found.
	// Never recommend a speculative exception or additional target.
	if item.Verified || item.PreviousPackage != "" {
		s.found = append(s.found, item)
	}
	return item.Verified
}

func repairSuggestions(ctx context.Context, nodes graph.ResolverNodes, g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, r *resolve.ResolveResult) []repairSuggestion {
	if g == nil || r == nil || ctx.Err() != nil {
		return nil
	}
	budget := effortFor(ctx).budget
	limit := budget.versions
	if !previewSupported(cfg) || cfg.UsePkg || cfg.UsePkgOnly || cfg.GetBinPkg || cfg.GetBinPkgOnly || cfg.KeepGoing || r.Incomplete != nil || len(targets) == 0 {
		limit = 0
	}
	cfg.Pretend = true
	s := suggestionSearch{ctx: ctx, g: g, targets: targets, cfg: cfg, left: limit}
	owners := conflictOwners(r, "post-solve-verification", "slot-conflict", "no-installable-candidate", "use-change", "required-use")
	s.moves(owners)
	if !s.solved() && s.ready() {
		s.consumers(r)
	}
	if !s.solved() && s.ready() && nodes != nil && budget.intermediate > 0 {
		s.intermediate(nodes, budget)
	}
	if !s.solved() && s.ready() {
		s.exceptions(r, cfg, nil, false)
	}
	if ctx.Err() != nil {
		return nil
	}
	slices.SortStableFunc(s.found, rankSuggestions)
	return s.found
}

func (s *suggestionSearch) solved() bool {
	return slices.ContainsFunc(s.found, func(item repairSuggestion) bool {
		return item.Verified && item.Impact.Removals == 0 && len(item.Impact.Downgrades) == 0 && item.Impact.Deferred == nil
	})
}

func (s *suggestionSearch) consumers(r *resolve.ResolveResult) {
	seen := map[string]bool{}
	for _, d := range r.ConflictDetails {
		var owners []string
		switch d.Kind {
		case "slot-conflict":
			for _, req := range d.Requirements {
				if cp, ok := strings.CutPrefix(req.Reason, "dependency of "); ok {
					owners = append(owners, cp)
				}
			}
		case "post-solve-verification":
			// A verified complete-graph retry already covers this consumer.
			if len(d.Alternatives) == 0 {
				owners = append(owners, d.Package)
			}
		}
		for _, cp := range owners {
			if seen[cp] || slices.Contains(s.targets, cp) {
				continue
			}
			seen[cp] = true
			if _, ok := exactInstalledRemoval(s.g, cp); !ok {
				continue
			}
			if !s.ready() {
				return
			}
			cfg := s.cfg
			cfg.Oneshot, cfg.CompleteGraph, cfg.Update, cfg.ExplicitReinstall = true, true, true, false
			item := repairSuggestion{Kind: "update-consumer", Package: cp, PreviewOptions: []string{"--oneshot", "--complete-graph", "--update"}}
			if s.check(item, cfg, append(slices.Clone(s.targets), cp)) && s.solved() {
				return
			}
		}
	}
}

func (s *suggestionSearch) intermediate(nodes graph.ResolverNodes, budget effortBudget) {
	if s.left < 2 || len(s.targets) != 1 || strings.HasPrefix(s.targets[0], "@") {
		return
	}
	cfg := s.cfg
	cfg.CompleteGraph, cfg.Oneshot, cfg.AllowWorldHolds = true, true, false
	budget.attempts = s.left
	search := repairSearch{ctx: s.ctx, budget: budget, cfg: cfg, targets: s.targets, started: time.Now()}
	err := search.intermediates(nodes, s.g, nil)
	s.left -= search.attempts
	if err != nil {
		return
	}
	for _, choice := range search.best {
		// An unversioned request might simply retain the intermediate.
		// Only describe a ladder if the final stage advances past it.
		last := len(choice.Stages) - 1
		mid, err := atom.ParsePackageAtom(choice.Stages[last-1].Targets[0])
		if err != nil || mid.Version == nil {
			continue
		}
		actions := choice.Stages[last].sources
		i := slices.IndexFunc(actions, func(a resolve.PkgAction) bool {
			return a.Atom != nil && a.Atom.CP() == mid.CP() && a.Atom.Version != nil && a.Atom.Version.Compare(mid.Version) > 0
		})
		if i < 0 {
			continue
		}
		item := repairSuggestion{Kind: "intermediate-upgrade", Package: mid.CP(), Repository: actions[i].Repository, Selected: actions[i].Atom.CPV(), Status: "verified", Verified: true, RequiresApproval: true,
			Impact: &repairImpact{Installs: choice.Actions, Downgrades: choice.Downgrades}, PreviewOptions: []string{"--pretend", "--oneshot", "--complete-graph"}}
		for _, stage := range choice.Stages {
			item.Stages = append(item.Stages, stage.Targets)
		}
		s.found = append(s.found, item)
	}
}

func blockedRequirement(r *resolve.ResolveResult, cp string) (*atom.Atom, string) {
	for _, d := range r.ConflictDetails {
		if d.Kind != "no-installable-candidate" || d.Package != cp || len(d.Requirements) != 1 {
			continue
		}
		req := d.Requirements[0]
		a, err := atom.ParsePackageAtom(req.Atom)
		if err != nil || a.CP() != cp {
			continue
		}
		parent, ok := strings.CutPrefix(req.Reason, "dependency of ")
		if !ok {
			return a, ""
		}
		return a, parent
	}
	return nil, ""
}

// Each retry follows a structured blocker from the previous solve, with
// its own copy of policy and the original targets. Only testing keywords
// can be combined. A mask exception always stands alone.
func (s *suggestionSearch) exceptions(r *resolve.ResolveResult, cfg resolve.ResolveConfig, chain []repairSuggestion, keywordsOnly bool) {
	if !s.ready() || cfg.PortageConfig == nil || r.Incomplete != nil || len(chain) >= effortFor(s.ctx).budget.edits {
		return
	}
	for _, cp := range conflictOwners(r, "no-installable-candidate", "slot-conflict") {
		node := s.g.Packages[cp]
		if node == nil || slices.ContainsFunc(s.found, func(item repairSuggestion) bool { return item.Package == cp && item.PreviousPackage != "" }) {
			continue
		}
		constraint, parent := blockedRequirement(r, cp)
		if keywordsOnly && constraint == nil {
			continue
		}
		var versions []*resolve.VersionInfo
		for _, v := range node.Versions {
			if v != nil && v.Available && v.Version != nil && atom.ValidRepositoryName(v.Repository) &&
				(constraint == nil || constraint.MatchesProvider(v.Version, v.Slot, v.Subslot, v.Repository)) {
				versions = append(versions, v)
			}
		}
		slices.SortFunc(versions, compareRepairVersion)
		for _, v := range versions {
			if !s.ready() {
				return
			}
			item, ok := exactPolicyException(cfg.PortageConfig, cp, v)
			if !ok || keywordsOnly && item.Kind != "keyword-exception" {
				continue
			}
			trial := cfg
			trial.PortageConfig = repairPolicy(cfg.PortageConfig, item.Change.Family+" "+item.Change.After)
			if item.Kind != "keyword-exception" || constraint == nil {
				s.check(item, trial, s.targets)
			} else {
				item.Change.Package, item.Change.RequiredBy = cp, parent
				s.tryKeywords(trial, append(chain, item))
			}
			if s.solved() {
				return
			}
		}
	}
}

func (s *suggestionSearch) tryKeywords(cfg resolve.ResolveConfig, chain []repairSuggestion) {
	item := chain[0]
	blocked := s.verify(&item, cfg, s.targets, chain[1:]...)
	if blocked != nil {
		s.exceptions(blocked, cfg, chain, true)
		return
	}
	if !item.Verified {
		return
	}
	item.RequiresApproval, item.PreviewOptions = true, []string{"--pretend"}
	if len(chain) > 1 {
		item.Kind, item.Change = "keyword-exceptions", nil
		for _, step := range chain {
			item.Changes = append(item.Changes, *step.Change)
		}
	}
	s.found = append(s.found, item)
}

func exactPolicyException(pc *portage.Config, cp string, v *resolve.VersionInfo) (repairSuggestion, bool) {
	arch := pc.MakeConf["ARCH"]
	cpv := cp + "-" + v.Version.Raw
	exact := "=" + cpv + "::" + v.Repository
	if _, err := atom.ParsePackageAtom(exact); err != nil {
		return repairSuggestion{}, false
	}
	slot := v.Slot
	if v.Subslot != "" {
		slot += "/" + v.Subslot
	}
	mask := pc.PackageMaskStatus(cpv, slot, v.Repository)
	accepted := pc.KeywordAcceptedFor(cpv, slot, v.Repository, v.Keywords, arch)
	item := repairSuggestion{Package: cp, Repository: v.Repository, Selected: cpv}
	switch {
	case mask.Masked && accepted:
		item.Kind = "mask-exception"
		item.Change = &policyChange{Family: "package.unmask", After: exact}
		item.Source = &ruleSource{Path: mask.Source, Rule: mask.Atom, Reason: mask.Reason}
	case !mask.Masked && !accepted && arch != "" && slices.Contains(strings.Fields(v.Keywords), "~"+arch):
		item.Kind = "keyword-exception"
		item.Change = &policyChange{Family: "package.accept_keywords", After: exact + " ~" + arch}
	default:
		return repairSuggestion{}, false
	}
	return item, true
}
