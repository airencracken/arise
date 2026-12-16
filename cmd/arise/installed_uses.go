package main

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/packagequery"
	"github.com/airencracken/arise/internal/portage"
)

type installedFlag struct {
	Name        string `json:"name"`
	Enabled     *bool  `json:"enabled"`
	Declared    bool   `json:"declared"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path,omitempty"`
	Line        int    `json:"line,omitempty"`
}

func describeInstalledFlags(record packagequery.UseRecord, flags []installedFlag) error {
	if record.Repository == "" {
		return fmt.Errorf("no repository recorded for %s", record.CPV)
	}
	repos, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	if err != nil {
		return err
	}
	keys := make([]string, len(flags))
	for i, f := range flags {
		keys[i] = record.CP + ":" + f.Name
	}
	rows, err := portage.UseDescriptions(repos, record.Repository, keys)
	if err != nil {
		return err
	}
	for i, r := range rows {
		flags[i].Description, flags[i].Path, flags[i].Line = r.Description, r.Path, r.Line
	}
	return nil
}

func installedUseFlags(record packagequery.UseRecord) []installedFlag {
	declared := make(map[string]bool)
	active := make(map[string]bool)
	for raw := range strings.FieldsSeq(record.IUSE) {
		name := strings.TrimLeft(raw, "+-")
		if depstring.ValidUseName(name) {
			declared[name] = true
			active[name] = false
		}
	}
	for raw := range strings.FieldsSeq(record.Active) {
		name := strings.TrimPrefix(raw, "-")
		if depstring.ValidUseName(name) {
			active[name] = raw == name
		}
	}
	flags := make([]installedFlag, 0, len(active))
	for _, name := range slices.Sorted(maps.Keys(active)) {
		f := installedFlag{Name: name, Declared: declared[name]}
		if record.UseRecorded {
			enabled := active[name]
			f.Enabled = &enabled
		}
		flags = append(flags, f)
	}
	return flags
}

func explainInstalledUse(query string, record packagequery.UseRecord) int {
	flags := installedUseFlags(record)
	err := describeInstalledFlags(record, flags)
	if *jsonOutput {
		row := resultFields{"atom": query, "cpv": record.CPV, "repository": record.Repository, "iuse": strings.Fields(record.IUSE), "active": strings.Fields(record.Active), "flags": flags, "use_recorded": record.UseRecorded, "iuse_from_index": record.IUSEFromIndex}
		if err != nil {
			row["description_error"] = err.Error()
		}
		return emitResults("installed", "uses", []resultFields{row}, 0)
	}
	fmt.Println(record.CPV)
	if record.IUSEFromIndex {
		fmt.Println("  IUSE from the current repository index")
	}
	if !record.UseRecorded {
		fmt.Println("  No installed USE record. Flag states are unknown.")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "installed --uses: descriptions unavailable: %v\n", err)
	}
	width := 0
	for _, f := range flags {
		width = max(width, len(f.Name))
	}
	for _, f := range flags {
		mark := "?"
		if f.Enabled != nil {
			if *f.Enabled {
				mark = "+"
			} else {
				mark = "-"
			}
		}
		if f.Description == "" {
			fmt.Printf("  %s%s\n", mark, f.Name)
			continue
		}
		fmt.Printf("  %s%-*s  %s\n", mark, width, f.Name, f.Description)
	}
	return 0
}
