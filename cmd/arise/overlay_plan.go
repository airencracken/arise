package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

type overlayPlan struct {
	SetPins   []string        `json:"pinned_set_entries,omitempty"`
	Set       string          `json:"set"`
	Schema    string          `json:"schema"`
	Without   string          `json:"without"`
	Recipes   int             `json:"excluded_recipes"`
	Pinned    []string        `json:"pinned_world_entries"`
	Installed []overlayOrigin `json:"installed"`
	Rebuild   *explorePlan    `json:"rebuild_trial,omitempty"`
	worldComparison
}

type overlayOrigin struct {
	CPV         string   `json:"cpv"`
	Slot        string   `json:"slot"`
	Status      string   `json:"status"`
	Recipes     []string `json:"same_slot_recipes"`
	Rebuild     string   `json:"rebuild_candidate,omitempty"`
	Downgrade   bool     `json:"downgrade,omitempty"`
	Replacement string   `json:"selected_replacement,omitempty"`
}

// Keep every installed record. Filtering the available recipes before graph
// conversion preserves independent metadata for identical CPVs in two repos.
func (r *overlayPlan) exclude(nodes graph.ResolverNodes) graph.ResolverNodes {
	remaining := make(graph.ResolverNodes, len(nodes))
	for cp, node := range nodes {
		if !slices.ContainsFunc(node.AvailableVersions, func(m *metadata.PackageMetadata) bool { return m.Repository == r.Without }) {
			remaining[cp] = node
			continue
		}
		copyNode := *node
		copyNode.AvailableVersions = nil
		for _, m := range node.AvailableVersions {
			if m.Repository == r.Without {
				r.Recipes++
				continue
			}
			copyNode.AvailableVersions = append(copyNode.AvailableVersions, m)
		}
		if len(copyNode.AvailableVersions) > 0 || len(node.InstalledVersions) > 0 {
			remaining[cp] = &copyNode
		}
	}
	return remaining
}

func (r *overlayPlan) origins(nodes graph.ResolverNodes) {
	selected := map[string]string{}
	if r.After.Verified && !r.After.deferred {
		for _, a := range r.After.choices {
			if a.Atom != nil && a.Repository != "" && a.Repository != r.Without {
				selected[actionScope(a)] = a.Atom.CPV() + "::" + a.Repository
			}
		}
	}
	r.Installed = []overlayOrigin{}
	for cp, node := range nodes {
		for _, pkg := range node.InstalledVersions {
			if pkg.Repository != r.Without {
				continue
			}
			x := overlayOrigin{CPV: pkg.CPV(), Slot: pkg.Slot, Recipes: []string{}, Status: "no recipe"}
			for _, m := range node.AvailableVersions {
				if m.SLOT == pkg.Slot && !m.EAPIBanned && m.Repository != "" {
					x.Recipes = append(x.Recipes, m.CPV()+"::"+m.Repository)
				}
			}
			slices.Sort(x.Recipes)
			if x.Replacement = selected[cp+":"+pkg.Slot]; x.Replacement != "" {
				x.Status = "selected"
			} else if len(x.Recipes) > 0 {
				x.Status = "indexed"
			}
			r.Installed = append(r.Installed, x)
		}
	}
	rank := map[string]int{"no recipe": 0, "indexed": 1, "selected": 2}
	slices.SortFunc(r.Installed, func(a, b overlayOrigin) int {
		if a.Status != b.Status {
			return rank[a.Status] - rank[b.Status]
		}
		return strings.Compare(a.CPV, b.CPV)
	})
}

