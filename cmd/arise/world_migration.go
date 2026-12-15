package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/moveinst"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

type worldMigration struct {
	Transitions  []blockerTransition `json:"blocker_transitions,omitempty"`
	Moves        map[string]string   `json:"pending_moves,omitempty"`
	OrderFailure string              `json:"build_order_failure,omitempty"`
	Extra        []string            `json:"extra_targets,omitempty"`
	Installs     int                 `json:"install_count"`
	Blockers     []string            `json:"blocker_removals,omitempty"`
	Before       int                 `json:"runtime_before_cleanup"`
	After        int                 `json:"runtime_after_cleanup"`
	Review       []retiredConsumer   `json:"review_after_update,omitempty"`
	Protected    map[string]string   `json:"protected,omitempty"`
	Failure      string              `json:"failure,omitempty"`
}

type retiredConsumer struct {
	CPV        string `json:"cpv"`
	Protection string `json:"protected_now,omitempty"`
}

// A newer recipe may still support the installed slot. Request those
// consumers together once, then examine only the retained VDB packages.
// Keep the original simulation, including its audit failures, intact.
func inspectMigration(ctx context.Context, s repairScenario, w worldSimulation, inventory *worldInventory, roots []string) *worldMigration {
	extra, _ := migrationTargets(s, w.Added)
	if len(extra) > 0 {
		trial := s
		trial.targets = append(slices.Clone(s.targets), extra...)
		candidate, next := worldProjection(ctx, trial, true)
		if next != nil && improvesMigration(w, candidate) {
			w, inventory = candidate, next
		} else {
			extra = nil
		}
	}
	_, pool := migrationTargets(s, w.Added)
	if len(pool) == 0 && len(extra) == 0 {
		return nil
	}
	m := &worldMigration{Transitions: w.Transitions, Extra: extra, Installs: len(w.Actions), Blockers: w.Blockers, Before: w.After, After: w.After, OrderFailure: w.OrderFailure}
	if len(pool) == 0 {
		return m
	}
	var err error
	pool, err = m.excludeMoves(s.pkgs, pool)
	if err != nil {
		m.Failure = fmt.Sprintf("Cannot check repository moves: %v", err)
		return m
	}
	if len(pool) == 0 {
		return m
	}
	elf, err := cleanupELF(ctx, *vdbDir, s.pkgs, pool)
	if err == nil {
		err = m.compare(inventory.before, inventory.after, pool, roots, s.cfg.PortageConfig.SystemSet, elf)
	}
	if err != nil {
		m.Failure = fmt.Sprintf("Cannot check retired consumers: %v", err)
	}
	return m
}

func improvesMigration(original, trial worldSimulation) bool {
	if trial.After >= original.After || trial.OrderFailure != "" && trial.OrderFailure != original.OrderFailure {
		return false
	}
	for _, id := range trial.Blockers {
		if !slices.Contains(original.Blockers, id) {
			return false
		}
	}
	// An improved final count cannot justify new interruption risks.
	for _, next := range trial.Transitions {
		i := slices.IndexFunc(original.Transitions, func(t blockerTransition) bool { return t.Removed == next.Removed })
		if i < 0 || len(additionalIssues(original.Transitions[i].Gap, next.Gap)) > 0 ||
			len(additionalIssues(original.Transitions[i].Remaining, next.Remaining)) > 0 {
			return false
		}
	}
	return true
}

func (m *worldMigration) excludeMoves(pkgs []vdb.Package, pool []string) ([]string, error) {
	var candidates []vdb.Package
	for _, p := range pkgs {
		if _, found := slices.BinarySearch(pool, p.CPV()); found {
			candidates = append(candidates, p)
		}
	}
	repos, err := maintainMoveInstRepositories(*repoPath, *portageConfigRoot)
	if err != nil {
		return nil, err
	}
	moves, err := moveinst.PendingMoves(candidates, repos)
	if err != nil {
		return nil, err
	}
	m.Moves = moves
	return slices.DeleteFunc(pool, func(id string) bool { return moves[id] != "" }), nil
}

func migrationTargets(s repairScenario, findings []planvalidate.Violation) (extra, pool []string) {
	affected := map[string]bool{}
	for _, v := range findings {
		affected[v.Package] = true
	}
	for _, pkg := range s.pkgs {
		if !affected[pkg.CPV()] {
			continue
		}
		switch {
		case hasSlotRecipe(s.nodes[pkg.CP()], pkg.Slot):
			extra = append(extra, pkg.CP()+":"+pkg.Slot)
		case pkg.Category == "dev-python" || pkg.Category == "virtual" && strings.TrimSpace(pkg.Contents) == "":
			pool = append(pool, pkg.CPV())
		}
	}
	slices.Sort(extra)
	slices.Sort(pool)
	return slices.Compact(extra), slices.Compact(pool)
}

// Use the same conservative protection rules on both inventories. Even
// an empty after-state is evidence about runtime dependencies only.
func (m *worldMigration) compare(old, final []planvalidate.Package, pool, world, system []string, elf map[string][]string) error {
	kept := map[string]bool{}
	for _, pkg := range final {
		if pkg.Authority == planvalidate.AuthorityVDB {
			kept[pkg.CPV] = true
		}
	}
	pool = slices.DeleteFunc(slices.Clone(pool), func(id string) bool { return !kept[id] })
	if len(pool) == 0 {
		return nil
	}
	check := func(state []planvalidate.Package) (planvalidate.CleanupResult, error) {
		g, err := planvalidate.NewCleanupGraph(state, pool)
		if err != nil {
			return planvalidate.CleanupResult{}, err
		}
		return g.Select(pool, world, system, elf)
	}
	before, err := check(old)
	if err != nil {
		return err
	}
	after, err := check(final)
	if err != nil {
		return err
	}
	m.Before, m.After = after.Before, after.After
	m.Protected = after.Kept
	for _, id := range after.Remove {
		m.Review = append(m.Review, retiredConsumer{id, before.Kept[id]})
	}
	return nil
}

func (m *worldMigration) print() {
	fmt.Printf("\nWorld migration rehearsal  |  %d installs  |  %d blocker removals\n", m.Installs, len(m.Blockers))
	if len(m.Extra) > 0 {
		fmt.Println("  Also request", reportText(strings.Join(m.Extra, " ")))
		printTransitions(m.Transitions)
	}
	for _, id := range slices.Sorted(maps.Keys(m.Moves)) {
		fmt.Printf("  Renamed  %s -> %s\n", reportText(id), reportText(m.Moves[id]))
	}
	if len(m.Moves) > 0 {
		fmt.Println("  Run arise maintain moveinst --check and replan after resolving moves.")
	}
	for _, id := range slices.Sorted(maps.Keys(m.Protected)) {
		fmt.Printf("  Keep %s  %s\n", reportText(id), reportText(m.Protected[id]))
	}
	if len(m.Review) > 0 {
		fmt.Println("  Recheck only after the update")
	}
	for _, item := range m.Review {
		message := "  " + reportText(item.CPV)
		if item.Protection != "" {
			message += "  (currently " + reportText(item.Protection) + ")"
		}
		fmt.Println(message)
	}
	fmt.Printf("  Projected runtime findings after the update  %d, after hypothetical cleanup  %d\n", m.Before, m.After)
	fmt.Println("  Runtime projection only. Do not remove these packages first. Recheck dependencies and linkage after updating.")
	if len(m.Extra) > 0 && m.OrderFailure != "" {
		fmt.Println("  Trial build order  " + reportText(m.OrderFailure))
	}
	if m.Failure != "" {
		fmt.Println("  Trial blocked  " + reportText(m.Failure))
	}
}
