package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/gentooling"
)

type keywordChoice struct {
	Recipe   string   `json:"recipe"`
	Slot     string   `json:"slot"`
	Keywords []string `json:"keywords"`
	Status   string   `json:"status"`
	Previous string   `json:"previous,omitempty"`
	Added    []string `json:"added,omitempty"`
	Removed  []string `json:"removed,omitempty"`
	Trial    string   `json:"trial_keyword,omitempty"`
}

// Feed recipes in ascending version order before filtering exact requests.
// A subslot change still belongs to the same slot's history.
type keywordHistory map[[2]string]keywordChoice

func (h keywordHistory) add(recipe, repo, slot, keywords string) keywordChoice {
	slot, _, _ = strings.Cut(slot, "/")
	key := [2]string{repo, slot}
	c := keywordChoice{Recipe: recipe, Slot: slot, Keywords: strings.Fields(keywords)}
	old, found := h[key]
	h[key] = c
	if found {
		c.Previous = old.Recipe
		for _, kw := range c.Keywords {
			if !slices.Contains(old.Keywords, kw) {
				c.Added = append(c.Added, kw)
			}
		}
		for _, kw := range old.Keywords {
			if !slices.Contains(c.Keywords, kw) {
				c.Removed = append(c.Removed, kw)
			}
		}
	}
	return c
}

func (s *exploreSession) keywordChoices() []keywordChoice {
	if setName.MatchString(s.target) || s.graph == nil {
		return nil
	}
	target, err := atom.ParsePackageAtom(s.target)
	if err != nil || s.graph.Packages[target.CP()] == nil {
		return nil
	}
	var versions []*resolve.VersionInfo
	for _, v := range s.graph.Packages[target.CP()].Versions {
		if v != nil && v.Available && v.Version != nil && v.Repository != "" {
			versions = append(versions, v)
		}
	}
	slices.SortFunc(versions, func(a, b *resolve.VersionInfo) int {
		return cmp.Or(a.Version.Compare(b.Version), strings.Compare(a.Repository, b.Repository), strings.Compare(a.Version.Raw, b.Version.Raw))
	})
	prior := keywordHistory{}
	var choices []keywordChoice
	for _, v := range versions {
		cpv := target.CP() + "-" + v.Version.Raw
		c := prior.add("="+cpv+"::"+v.Repository, v.Repository, v.Slot, v.Keywords)
		if !target.MatchesProvider(v.Version, v.Slot, v.Subslot, v.Repository) {
			continue
		}
		c.classify(s.cfg.PortageConfig, cpv, v)
		choices = append(choices, c)
	}
	slices.Reverse(choices)
	return choices
}

func (c *keywordChoice) classify(policy *portage.Config, cpv string, v *resolve.VersionInfo) {
	arch := policy.MakeConf["ARCH"]
	slot := v.Slot
	if v.Subslot != "" {
		slot += "/" + v.Subslot
	}
	status := policy.KeywordStatusFor(cpv, slot, v.Repository, v.Keywords, arch)
	switch {
	case policy.PackageMaskStatus(cpv, slot, v.Repository).Masked:
		c.Status = "package masked"
	case !gentooling.ValidKeywordName(arch):
		c.Status = "unknown ARCH"
	case status.Accepted && status.Stable:
		c.Status = "stable"
	case status.Accepted:
		c.Status = "accepted"
	case slices.Contains(c.Keywords, arch):
		c.Status = "stable keyword excluded by policy"
	case slices.Contains(c.Keywords, "~"+arch):
		c.Status = "testing"
		c.Trial = "~" + arch
	default:
		c.Status = "not keyworded for " + arch
	}
}

func (s *exploreSession) eligibleKeyword(recipe string) (keywordChoice, error) {
	for _, c := range s.keywordChoices() {
		if c.Recipe == recipe && c.Trial != "" {
			return c, nil
		}
	}
	return keywordChoice{}, fmt.Errorf("choose an eligible exact recipe from arise explore %s --keywords", s.target)
}

func (c keywordChoice) differences() string {
	if c.Previous == "" {
		return "No earlier recipe in this slot and repository"
	}
	var changes []string
	if len(c.Added) > 0 {
		changes = append(changes, "Added "+strings.Join(c.Added, " "))
	}
	if len(c.Removed) > 0 {
		changes = append(changes, "Removed "+strings.Join(c.Removed, " "))
	}
	if len(changes) == 0 {
		changes = append(changes, "Unchanged")
	}
	return "From " + c.Previous + "   " + strings.Join(changes, "   ")
}

func (s *exploreSession) writeKeywords(w io.Writer, machine bool) error {
	if setName.MatchString(s.target) {
		return fmt.Errorf("choose one package for keyword comparison")
	}
	rows := s.keywordChoices()
	if len(rows) == 0 {
		return fmt.Errorf("no indexed recipes for %s", s.target)
	}
	if machine {
		return json.NewEncoder(w).Encode(map[string]any{"arch": s.cfg.PortageConfig.MakeConf["ARCH"], "recipes": rows})
	}
	var b strings.Builder
	for _, c := range rows {
		fmt.Fprintln(&b, reportText(c.Recipe), " ", reportText(c.Status))
		fmt.Fprintln(&b, "  KEYWORDS", reportText(strings.Join(c.Keywords, " ")))
		fmt.Fprintln(&b, " ", reportText(c.differences()))
		if c.Trial != "" {
			fmt.Fprintln(&b, "  Try  arise explore", reportText(s.target), "--keyword", reportText(c.Recipe))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func (s *exploreSession) tryKeyword(ctx context.Context, draft useDraft, c keywordChoice) explorePlan {
	if c.Trial == "" {
		return explorePlan{Problem: "No testing keyword available for this recipe"}
	}
	cfg := s.withDraft(draft)
	policy := *cfg.PortageConfig
	rules := slices.Clone(policy.PackageAcceptKeywordRules)
	if len(rules) == 0 {
		for _, name := range slices.Sorted(maps.Keys(policy.PackageAcceptKeywords)) {
			rules = append(rules, portage.PackageUseRule{Atom: name, Flags: strings.Fields(policy.PackageAcceptKeywords[name])})
		}
	}
	policy.PackageAcceptKeywordRules = append(rules, portage.PackageUseRule{Atom: c.Recipe, Flags: []string{c.Trial}})
	cfg.PortageConfig = &policy
	p := s.solveConfig(ctx, []string{s.target}, cfg)
	p.Keyword = c.Recipe + " " + c.Trial
	return p
}
