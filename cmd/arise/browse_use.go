package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

func browseUse(ctx context.Context, flag string) (browseList, error) {
	p := browseList{title: "USE FLAGS", column: "Packages"}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err != nil {
		return p, err
	}
	groups := map[string][]int{}
	for i, pkg := range pkgs {
		for _, raw := range pkg.IUse {
			f := strings.TrimLeft(raw, "+-")
			if flag == "" || f == flag {
				groups[f] = append(groups[f], i)
			}
		}
	}
	repos, repoErr := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	cfg, cfgErr := portage.LoadEffectiveConfig(*portageConfigRoot)
	p.summary = fmt.Sprintf("%d declared flags   %d installed records   --flag NAME for packages", len(groups), len(pkgs))
	if flag != "" {
		p.column = "Built with flag"
		p.title = "USE  /  " + reportText(flag)
		p.summary = "Installed state and current policy for " + flag
	}
	if len(issues) > 0 {
		p.incomplete = true
		p.summary = "Partial installed inventory. Check arise doctor vdb."
	}
	if repoErr != nil || cfgErr != nil {
		p.incomplete = true
		p.summary = "Incomplete policy or descriptions. Check the profile and repositories."
	}
	desc := installedDescriptions(ctx, pkgs, groups, repos)
	if err := ctx.Err(); err != nil {
		return p, err
	}

	known := make([]bool, len(pkgs))
	for i, pkg := range pkgs {
		st, err := os.Lstat(filepath.Join(*vdbDir, pkg.CPV(), "USE"))
		known[i] = err == nil && st.Mode().IsRegular()
	}
	for _, f := range slices.Sorted(maps.Keys(groups)) {
		var on, unknown int
		var names, meanings []string
		states := map[string]string{}
		seen := map[string]bool{}
		for _, idx := range groups[f] {
			pkg := pkgs[idx]
			state := "off"
			if !known[idx] {
				unknown++
				state = "unknown"
			} else if slices.Contains(pkg.Use, f) {
				on++
				state = "on"
			}
			d := desc[pkg.Repository+" "+pkg.CP()+":"+f]
			if flag != "" {
				p.addUse(cfg, pkg, f, state, d)
				continue
			}
			if d.Description != "" && !seen[d.Description] {
				seen[d.Description] = true
				meanings = append(meanings, pkg.CP()+"   "+d.Description)
			}
			states[pkg.CPV()] = state
			names = append(names, pkg.CPV()+"   "+state)
		}
		if flag == "" {
			text := fmt.Sprintf("# Declared by %s\n%d on   %d off   %d unknown\n", reportCount(len(names), "installed package"), on, len(names)-unknown-on, unknown)
			if len(meanings) > 0 {
				text += "\n# Meanings by package (examples)\n" + strings.Join(meanings, "\n") + "\n"
			}
			text += "\n# Packages\n" + strings.Join(names, "\n")
			p.add(f, fmt.Sprint(len(names)), text, map[string]any{"enabled": on, "disabled": len(names) - unknown - on, "unknown": unknown, "meanings": meanings, "packages": states})
		}
	}
	return p, nil
}

type useInput struct {
	Source string `json:"source"`
	Value  string `json:"value"`
}

func useInputs(cfg *portage.Config, pkg vdb.Package, f string) []useInput {
	if cfg == nil {
		return nil
	}
	inputs := []useInput{}
	for _, layer := range []struct {
		name  string
		flags []string
	}{
		{"Installed IUSE", pkg.IUse}, {"Global USE", cfg.USE}, {"User USE", cfg.UserUSE}, {"Package USE", cfg.PackageUseFor(pkg.CPV(), pkg.Slot, pkg.Repository)}, {"Command USE", cfg.CommandUSE}} {
		for _, raw := range layer.flags {
			if strings.TrimLeft(raw, "+-") == f {
				inputs = append(inputs, useInput{layer.name, raw})
			}
		}
	}
	for _, stable := range []bool{false, true} {
		label := "Profile"
		if stable {
			label = "Stable profile"
		}
		if cfg.UseMaskedFor(pkg.CPV(), pkg.Slot, pkg.Repository, f, stable) {
			inputs = append(inputs, useInput{label, "masked"})
		}
		if cfg.UseForcedFor(pkg.CPV(), pkg.Slot, pkg.Repository, f, stable) {
			inputs = append(inputs, useInput{label, "forced"})
		}
	}
	return inputs
}

// Resolve all requested declarations in one pass per repository.
func installedDescriptions(ctx context.Context, pkgs []vdb.Package, groups map[string][]int, repos []portage.RepoEntry) map[string]portage.UseDescription {
	desc := map[string]portage.UseDescription{}
	queries := map[string][]string{}
	for f, indices := range groups {
		for _, idx := range indices {
			pkg := pkgs[idx]
			queries[pkg.Repository] = append(queries[pkg.Repository], pkg.CP()+":"+f)
		}
	}
	for repo, keys := range queries {
		if ctx.Err() != nil {
			return nil
		}
		rows, err := portage.UseDescriptions(repos, repo, keys)
		if err != nil {
			continue
		}
		for _, d := range rows {
			if d.Description != "" {
				desc[repo+" "+d.Query] = d
			}
		}
	}
	return desc
}

func (p *browseList) addUse(cfg *portage.Config, pkg vdb.Package, f, state string, d portage.UseDescription) {
	text := fmt.Sprintf("# %s   %s\nInstalled   %s   Slot %s   %s\n", f, state, pkg.CPV(), pkg.Slot, pkg.Repository)
	if d.Description != "" {
		text += fmt.Sprintf("\n%s\n%s:%d\n", d.Description, d.Path, d.Line)
	}
	inputs := useInputs(cfg, pkg, f)
	if inputs == nil {
		text += "\nPolicy unavailable."
	} else {
		text += "\n# Current inputs (installed flags may differ)\n"
		for _, input := range inputs {
			text += input.Source + "   " + input.Value + "\n"
		}
	}
	p.add(pkg.CPV(), state, text, map[string]any{"flag": f, "package": pkg.CP(), "slot": pkg.Slot, "repository": pkg.Repository, "description": d.Description, "source": d.Path, "line": d.Line, "policy": inputs})
}
