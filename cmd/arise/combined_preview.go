package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// A shallow install can strand retained consumers. A flag transition can
// also require several package.use entries at once. Check a separate
// preview, never change the original request, policy or exit status.
func combinedPreviews(ctx context.Context, graph *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) (*resolve.ConflictAlternative, *resolve.ConflictAlternative) {
	if len(targets) == 0 || ctx.Err() != nil || result.Incomplete != nil || !previewSupported(cfg) || !needsCombinedPreview(result.ConflictDetails, cfg) {
		return nil, nil
	}
	cfg.ExplicitReinstall = false
	cfg.Pretend, cfg.AutoUnmaskWrite = true, false
	cfg.Update, cfg.CompleteGraph = true, true
	search := previewSearch{graph, targets, cfg}
	details := result.ConflictDetails
	// REQUIRED_USE candidates are alternatives, not cumulative edits.
	// Only branch on the initial conflict to bound the number of solves.
	if len(details) != 1 || details[0].Kind != "required-use" {
		p, _ := search.try(ctx, details, "")
		return p, nil
	}
	return search.choose(ctx, details[0])
}

func (search previewSearch) choose(ctx context.Context, conflict resolve.ConflictDetail) (*resolve.ConflictAlternative, *resolve.ConflictAlternative) {
	var best *resolve.ConflictAlternative
	var seed resolve.ConflictDetail
	var feature string
	quick := effortFor(ctx).budget == quickSearch
	for i, choice := range conflict.Alternatives {
		if quick && i > 0 {
			break
		}
		d := conflict
		d.Alternatives = []resolve.ConflictAlternative{choice}
		p, optional := search.try(ctx, []resolve.ConflictDetail{d}, d.Package)
		if p != nil && betterPreview(p, best) {
			best, seed, feature = p, d, optional
		}
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	if quick || feature == "" || !singlePreviewTarget(search.targets, seed.Package) {
		return best, nil
	}
	// A feature tradeoff must be an explicit second option. Recompute
	// the entire closure from the original policy and the chosen seed.
	a := seed.Alternatives[0]
	a.UseChanges = append(slices.Clone(a.UseChanges), feature)
	seed.Alternatives = []resolve.ConflictAlternative{a}
	reduced, _ := search.try(ctx, []resolve.ConflictDetail{seed}, "")
	if reduced == nil || len(reduced.PackageUse) >= len(best.PackageUse) || reduced.ActionCount > best.ActionCount || !noNewDowngrades(reduced.Downgrades, best.Downgrades) {
		return best, nil
	}
	reduced.Kind = "reduced-feature-preview"
	reduced.UseChanges = []string{feature}
	reduced.Summary = fmt.Sprintf("Optional tradeoff. Disable %s on %s. %s", strings.TrimPrefix(feature, "-"), seed.Package, reduced.Summary)
	return best, reduced
}

func singlePreviewTarget(targets []string, cp string) bool {
	if len(targets) != 1 {
		return false
	}
	a, err := atom.ParsePackageAtom(targets[0])
	return err == nil && a.CP() == cp && len(a.UseFlags) == 0
}

func betterPreview(candidate, best *resolve.ConflictAlternative) bool {
	if best != nil && len(candidate.Downgrades) != len(best.Downgrades) {
		return len(candidate.Downgrades) < len(best.Downgrades)
	}
	if best == nil || len(candidate.PackageUse) != len(best.PackageUse) {
		return best == nil || len(candidate.PackageUse) < len(best.PackageUse)
	}
	count := func(a *resolve.ConflictAlternative) int {
		n := 0
		for _, line := range a.PackageUse {
			n += strings.Count(line, " ")
		}
		return n
	}
	if x, y := count(candidate), count(best); x != y {
		return x < y
	}
	return candidate.ActionCount < best.ActionCount
}

type previewSearch struct {
	graph   *resolve.DepGraph
	targets []string
	cfg     resolve.ResolveConfig
}

func (s previewSearch) try(ctx context.Context, details []resolve.ConflictDetail, requester string) (*resolve.ConflictAlternative, string) {
	cfg := s.cfg
	rules := previewPolicy{flags: map[string]string{}}
	var optional string
	flexible := map[string]bool{}
	for pass := 0; pass < effortFor(ctx).budget.previewPasses() && ctx.Err() == nil; pass++ {
		if effortFor(ctx).budget != quickSearch {
			s.collectFlexible(details, flexible)
		}
		before := len(rules.flags)
		if !rules.extend(&cfg, details) || pass > 0 && before == len(rules.flags) {
			return nil, ""
		}
		candidate, err := resolve.ResolveContext(ctx, s.graph, s.targets, cfg)
		if candidate == nil || ctx.Err() != nil || candidate.Incomplete != nil || len(candidate.Uninstall) > 0 {
			return nil, ""
		}
		if err != nil || !candidate.Verified || len(candidate.Conflicts) != 0 {
			details = candidate.ConflictDetails
			if requester != "" && pass == 0 {
				optional = optionalFeature(details, requester, rules.flags)
			}
			continue
		}
		if !validPreviewPlan(ctx, s.graph, candidate, s.targets, cfg) {
			return nil, ""
		}
		return s.trim(ctx, rules.lines, flexible, candidate), optional
	}
	return nil, ""
}

// Only consider switches traced by the resolver to at least two dependency
// conflicts on the requested package. Never reverse a REQUIRED_USE choice.
func optionalFeature(details []resolve.ConflictDetail, cp string, selected map[string]string) string {
	counts := map[string]int{}
	best := ""
	for _, d := range details {
		seen := map[string]bool{}
		for _, a := range d.Alternatives {
			if a.Kind != "requester-use" || a.Package != cp || len(a.UseChanges) != 1 || !validPreviewRule(a) {
				continue
			}
			flag := a.UseChanges[0]
			if !strings.HasPrefix(flag, "-") || seen[flag] || selected[cp+" "+flag[1:]] != "" {
				continue
			}
			seen[flag] = true
			counts[flag]++
			if counts[flag] >= 2 && (counts[flag] > counts[best] || counts[flag] == counts[best] && flag < best) {
				best = flag
			}
		}
	}
	return best
}

func previewSupported(cfg resolve.ResolveConfig) bool {
	return !cfg.Resume && !cfg.NoDeps && !cfg.OnlyDeps && !cfg.EmptyTree && !cfg.BuildPkgOnly && !cfg.FetchOnly && !cfg.NoReplace && !cfg.AutoUnmaskWrite
}

func validPreviewPlan(ctx context.Context, graph *resolve.DepGraph, candidate *resolve.ResolveResult, targets []string, cfg resolve.ResolveConfig) bool {
	return validatedPreview(ctx, graph, candidate, targets, cfg) != nil
}

func validatedPreview(ctx context.Context, graph *resolve.DepGraph, candidate *resolve.ResolveResult, targets []string, cfg resolve.ResolveConfig) *planvalidate.ValidationResult {
	if candidate == nil || len(candidate.Install) == 0 || ctx.Err() != nil {
		return nil
	}
	audit, err := prepareIndependentPlanAudit(graph, candidate, targets, cfg)
	if err != nil || audit == nil {
		return nil
	}
	check := audit.validate()
	if !check.Valid || ctx.Err() != nil {
		return nil
	}
	return &check
}

func previewAdvice(target string, count int, lines []string) *resolve.ConflictAlternative {
	return &resolve.ConflictAlternative{
		Kind: "combined-preview", Package: target, Validated: true, RequiresApproval: true,
		Summary:        fmt.Sprintf("Preview the same targets with --pretend --update --complete-graph (%d actions, %d package.use entries)", count, len(lines)),
		PreviewOptions: []string{"--pretend", "--update", "--complete-graph"}, PackageUse: lines, ActionCount: count,
	}
}

type previewPolicy struct {
	limit int
	lines []string
	flags map[string]string
}

// Each proposal builds on the previous policy. Stop on contradictory flags
// instead of relying on the user's package.use file order to pick a winner.
func (p *previewPolicy) extend(cfg *resolve.ResolveConfig, details []resolve.ConflictDetail) bool {
	for _, d := range details {
		for i, a := range d.Alternatives {
			if d.Kind == "required-use" && i > 0 {
				break
			}
			if a.Kind != "package-use" {
				continue
			}
			if !validPreviewRule(a) {
				return false
			}
			var changes []string
			for _, flag := range a.UseChanges {
				key := a.Package + " " + strings.TrimPrefix(flag, "-")
				if old, ok := p.flags[key]; ok {
					if flag != old {
						return false
					}
					continue
				}
				p.flags[key] = flag
				changes = append(changes, flag)
			}
			if len(changes) == 0 {
				continue
			}
			if !p.addLine(a.Package, changes) {
				return false
			}
			cfg.PortageConfig = configWithPackageUse(cfg.PortageConfig, a.Package, changes)
		}
	}
	return true
}

func needsCombinedPreview(details []resolve.ConflictDetail, cfg resolve.ResolveConfig) bool {
	verification := false
	edits := 0
	for _, d := range details {
		switch d.Kind {
		case "post-solve-verification":
			verification = true
		case "required-use":
			return true
		case "use-change":
			edits++
		default:
			return false
		}
	}
	return edits > 1 || verification && (!cfg.CompleteGraph || !cfg.Update)
}

func validPreviewRule(a resolve.ConflictAlternative) bool {
	id, err := atom.ParsePackageAtom(a.Package)
	return err == nil && id.CP() == a.Package && len(a.UseChanges) > 0 && !slices.ContainsFunc(a.UseChanges, func(flag string) bool {
		return !depstring.ValidUseName(strings.TrimPrefix(flag, "-"))
	})
}

// Keep the displayed policy directly reusable even if a later pass
// discovered a second constraint for the same package.
func (p *previewPolicy) addLine(cp string, changes []string) bool {
	suffix := " " + strings.Join(changes, " ")
	for i, line := range p.lines {
		if strings.HasPrefix(line, cp+" ") {
			p.lines[i] += suffix
			return true
		}
	}
	if len(p.lines) >= max(128, p.limit) {
		return false
	}
	p.lines = append(p.lines, cp+suffix)
	return true
}
