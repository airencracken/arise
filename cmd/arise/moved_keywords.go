package main

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

// Only use names traced to this specific conflict. A similarly named
// package in another category or repository is not evidence of a move.
func conflictOwners(r *resolve.ResolveResult, kinds ...string) []string {
	var names []string
	for _, d := range r.ConflictDetails {
		if slices.Contains(kinds, d.Kind) {
			names = append(names, d.Package)
			for _, req := range d.Requirements {
				if cp, ok := strings.CutPrefix(req.Reason, "dependency of "); ok {
					names = append(names, cp)
				}
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (s *suggestionSearch) moves(owners []string) {
	cfg := s.cfg.PortageConfig
	if cfg == nil || len(owners) == 0 || len(cfg.PackageAcceptKeywords)+len(cfg.PackageUse) == 0 {
		return
	}
	repos, err := maintainMoveInstRepositories(*repoPath, *portageConfigRoot)
	if err != nil {
		return
	}
	sources := map[string][]portage.ConfigLine{}
	for _, repo := range repos {
		installed := map[string]bool{}
		for _, cp := range owners {
			if n := s.g.Packages[cp]; n != nil {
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
		if err != nil || len(rules) == 0 {
			continue
		}
		for _, family := range []string{"package.accept_keywords", "package.use"} {
			var names []string
			if family == "package.use" {
				names = slices.Sorted(maps.Keys(cfg.PackageUse))
			} else {
				names = slices.Sorted(maps.Keys(cfg.PackageAcceptKeywords))
			}
			for _, old := range names {
				cp := portage.MovedPackage(old, rules)
				if _, exists := slices.BinarySearch(names, cp); old == cp || !installed[cp] || exists {
					continue
				}
				if _, ok := sources[family]; !ok {
					sources[family], _ = portage.ReadConfigLines(filepath.Join(*portageConfigRoot, family))
				}
				item := repairSuggestion{Kind: "stale-keyword-rule", Package: cp, PreviousPackage: old, Repository: repo.Name, Status: "ambiguous"}
				if family == "package.use" {
					item.Kind = "stale-use-rule"
				}
				trial := s.cfg
				line, policy := movedRulePolicy(cfg, sources[family], family, old, cp)
				if policy != nil {
					item.Status = "not-checked"
					item.Source = &ruleSource{Path: line.Path, Line: line.Number}
					item.Change = &policyChange{Family: family, Before: line.Text, After: cp + line.Text[len(old):]}
					trial.PortageConfig = policy
				}
				s.check(item, trial, s.targets)
			}
		}
	}
}

// A map loses incremental changes and their order. Only offer a one-line
// edit if the physical source still matches one unambiguous loaded rule.
func movedRulePolicy(cfg *portage.Config, lines []portage.ConfigLine, family, old, cp string) (portage.ConfigLine, *portage.Config) {
	var empty portage.ConfigLine
	rules := cfg.PackageAcceptKeywordRules
	if family == "package.use" {
		rules = cfg.PackageUseRules
	}
	if len(lines) != len(rules) {
		return empty, nil
	}
	index := -1
	for i, rule := range rules {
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
	if index < 0 {
		return empty, nil
	}
	policy := *cfg
	if family == "package.use" {
		if !slices.Equal(rules[index].Flags, cfg.PackageUse[old]) {
			return empty, nil
		}
		policy.PackageUse = maps.Clone(cfg.PackageUse)
		delete(policy.PackageUse, old)
		policy.PackageUse[cp] = cfg.PackageUse[old]
		policy.PackageUseRules = slices.Clone(rules)
		policy.PackageUseRules[index].Atom = cp
		return lines[index], &policy
	}
	if strings.TrimSpace(lines[index].Text[len(old):]) != cfg.PackageAcceptKeywords[old] {
		return empty, nil
	}
	policy.PackageAcceptKeywords = maps.Clone(cfg.PackageAcceptKeywords)
	delete(policy.PackageAcceptKeywords, old)
	policy.PackageAcceptKeywords[cp] = cfg.PackageAcceptKeywords[old]
	policy.PackageAcceptKeywordRules = slices.Clone(cfg.PackageAcceptKeywordRules)
	policy.PackageAcceptKeywordRules[index].Atom = cp
	return lines[index], &policy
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
