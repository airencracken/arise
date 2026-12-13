package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/resolve"
)

// A shallow install can strand retained consumers. A flag transition can
// also require several package.use entries at once. Check a separate
// preview, never change the original request, policy or exit status.
func combinedPreview(ctx context.Context, graph *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) *resolve.ConflictAlternative {
	if len(targets) == 0 || ctx.Err() != nil || result.Incomplete != nil || !previewSupported(cfg) || !needsCombinedPreview(result.ConflictDetails, cfg) {
		return nil
	}
	cfg.ExplicitReinstall = false
	cfg.Pretend, cfg.AutoUnmaskWrite = true, false
	cfg.Update, cfg.CompleteGraph = true, true
	rules := previewPolicy{flags: map[string]string{}}
	for pass := 0; pass < 4 && ctx.Err() == nil; pass++ {
		before := len(rules.lines)
		if !rules.extend(&cfg, result.ConflictDetails) || pass > 0 && before == len(rules.lines) {
			return nil
		}
		candidate, err := resolve.ResolveContext(ctx, graph, targets, cfg)
		if candidate == nil || ctx.Err() != nil || candidate.Incomplete != nil || len(candidate.Uninstall) > 0 {
			return nil
		}
		if err != nil || !candidate.Verified || len(candidate.Conflicts) != 0 {
			result = candidate
			continue
		}
		if !validPreviewPlan(ctx, graph, candidate, targets, cfg) {
			return nil
		}
		return previewAdvice(targets[0], len(candidate.Install), rules.lines)
	}
	return nil
}

func previewSupported(cfg resolve.ResolveConfig) bool {
	return !cfg.Resume && !cfg.NoDeps && !cfg.OnlyDeps && !cfg.EmptyTree && !cfg.BuildPkgOnly && !cfg.FetchOnly && !cfg.NoReplace && !cfg.AutoUnmaskWrite
}

func validPreviewPlan(ctx context.Context, graph *resolve.DepGraph, candidate *resolve.ResolveResult, targets []string, cfg resolve.ResolveConfig) bool {
	if len(candidate.Install) == 0 {
		return false
	}
	audit, err := prepareIndependentPlanAudit(graph, candidate, targets, cfg)
	return err == nil && audit != nil && audit.validate().Valid && ctx.Err() == nil
}

func previewAdvice(target string, count int, lines []string) *resolve.ConflictAlternative {
	return &resolve.ConflictAlternative{
		Kind: "combined-preview", Package: target, Validated: true,
		Summary:        fmt.Sprintf("Preview the same targets with --pretend --update --complete-graph (%d actions, %d package.use entries)", count, len(lines)),
		PreviewOptions: []string{"--pretend", "--update", "--complete-graph"}, PackageUse: lines, ActionCount: count,
	}
}

type previewPolicy struct {
	lines []string
	flags map[string]string
}

// Each proposal builds on the previous policy. Stop on contradictory flags
// instead of relying on the user's package.use file order to pick a winner.
func (p *previewPolicy) extend(cfg *resolve.ResolveConfig, details []resolve.ConflictDetail) bool {
	for _, d := range details {
		for _, a := range d.Alternatives {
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
			if len(p.lines) >= 128 {
				return false
			}
			p.lines = append(p.lines, a.Package+" "+strings.Join(changes, " "))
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
