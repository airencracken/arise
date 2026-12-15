package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/installedquery"
)

// A running older Arise can invoke the newly installed binary as its query
// helper during a self-upgrade. Prefer the reserved protocol when present,
// and accept its predecessor only when that protocol was not supplied.
func phaseQueryEnvironment(name string) string {
	if value, present := os.LookupEnv("___ARISE_" + name); present {
		return value
	}
	return os.Getenv("ARISE_" + name)
}

// runPhaseQuery is an intentionally narrow, read-only subprocess interface
// used by the isolated Bash worker when a version query was not statically
// precomputed. It is handled before public CLI flag parsing.
func runPhaseQuery(args []string) int {
	if len(args) != 4 {
		fmt.Fprintln(os.Stderr, "phase query: expected operation, domain, atom and caller USE")
		return 2
	}
	operation, domain, query := args[0], args[1], args[2]
	var vdb string
	switch domain {
	case "b":
		vdb = phaseQueryEnvironment("QUERY_BROOT_VDB")
	case "d":
		var present bool
		vdb, present = os.LookupEnv("___ARISE_QUERY_SYSROOT_VDB")
		if !present {
			// Previous workers had no separate SYSROOT control.
			vdb = phaseQueryEnvironment("QUERY_ROOT_VDB")
		}
	case "r":
		vdb = phaseQueryEnvironment("QUERY_ROOT_VDB")
	default:
		fmt.Fprintln(os.Stderr, "phase query: invalid dependency domain")
		return 2
	}
	if !filepath.IsAbs(vdb) {
		fmt.Fprintln(os.Stderr, "phase query: VDB path is not absolute")
		return 2
	}
	callerUse := make(map[string]bool)
	for _, flag := range strings.Fields(args[3]) {
		callerUse[flag] = true
	}
	switch operation {
	case "has-version":
		matched, err := installedquery.Match(vdb, query, callerUse)
		if err != nil {
			fmt.Fprintf(os.Stderr, "phase query: %v\n", err)
			return 2
		}
		if matched {
			fmt.Println("1")
		} else {
			fmt.Println("0")
		}
		return 0
	case "best-version":
		best, err := installedquery.Best(vdb, query, callerUse)
		if err != nil {
			fmt.Fprintf(os.Stderr, "phase query: %v\n", err)
			return 2
		}
		fmt.Println(best)
		return 0
	default:
		fmt.Fprintln(os.Stderr, "phase query: invalid operation")
		return 2
	}
}
