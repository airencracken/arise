package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// Collect only JSON results so a later lookup failure cannot leave a partial
// document on stdout. Keep existing text streams and exit statuses intact.
func emitResults[T any](command, mode string, rows []T, status int) int {
	doc := struct {
		Schema  int    `json:"schema"`
		Command string `json:"command"`
		Mode    string `json:"mode"`
		Results []T    `json:"results"`
	}{1, command, mode, nonNilRows(rows)}
	if err := json.NewEncoder(os.Stdout).Encode(doc); err != nil {
		fmt.Fprintf(os.Stderr, "%s: encode JSON: %v\n", command, err)
		return 1
	}
	return status
}

func nonNilRows[T any](rows []T) []T {
	if rows == nil {
		return []T{}
	}
	return rows
}

func matchStatus(found bool) int {
	if found {
		return 0
	}
	return 1
}

type resultFields map[string]any

type namedResult struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type packageResult struct {
	Atom       string `json:"atom,omitempty"`
	CP         string `json:"cp,omitempty"`
	CPV        string `json:"cpv,omitempty"`
	Repository string `json:"repository,omitempty"`
}

type ownedPath struct {
	Package string `json:"package"`
	Path    string `json:"path"`
}

// best matches have one result per matched input in argument order.
func printBestMatches(command, mode string, atoms []string, lookup func(string) (string, error)) int {
	var rows []packageResult
	found := false
	for _, query := range atoms {
		best, err := lookup(query)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --%s: %v\n", command, mode, err)
			return 2
		}
		if best == "" {
			continue
		}
		found = true
		if *jsonOutput {
			rows = append(rows, packageResult{Atom: query, CPV: best})
		} else {
			fmt.Println(best)
		}
	}
	if *jsonOutput {
		return emitResults(command, mode, rows, matchStatus(found))
	}
	return matchStatus(found)
}

func printVersion() int {
	if *jsonOutput {
		return emitResults("version", "version", []resultFields{{"version": version}}, 0)
	}
	fmt.Printf("arise %s\n", version)
	return 0
}

// Older commands handle operational failures by exiting directly.
func mustEmitResults[T any](command, mode string, rows []T) {
	if code := emitResults(command, mode, rows, 0); code != 0 {
		os.Exit(code)
	}
}

func jsonPreviewOnly(command string, args []string) bool {
	switch command {
	case "sync", "index", "env-update", "ldconfig", "config", "quickpkg", "depclean", "prune", "revdep-rebuild", "select", "deselect", "uninstall", "unmerge", "remove":
		return true
	case "rescue":
		return len(args) == 0 || args[0] == "apply" && targetPrefix() == ""
	case "recover":
		return len(args) > 0 && args[0] != "status" && args[0] != "inspect-set" && args[0] != "plan-rollback"
	case "news":
		return len(args) > 0 && (args[0] == "display" || args[0] == "read")
	}
	return false
}
