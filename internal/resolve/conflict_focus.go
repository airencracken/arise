package resolve

// Keep the original decision order. Reordering the stack would change the
// ancestor overrides used when replaying a sibling. A conflict only changes
// which decision gets the first chance at the remaining budget.
func (r *resolver) replayForConflicts(cycle map[string]bool) []replayDecision {
	if len(r.conflicts) == 0 || len(r.replayChoices) == 0 {
		return nil
	}
	related := make(map[string]bool)
	var queue []string
	add := func(cp string) {
		if cp != "" && !related[cp] {
			related[cp] = true
			queue = append(queue, cp)
		}
	}
	directPolicyConflict := false
	for _, detail := range r.conflictDetails {
		if detail.Kind == "use-change" {
			for _, origin := range r.dependencyProvenance[detail.Package] {
				if r.directTargets[origin.parent] {
					directPolicyConflict = true
				}
			}
		}
		add(detail.Package)
	}
	for _, cp := range r.verificationSubjects {
		add(cp)
	}
	for len(queue) > 0 {
		cp := queue[0]
		queue = queue[1:]
		for _, origin := range r.dependencyProvenance[cp] {
			add(origin.parent)
		}
	}
	choices := append([]replayDecision(nil), r.replayChoices...)
	for i, choice := range choices {
		for _, cp := range choice.subjects {
			if related[cp] || cycle[cp] {
				choices[i].related = true
				break
			}
		}
		// A direct target still requires a USE change after all linked
		// alternatives have been tried. An unrelated version or provider
		// cannot change that requirement. Preserve its chosen index in
		// replay prefixes, but skip branching on it during fallback.
		if directPolicyConflict && !choices[i].related {
			choices[i].order = nil
		}
	}
	return choices
}

// A retained consumer can sometimes be preserved by changing a transitive
// choice. Without complete-graph repair only retry such linked choices.
// For confirmed world cycles, only rewind choices linked to the blocking
// component. Other failures may lack provenance, so retain the fallback.
func conflictReplay(result *ResolveResult, completeGraph bool, visited map[string]bool) (replayDecision, int, map[string]int, map[string]int, bool) {
	decision, next, prefix, state, ok := findReplayState(result.retryChoices, visited, true)
	if ok || result.ReplacementCycle || !completeGraph && terminalVerificationFailure(result) {
		return decision, next, prefix, state, ok
	}
	return nextUnvisitedReplayState(result.retryChoices, visited)
}
