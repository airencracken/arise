package main

import (
	"fmt"
	"os"
	"sort"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/resolve"
)

func removalsJSON(command string, actions []resolve.PkgAction) {
	// The resolver walks maps. Keep successive JSON previews comparable.
	sort.Slice(actions, func(i, j int) bool { return actions[i].Atom.String() < actions[j].Atom.String() })
	var rows []resultFields
	for _, a := range actions {
		rows = append(rows, resultFields{"action": a.Action, "atom": a.Atom.String(), "slot": a.Slot, "subslot": a.Subslot, "reason": a.Reason})
	}
	mustEmitResults(command, "preview", rows)
}

func runPrune(dbPath, repoDir string) {
	if *pretend && !*jsonOutput {
		fmt.Println("(pretend mode: no actions will be performed)")
	}

	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "prune: open db: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	g, err := graph.BuildFromState(db, *vdbDir, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "prune: build graph: %v\n", err)
		os.Exit(1)
	}

	rg := g.ToResolveGraph()

	removals, err := resolve.Prune(rg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "prune: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		removalsJSON("prune", removals)
		return
	}
	if len(removals) == 0 {
		fmt.Println("\nNothing to prune.")
		return
	}

	fmt.Printf("\nProposed removals (%d packages):\n", len(removals))
	for _, r := range removals {
		fmt.Printf("  [%s] %s  (reason: %s)\n", r.Action, r.Atom, r.Reason)
	}

	if *pretend {
		return
	}
	fmt.Fprintln(os.Stderr, unsupportedRemovalMessage("prune"))
	os.Exit(1)
}
