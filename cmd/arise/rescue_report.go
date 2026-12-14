package main

import (
	"fmt"
	"io"
)

func (p repairPlan) interrupted() bool {
	return p.Search != nil && p.Search.Stopped != ""
}

func (p repairPlan) printSearch(w io.Writer) {
	search := p.Search
	if search == nil {
		return
	}
	if search.Escalated {
		fmt.Fprintln(w, "Normal search found no verified repair. Expanded to deep.")
	}
	fmt.Fprintf(w, "  Effort  %s  |  %d of %d attempts\n", search.Effort, p.Attempts, search.AttemptLimit)
	if search.Stopped != "" {
		fmt.Fprintln(w, "  Search stopped early  "+search.Stopped)
	}
	if search.Strategy == "" {
		return
	}
	fmt.Fprintln(w, "  Recommended  "+search.Strategy)
	for _, change := range search.Downgrades {
		fmt.Fprintln(w, "  Downgrade  "+reportText(change))
	}
	if len(search.Alternatives) == 0 {
		return
	}
	fmt.Fprintln(w, "  "+search.Reason)
	removed := 0
	if p.Cleanup != nil {
		removed = len(p.Cleanup.Results)
	}
	fmt.Fprintln(w, "  Option          Actions   Downgrades   Removals   Policy edits")
	actions := 0
	for _, stage := range p.Stages {
		actions += len(stage.Actions)
	}
	fmt.Fprintf(w, "  Recommended  %10d %12d %10d %14d\n", actions, len(search.Downgrades), removed, len(p.Changes))
	for i, a := range search.Alternatives {
		fmt.Fprintf(w, "  Alternative %d%10d %12d %10d %14d\n", i+1, a.Actions, len(a.Downgrades), removed, len(a.Changes))
		for _, change := range a.Downgrades {
			fmt.Fprintln(w, "    Downgrade  "+reportText(change))
		}
		printPolicyReview(w, a.Changes)
		if *verbose {
			for _, stage := range a.Stages {
				for _, act := range stage.Actions {
					fmt.Fprintln(w, "    "+reportText(act.Action+" "+act.CPV))
				}
			}
		}
	}
}

func printPolicyReview(w io.Writer, edits []string) {
	for i, edit := range edits {
		if !*verbose && i == 6 {
			fmt.Fprintf(w, "    %d more policy entries. Review the full list with --verbose or --json.\n", len(edits)-i)
			break
		}
		fmt.Fprintln(w, "    Review policy  "+reportText(edit))
	}
}
