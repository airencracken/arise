package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/packagestate"
	"github.com/airencracken/arise/internal/vdb"
)

func runState(args []string, dbPath, vdbPath string) int {
	mode := "json"
	if len(args) > 0 {
		mode = args[0]
	}
	if len(args) > 1 || mode != "json" && mode != "fixture" && mode != "available" && mode != "installed" && mode != "available-cpv" && mode != "installed-cpv" {
		fmt.Fprintf(os.Stderr, "state: expected json, fixture, available, installed, available-cpv, or installed-cpv\n")
		return 2
	}
	if strings.HasPrefix(mode, "installed") {
		pkgs, err := vdb.InstalledIdentities(commandContext, vdbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "state: %v\n", err)
			return 1
		}
		rows := make([]string, 0, len(pkgs))
		for _, pkg := range pkgs {
			rows = append(rows, stateRow(mode, pkg.CPV(), pkg.Repository))
		}
		return printStateRows(mode, rows)
	}
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "state: open db: %v\n", err)
		return 1
	}
	defer db.Close()
	if strings.HasPrefix(mode, "available") {
		var rows []string
		err := ingest.ScanRangeParallel(db, "pkg:", min(8, runtime.GOMAXPROCS(0)), func(m *metadata.PackageMetadata) error {
			rows = append(rows, stateRow(mode, m.CPV(), m.Repository))
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "state: %v\n", err)
			return 1
		}
		return printStateRows(mode, rows)
	}
	snapshot, err := packagestate.Capture(db, vdbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "state: %v\n", err)
		return 1
	}
	if mode == "fixture" {
		snapshot, err = snapshot.Portable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "state: make portable: %v\n", err)
			return 1
		}
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(snapshot); err != nil {
		fmt.Fprintf(os.Stderr, "state: encode: %v\n", err)
		return 1
	}
	return 0
}

func stateRow(mode, cpv, repo string) string {
	if strings.HasSuffix(mode, "-cpv") {
		return cpv
	}
	return cpv + "::" + repo
}

func printStateRows(mode string, rows []string) int {
	if strings.HasSuffix(mode, "-cpv") {
		slices.Sort(rows)
	} else {
		slices.SortFunc(rows, func(a, b string) int {
			left, _, _ := strings.Cut(a, "::")
			right, _, _ := strings.Cut(b, "::")
			if left == right {
				return strings.Compare(a, b)
			}
			return strings.Compare(left, right)
		})
	}
	if *jsonOutput {
		results := make([]packageResult, 0, len(rows))
		for _, row := range rows {
			cpv, repo, _ := strings.Cut(row, "::")
			results = append(results, packageResult{CPV: cpv, Repository: repo})
		}
		return emitResults("state", mode, results, 0)
	}
	out := bufio.NewWriterSize(os.Stdout, 65536)
	for _, row := range rows {
		if _, err := out.WriteString(row + "\n"); err != nil {
			fmt.Fprintf(os.Stderr, "state: %v\n", err)
			return 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "state: %v\n", err)
		return 1
	}
	return 0
}
