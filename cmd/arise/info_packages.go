package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/portage"
)

// Query only the requested packages. Loading the full resolver state would
// make a system report depend on unrelated records in a damaged VDB.
func infoInstalledPackages() ([]string, error) {
	entries, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	if err != nil {
		return nil, err
	}
	roots := []string{*repoPath}
	for _, entry := range entries {
		if entry.Location != "" {
			roots = append(roots, entry.Location)
		}
	}
	var queries []string
	seenRoot, seenQuery := map[string]bool{}, map[string]bool{}
	for _, root := range roots {
		if root == "" || seenRoot[root] {
			continue
		}
		seenRoot[root] = true
		names, err := portage.InfoPackages(root)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if !seenQuery[name] {
				queries = append(queries, name)
				seenQuery[name] = true
			}
		}
	}
	var packages []string
	seenCPV := map[string]bool{}
	for _, name := range queries {
		matches, err := installedquery.Matches(*vdbDir, name, nil)
		if err != nil {
			return nil, fmt.Errorf("looking up %s: %w", name, err)
		}
		for _, cpv := range matches {
			if seenCPV[cpv] {
				continue
			}
			fi, err := os.Lstat(filepath.Join(*vdbDir, cpv, "CONTENTS"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if fi.Mode().IsRegular() {
				packages = append(packages, cpv)
				seenCPV[cpv] = true
			}
		}
	}
	return packages, nil
}

func printInfoPackages(w io.Writer, packages []string) {
	if len(packages) == 0 {
		return
	}
	var names []string
	versions := make(map[string][]string)
	for _, cpv := range packages {
		cat, pn, version, err := atom.SplitCPV(cpv)
		if err != nil {
			continue
		}
		cp := cat + "/" + pn
		if versions[cp] == nil {
			names = append(names, cp)
		}
		versions[cp] = append(versions[cp], version)
	}
	fmt.Fprintln(w, "\nInstalled packages")
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, cp := range names {
		fmt.Fprintf(table, "  %s\t%s\n", cp, strings.Join(versions[cp], ", "))
	}
	_ = table.Flush()
}