func compareOverlayPlans(ctx context.Context, name, set string) (overlayPlan, error) {
	if set == "" {
		set = "@world"
	}
	r := overlayPlan{Set: set, Schema: "arise.overlay-plan.v1", Without: name, Pinned: []string{}}
	start, err := comparisonState()
	if err != nil {
		return r, err
	}
	repos, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	if err != nil {
		return r, err
	}
	if name == "" || !slices.ContainsFunc(repos, func(repo portage.RepoEntry) bool { return repo.Name == name }) {
		return r, fmt.Errorf("choose a configured repository from 'arise overlays', got %q", name)
	}
	policy, blocked := portage.PreviewWithoutRepository(ctx, *portageConfigRoot, name)
	s, err := explorerInputs(set)
	if err != nil {
		return r, err
	}
	if s.cfg.WorldSet.LoadError != nil {
		return r, s.cfg.WorldSet.LoadError
	}
	for _, entry := range s.cfg.WorldSet.Entries {
		if a, e := atom.ParsePackageAtom(entry); e == nil && a.Repo == name {
			r.Pinned = append(r.Pinned, entry)
		}
	}
	entries, err := expandIndependentAuditTargets([]string{set}, s.cfg)
	if err != nil {
		return r, err
	}
	for _, entry := range entries {
		if a, e := atom.ParsePackageAtom(entry); e == nil && a.Repo == name && !slices.Contains(r.Pinned, entry) {
			r.SetPins = append(r.SetPins, entry)
		}
	}
	nodes, err := loadExploreNodes()
	if err != nil {
		return r, err
	}
	s.graph = nodes.ToResolveGraph()
	r.Before, err = s.solveWorld(ctx, s.cfg.PortageConfig)
	if err != nil {
		return r, err
	}
	remaining := r.exclude(nodes)
	if blocked != nil {
		r.After.Problem = blocked.Error()
	} else {
		s.graph = remaining.ToResolveGraph()
		r.After, err = s.solveWorld(ctx, policy)
		if err != nil {
			return r, err
		}
	}
	r.origins(remaining)
	if blocked == nil && len(r.Pinned)+len(r.SetPins) == 0 {
		r.tryRebuilds(ctx, s, policy)
	}
	if err = s.checkOverlayInputs(ctx, start, name, policy, blocked); err != nil {
		return r, err
	}
	err = r.compare()
	return r, err
}

// An update can retain an installed package even when it can never be
// rebuilt. Check the remaining same-slot alternatives in a separate solve.
func (r *overlayPlan) tryRebuilds(ctx context.Context, s *exploreSession, policy *portage.Config) {
	var targets []string
	byScope := map[string]*overlayOrigin{}
	for i := range r.Installed {
		x := &r.Installed[i]
		if x.Status != "indexed" {
			continue
		}
		cat, pkg, _, err := atom.SplitCPV(x.CPV)
		if err != nil {
			continue
		}
		scope := cat + "/" + pkg + ":" + x.Slot
		byScope[scope] = x
		target := scope
		// A repository constraint makes the new source explicit even for
		// a same-version rebuild or a fallback to an older version.
		_, repo, _ := strings.Cut(x.Recipes[0], "::")
		if !slices.ContainsFunc(x.Recipes, func(v string) bool { return !strings.HasSuffix(v, "::"+repo) }) {
			target += "::" + repo
		}
		targets = append(targets, target)
	}
	if len(targets) == 0 {
		return
	}
	cfg := s.cfg
	cfg.PortageConfig = policy
	configureSets(&cfg)
	cfg.Update, cfg.AllowWorldHolds, cfg.NoReplace = false, false, false
	cfg.ExplicitReinstall, cfg.Oneshot = true, true
	trial := s.solveConfig(ctx, targets, cfg)
	r.Rebuild = &trial
	if !trial.Verified || trial.deferred {
		return
	}
	for _, a := range trial.choices {
		x := byScope[actionScope(a)]
		if x == nil || a.Atom.Version == nil {
			continue
		}
		source := a.Atom.CPV() + "::" + a.Repository
		if !slices.Contains(x.Recipes, source) {
			continue
		}
		x.Rebuild = source
		old, err := atom.Parse("=" + x.CPV)
		x.Downgrade = err == nil && old.Version != nil && old.Version.Compare(a.Atom.Version) > 0
	}
}

