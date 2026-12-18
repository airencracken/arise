package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

// The installed record may have moved while a local keyword rule still
// names the original package. Only report evidence from its own repository.
// This is advice, never a policy change or a claim that changing it suffices.
func movedKeywordHints(g *resolve.DepGraph, cfg *portage.Config, r *resolve.ResolveResult) []string {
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
		for old := range cfg.PackageAcceptKeywords {
			cp := portage.MovedPackage(old, rules)
			if old == cp || !installed[cp] {
				continue
			}
			if _, ok := cfg.PackageAcceptKeywords[cp]; ok {
				continue
			}
			hints = append(hints, fmt.Sprintf("Review package.accept_keywords. %s moved %s to %s, but a rule still names %s.", repo.Name, old, cp, old))
		}
	}
	slices.Sort(hints)
	return slices.Compact(hints)
}
