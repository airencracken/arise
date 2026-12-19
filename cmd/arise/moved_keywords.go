package main

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

// The installed record may have moved while a local keyword rule still
// names the original package. Only report evidence from its own repository.
func movedKeywordHints(ctx context.Context, g *resolve.DepGraph, targets []string, request resolve.ResolveConfig, r *resolve.ResolveResult) []string {
	cfg := request.PortageConfig
	if r == nil || cfg == nil || len(cfg.PackageAcceptKeywords) == 0 {
		return nil
	}
	owners := map[string]bool{}
	for _, detail := range r.ConflictDetails {
		if detail.Kind != "slot-conflict" {
			continue
		}
		for _, req := range detail.Requirements {
			if cp, ok := strings.CutPrefix(req.Reason, "dependency of "); ok {
				owners[cp] = true
			}
		}
	}
	if len(owners) == 0 {
		return nil
	}
	repos, err := maintainMoveInstRepositories(*repoPath, *portageConfigRoot)
	if err != nil {
		return nil
	}
	var hints []string
	var lines []portage.ConfigLine
	loaded := false
	tried := false
	for _, repo := range repos {
		installed := map[string]bool{}
		for cp := range owners {
			if n := g.Packages[cp]; n != nil {
				for _, v := range n.Versions {
					if v.Installed && v.Repository == repo.Name {
						installed[cp] = true
					}
				}
			}
		}
		if len(installed) == 0 {
			continue
		}
		rules, err := portage.ReadRepositoryUpdates(repo.Root)
		if err != nil {
			continue
		}
		for _, old := range slices.Sorted(maps.Keys(cfg.PackageAcceptKeywords)) {
			cp := portage.MovedPackage(old, rules)
			if old == cp || !installed[cp] {
				continue
			}
			if _, ok := cfg.PackageAcceptKeywords[cp]; ok {
				continue
			}
			if !loaded {
				lines, _ = portage.ReadConfigLines(filepath.Join(*portageConfigRoot, "package.accept_keywords"))
				loaded = true
			}
			hint := fmt.Sprintf("%s moved %s to %s. Review package.accept_keywords for %s.", reportText(repo.Name), reportText(old), reportText(cp), reportText(old))
			if line, policy := movedKeywordPolicy(cfg, lines, old, cp); policy != nil {
				current := strings.Join(strings.Fields(line.Text), " ")
				hint = fmt.Sprintf("%s moved %s to %s. The old keyword rule no longer applies.\n  Review   %s:%d\n  Replace  %s\n  With     %s",
					reportText(repo.Name), reportText(old), reportText(cp), reportText(line.Path), line.Number, reportText(current), reportText(cp+current[len(old):]))
				if !tried && len(targets) > 0 && previewSupported(request) && ctx.Err() == nil {
					// Bound extra work to one independent attempt, even if several rules are stale.
					tried = true
					trial := request
					trial.PortageConfig = policy
					hint += previewMovedKeyword(ctx, g, targets, trial, cp)
				}
				hint += "\n  " + keywordPreviewCommand(targets, request)
			}
			hints = append(hints, hint)
		}
	}
	slices.Sort(hints)
	return slices.Compact(hints)
}

// A map loses incremental changes and their order. Only offer a one-line
// edit if the physical source still matches one unambiguous loaded rule.
func movedKeywordPolicy(cfg *portage.Config, lines []portage.ConfigLine, old, cp string) (portage.ConfigLine, *portage.Config) {
	var empty portage.ConfigLine
	if len(lines) != len(cfg.PackageAcceptKeywordRules) {
		return empty, nil
	}
	index := -1
	for i, rule := range cfg.PackageAcceptKeywordRules {
		fields := strings.Fields(lines[i].Text)
		if len(fields) == 0 || fields[0] != rule.Atom || !slices.Equal(fields[1:], rule.Flags) || rule.Atom == cp {
			return empty, nil
		}
		if rule.Atom == old {
			if index != -1 {
				return empty, nil
			}
			index = i
		}
	}
	if index < 0 || strings.TrimSpace(lines[index].Text[len(old):]) != cfg.PackageAcceptKeywords[old] {
		return empty, nil
	}
	policy := *cfg
	policy.PackageAcceptKeywords = maps.Clone(cfg.PackageAcceptKeywords)
	delete(policy.PackageAcceptKeywords, old)
	policy.PackageAcceptKeywords[cp] = cfg.PackageAcceptKeywords[old]
	policy.PackageAcceptKeywordRules = slices.Clone(cfg.PackageAcceptKeywordRules)
	policy.PackageAcceptKeywordRules[index].Atom = cp
	return lines[index], &policy
}

func previewMovedKeyword(ctx context.Context, g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, cp string) string {
	cfg.Pretend, cfg.AllowWorldHolds = true, true
	plan, err := resolve.ResolveContext(ctx, g, targets, cfg)
	const unresolved = "\n  Could not verify a plan with this change alone."
	if err != nil || plan == nil || !plan.Verified || len(plan.Conflicts) != 0 {
		return unresolved
	}
	check := validatedPreview(ctx, g, plan, targets, cfg)
	if check == nil {
		return unresolved
	}
	for _, action := range plan.Install {
		if action.Atom != nil && action.Atom.CP() == cp {
			summary := fmt.Sprintf("\n  Verified preview with %s  |  %s  |  %s", reportText(action.Atom.CPV()), reportCount(len(plan.Install), "install"), reportCount(len(plan.Uninstall), "removal"))
			if d := plan.DeferredUpdates; d != nil {
				summary += "  |  " + reportCount(len(d.Packages), "deferred update")
			}
			if warning := existingIssueWarning(check); warning != "" {
				summary += "\n  " + warning
			}
			return summary
		}
	}
	return ""
}

func keywordPreviewCommand(targets []string, cfg resolve.ResolveConfig) string {
	world := len(targets) == 1 && targets[0] == "@world" && cfg.Update && cfg.Deep && cfg.NewUse
	if world && previewSupported(cfg) && commandRootPath("/") == "/" &&
		*vdbDir == "/var/db/pkg" && reportText(*portageConfigRoot) == *portageConfigRoot {
		command := "arise"
		if *portageConfigRoot != "/etc/portage" {
			command += " --portage-config-root '" + strings.ReplaceAll(*portageConfigRoot, "'", "'\\''") + "'"
		}
		return "After editing, preview with " + command + " -puDN @world"
	}
	return "After editing, repeat your original request with --pretend and the same paths."
}
