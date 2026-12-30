package main

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"
)

type decisionBuild struct {
	Action  jsonAction `json:"action"`
	Seconds *int64     `json:"estimated_seconds"`
}

type decisionCosts struct {
	Without string          `json:"without"`
	Dropped []decisionBuild `json:"dropped"`
	Added   []decisionBuild `json:"added"`
	Note    string          `json:"note,omitempty"`
}

// Independently preview both sets. Neither is a transaction approval, and
// neither should replace the operator's review in Pending.
func compareRequests(ctx context.Context, set pendingSet, cp string) (decisionCosts, error) {
	item, ok := set[cp]
	if !ok {
		return decisionCosts{}, fmt.Errorf("no request for %q. Select a category/package or @world", cp)
	}
	if item.remove {
		return decisionCosts{}, fmt.Errorf("standalone removals are reviewed separately and do not schedule builds")
	}
	before, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
	if err != nil {
		return decisionCosts{}, err
	}
	var full, other pendingReview
	if err := full.preview(ctx, set); err != nil {
		return decisionCosts{}, err
	}
	reduced := maps.Clone(set)
	delete(reduced, cp)
	// When the last install disappears, the remaining requests belong
	// to a later uninstall stage with no build actions.
	if len(full.targets) > 1 {
		if err := other.preview(ctx, reduced); err != nil {
			return decisionCosts{}, fmt.Errorf("without %s: %w", cp, err)
		}
	}
	after, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
	if err != nil {
		return decisionCosts{}, err
	}
	if before != after {
		return decisionCosts{}, fmt.Errorf("system changed during comparison. Refresh and compare again")
	}
	diff := decisionCosts{Without: item.target, Dropped: uniqueBuilds(full, other), Added: uniqueBuilds(other, full)}
	if len(full.later) > 0 || len(full.plan.Uninstall) > 0 || len(other.plan.Uninstall) > 0 {
		diff.Note = "Builds only. Review removals separately."
	}
	return diff, ctx.Err()
}

// Reasons and ordering can change for shared dependencies. Build identity
// includes the selected configuration, including its sorted enabled flags.
func uniqueBuilds(from, against pendingReview) []decisionBuild {
	type identity struct{ domain, cpv, slot, subslot, repo, kind, binary, flags string }
	key := func(a jsonAction) identity {
		return identity{a.Domain, a.CPV, a.Slot, a.Subslot, a.Repository, a.MergeType, a.BinaryMetadataSHA256, strings.Join(a.UseEnabled, " ")}
	}
	shared := map[identity]int{}
	for _, a := range against.plan.Actions {
		shared[key(a)]++
	}
	builds := []decisionBuild{}
	for i, a := range from.plan.Actions {
		k := key(a)
		if shared[k] > 0 {
			shared[k]--
			continue
		}
		b := decisionBuild{Action: a}
		if i < len(from.cost.costs) && from.cost.costs[i].timed {
			seconds := int64(from.cost.costs[i].elapsed / time.Second)
			b.Seconds = &seconds
		}
		builds = append(builds, b)
	}
	return builds
}

func decisionTotal(builds []decisionBuild) (int64, int) {
	var seconds int64
	unknown := 0
	for _, b := range builds {
		if b.Seconds == nil {
			unknown++
		} else {
			seconds += *b.Seconds
		}
	}
	return seconds, unknown
}

func (d decisionCosts) summary() string {
	gone, gu := decisionTotal(d.Dropped)
	added, au := decisionTotal(d.Added)
	if gu+au > 0 {
		return fmt.Sprintf("%d dropped · %d added · %d unknown · net time unknown", len(d.Dropped), len(d.Added), gu+au)
	}
	seconds, verb := gone-added, "saved"
	if seconds < 0 {
		seconds, verb = -seconds, "extra"
	}
	return fmt.Sprintf("%d dropped · %d added · %s %s (serial estimate)", len(d.Dropped), len(d.Added), formatEstimate(time.Duration(seconds)*time.Second), verb)
}

func (d decisionCosts) text() string {
	lines := []string{"Without " + d.Without, d.summary()}
	if d.Note != "" {
		lines = append(lines, d.Note)
	}
	for i, group := range [][]decisionBuild{d.Dropped, d.Added} {
		if len(group) == 0 {
			continue
		}
		seconds, unknown := decisionTotal(group)
		title := "No longer built"
		if i == 1 {
			title = "Built instead"
		}
		if len(group) > unknown {
			title += " · " + formatEstimate(time.Duration(seconds)*time.Second) + " estimated"
		}
		if unknown > 0 {
			title += fmt.Sprintf(" · %d unknown", unknown)
		}
		lines = append(lines, "", title)
		for _, b := range group {
			a := b.Action
			eta := "unknown"
			if b.Seconds != nil {
				eta = formatEstimate(time.Duration(*b.Seconds) * time.Second)
			}
			lines = append(lines, reportText(fmt.Sprintf("  %s:%s::%s  %s  %s", a.CPV, a.Slot, a.Repository, a.Domain, eta)))
			if len(a.UseEnabled) > 0 {
				lines = append(lines, "    USE  "+reportText(strings.Join(a.UseEnabled, " ")))
			}
		}
	}
	return strings.Join(lines, "\n")
}