func (s *exploreSession) checkOverlayInputs(ctx context.Context, start draftState, name string, policy *portage.Config, blocked error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.recheckBuildRoots != nil {
		if err := s.recheckBuildRoots(); err != nil {
			return err
		}
	}
	active, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return err
	}
	other, problem := portage.PreviewWithoutRepository(ctx, *portageConfigRoot, name)
	end, err := comparisonState()
	if err != nil {
		return err
	}
	if !start.matches(end) || !reflect.DeepEqual(s.cfg.PortageConfig, active) || !reflect.DeepEqual(policy, other) || fmt.Sprint(blocked) != fmt.Sprint(problem) {
		return fmt.Errorf("system inputs changed during overlay comparison. Retry with a stable system")
	}
	return ctx.Err()
}

func (r overlayPlan) overview() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s without %s   %d recipes excluded   %d installed from this repository\n", r.Set, reportText(r.Without), r.Recipes, len(r.Installed))
	counts := map[string]int{}
	for _, x := range r.Installed {
		counts[x.Status]++
	}
	fmt.Fprintf(&b, "%d without a same-slot recipe   %d with indexed alternatives   %d replacements selected\n", counts["no recipe"], counts["indexed"], counts["selected"])
	for _, pin := range r.Pinned {
		fmt.Fprintln(&b, "Review repository pin in world  ", reportText(pin))
	}
	for _, pin := range r.SetPins {
		fmt.Fprintf(&b, "Review repository pin in %s   %s\n", r.Set, reportText(pin))
	}
	if trial := r.Rebuild; trial != nil {
		if !trial.Verified {
			fmt.Fprintln(&b, "Separate rebuild trial blocked  ", reportText(conflictSummary(trial.Problem)))
		} else {
			fmt.Fprintf(&b, "Separate rebuild trial   %s   %s (excluded from update totals)\n", reportCount(trial.Builds, "build"), reportCount(trial.Removals, "removal"))
			for _, w := range trial.Warnings {
				fmt.Fprintln(&b, "Rebuild warning  ", reportText(w))
			}
		}
	}
	if r.Recipes == 0 {
		fmt.Fprintln(&b, "No recipes from this repository in the index. Check arise sync before relying on this result.")
	}
	r.writeSummary(&b, "Read only. Installed packages stay in place. Indexed recipes may be masked or incompatible.")
	return b.String()
}

func (x overlayOrigin) detail() string {
	switch x.Status {
	case "selected":
		return "Replacement in candidate plan   " + x.Replacement
	case "indexed":
		if x.Downgrade {
			return "Downgrade in separate rebuild trial   " + x.Rebuild
		}
		if x.Rebuild != "" {
			return "Verified in separate rebuild trial   " + x.Rebuild
		}
		return "Same-slot recipes to review   " + strings.Join(x.Recipes, ", ")
	default:
		return "No indexed same-slot source. Check why this package is installed before disabling the overlay."
	}
}

func writeOverlayPlan(ctx context.Context, w io.Writer, name, set string, machine bool) error {
	r, err := compareOverlayPlans(ctx, name, set)
	if err != nil {
		return err
	}
	if machine {
		err = json.NewEncoder(w).Encode(r)
	} else {
		var b strings.Builder
		b.WriteString(r.overview())
		for _, x := range r.Installed {
			fmt.Fprintf(&b, "\n%s:%s   %s\n  %s\n", reportText(x.CPV), reportText(x.Slot), x.Status, reportText(x.detail()))
			fmt.Fprintln(&b, "  arise why ="+reportText(x.CPV))
		}
		for _, row := range r.changes() {
			fmt.Fprintln(&b, reportText(strings.TrimSpace(row.kind+"  "+row.name+"  "+row.detail)))
		}
		_, err = io.WriteString(w, b.String())
	}
	if err == nil && len(r.Pinned) > 0 {
		return fmt.Errorf("world still names the excluded repository. Review the listed pins before disabling it")
	}
	if err == nil && len(r.SetPins) > 0 {
		return fmt.Errorf("%s still names the excluded repository. Review the listed pins before disabling it", r.Set)
	}
	if err == nil && r.Delta == nil {
		return fmt.Errorf("comparison blocked. Review the reported update problems")
	}
	return err
}
