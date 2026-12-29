//go:build tui

package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/search"
	"github.com/airencracken/arise/internal/vdb"
)

func deskExplore(ctx context.Context, req screenRequest) (*explorer, error) {
	if req.arg != "@world" {
		a, err := atom.ParsePackageAtom(req.arg)
		if err != nil || a.Category == "" || (scopedPackage(a.CP(), a.Repo) != req.arg && (a.Slot == "" || a.CP()+":"+a.Slot != req.arg)) {
			return nil, fmt.Errorf("invalid package selection")
		}
	}
	s, err := openExplorer(req.arg)
	if err != nil {
		return nil, err
	}
	base := s.solve(ctx, nil)
	cp, _, _ := strings.Cut(req.arg, ":")
	groups := exploreChoices(base, cp)
	m := newExplorer(ctx, s, groups, base, base, nil)
	if req.flag != "" {
		if base.Problem != "" {
			return nil, fmt.Errorf("preview blocked: %s", base.Problem)
		}
		for g, group := range groups {
			for j, c := range group {
				if c.key.flag == req.flag && c.key.atom == req.arg {
					m.group, m.row = g, j
					return m, nil
				}
			}
		}
		return nil, fmt.Errorf("the current plan has no %s flag on %s", req.flag, req.arg)
	}
	return m, nil
}

func scopedPackage(cp, repo string) string {
	if repo != "" {
		return cp + "::" + repo
	}
	return cp
}

func deskIndexedNames(ctx context.Context, repo string) ([]string, error) {
	if repo == "" {
		return search.IndexedNames(*dbPath, *vdbDir, "", false, true)
	}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return ingest.RepositoryNames(ctx, db, repo)
}

func deskPackages(ctx context.Context, repo string) (deskPage, error) {
	p := deskPage{title: "PACKAGES"}
	installed := map[string][]string{}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err != nil {
		return p, err
	}
	for _, pkg := range pkgs {
		if repo != "" && pkg.Repository != repo {
			continue
		}
		installed[pkg.CP()] = append(installed[pkg.CP()], pkg.Version+":"+pkg.Slot)
	}
	names, err := deskIndexedNames(ctx, repo)
	if repo != "" {
		p.title += "  ::" + repo
	}
	names = slices.AppendSeq(names, maps.Keys(installed))
	slices.Sort(names)
	names = slices.Compact(names)
	p.summary = reportCount(len(names), "name") + "   " + reportCount(len(installed), "installed package") + "   / filter by name"
	if err != nil {
		p.summary = "Installed packages only. Run arise index for repository search."
	}
	if len(issues) > 0 {
		p.summary = "Incomplete installed database. Check arise doctor vdb."
	}
	for _, cp := range names {
		tag, text := "", "Installed   none recorded"
		if vs := installed[cp]; len(vs) > 0 {
			tag = "installed"
			text = "Installed   " + strings.Join(vs, "  ")
		}
		r := p.add(cp, tag, text, screenRequest{name: "versions", arg: cp, flag: repo})
		r.local = tag != ""
		r.action("p", "preview", screenRequest{name: "explore", arg: scopedPackage(cp, repo)})
		if tag != "" {
			r.action("w", "why", screenRequest{name: "why", arg: cp})
			r.action("u", "USE", screenRequest{name: "use", arg: cp})
		}
	}
	return p, nil
}
func deskVersions(cp, repo string) (deskPage, error) {
	p := deskPage{title: "VERSIONS", summary: scopedPackage(cp, repo) + "   Indexed recipes"}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return p, err
	}
	defer db.Close()
	versions, err := ingest.QueryVersions(db, cp)
	if err != nil {
		return p, err
	}
	// Match the sync summary by preferring a release over live sources.
	live := func(v *metadata.PackageMetadata) bool {
		return v.Version == "9999" || slices.Contains(strings.Fields(v.PROPERTIES), "live")
	}
	slices.SortStableFunc(versions, func(a, b *metadata.PackageMetadata) int {
		if live(a) != live(b) {
			if live(a) {
				return 1
			}
			return -1
		}
		if ingest.PreferMetadata(a, b) {
			return -1
		}
		if ingest.PreferMetadata(b, a) {
			return 1
		}
		return 0
	})
	for _, v := range versions {
		if !v.Complete() || (repo != "" && v.Repository != repo) {
			continue
		}
		text := fmt.Sprintf("%s\n%s\n\n# Recipe\n%s   EAPI %s   Slot %s\n%s\n\n# Keywords\n%s\n\n# IUSE\n%s\n\n# Runtime dependencies\n%s\n\n# Build dependencies\n%s\n%s", v.DESCRIPTION, v.HOMEPAGE, v.Repository, v.EAPI, v.SLOT, v.LICENSE, v.KEYWORDS, v.IUSE, v.RDEPEND, v.DEPEND, v.BDEPEND)
		r := p.add(v.Version+"::"+v.Repository, v.SLOT, text)
		r.action("p", "preview package", screenRequest{name: "explore", arg: scopedPackage(cp, repo)})
	}
	if len(p.rows) == 0 {
		p.summary = "No complete indexed recipe for " + scopedPackage(cp, repo)
		p.overview = p.summary
	} else {
		first := p.rows[0]
		var indexed []string
		for _, row := range p.rows {
			indexed = append(indexed, row.name)
		}
		description, rest, _ := strings.Cut(first.text, "\n")
		p.overview = description + "\nIndexed   " + strings.Join(indexed, "  ") + "\n\n# " + first.name + "\n" + rest
	}
	return p, nil
}
func deskWhy(ctx context.Context, cp string) (deskPage, error) {
	p := deskPage{title: "DEPENDENCY PATHS", summary: "Installed evidence for " + cp}
	report, err := explainInstalled(ctx, []string{cp})
	if err != nil {
		return p, err
	}
	for _, x := range report.Results {
		var path []string
		for i, e := range x.Path {
			path = append(path, strings.Repeat("  ", min(i, 10))+e.From+" → "+e.To+"  "+edgeLabel(e))
		}
		if len(path) == 0 {
			path = append(path, "No path from known selections. This alone cannot establish safe removal.")
		}
		p.add(x.CPV, "path", strings.Join(append(path, report.Limits...), "\n"))
		for _, g := range []struct {
			name  string
			edges []planvalidate.Edge
		}{{"runtime", x.Runtime}, {"build", x.Build}, {"ELF", x.ELF}} {
			for _, e := range g.edges {
				r := p.add(e.From, g.name, e.From+" → "+e.To+"\n\n"+edgeLabel(e))
				if _, _, v, err := atom.SplitCPV(e.From); err == nil && v != "" {
					r.next = screenRequest{name: "why", arg: "=" + e.From}
				}
			}
		}
	}
	return p, nil
}

func deskUse(ctx context.Context, flag string) (deskPage, error) {
	p := deskPage{title: "USE FLAGS", column: "Packages"}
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
	p.summary = fmt.Sprintf("%d declared flags   %d installed records   Enter for packages", len(groups), len(pkgs))
	if flag != "" {
		p.column = "Built with flag"
		p.title = "USE  /  " + reportText(flag)
		p.summary = "Installed state   p opens a fresh package preview"
	}
	if len(issues) > 0 {
		p.summary = "Partial installed inventory. Check arise doctor vdb."
	}
	if repoErr != nil || cfgErr != nil {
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
				text := fmt.Sprintf("# %s   %s\nInstalled   %s   Slot %s   %s\n", f, state, pkg.CPV(), pkg.Slot, pkg.Repository)
				if d.Description != "" {
					text += fmt.Sprintf("\n%s\n%s:%d\n", d.Description, d.Path, d.Line)
				}
				text += useInputs(cfg, pkg, f)
				r := p.add(pkg.CPV(), state, text)
				r.action("p", "preview", screenRequest{name: "explore", arg: pkg.CP() + ":" + pkg.Slot, flag: f})
				r.action("w", "why", screenRequest{name: "why", arg: "=" + pkg.CPV()})
				continue
			}
			if d.Description != "" && !seen[d.Description] {
				seen[d.Description] = true
				meanings = append(meanings, pkg.CP()+"   "+d.Description)
			}
			names = append(names, pkg.CPV()+"   "+state)
		}
		if flag == "" {
			text := fmt.Sprintf("# Declared by %s\n%d on   %d off   %d unknown\n", reportCount(len(names), "installed package"), on, len(names)-unknown-on, unknown)
			if len(meanings) > 0 {
				text += "\n# Meanings by package (examples)\n" + strings.Join(meanings, "\n") + "\n"
			}
			text += "\n# Packages\n" + strings.Join(names, "\n")
			r := p.add(f, fmt.Sprint(len(names)), text, screenRequest{name: "flag", arg: f})
			r.action("+", "world on", screenRequest{name: "world-flag", arg: f, flag: "+"})
			r.action("-", "world off", screenRequest{name: "world-flag", arg: f, flag: "-"})
		}
	}
	return p, nil
}
func useInputs(cfg *portage.Config, pkg vdb.Package, f string) string {
	if cfg == nil {
		return "\nPolicy unavailable."
	}
	text := "\n# Current inputs (installed flags may differ)\n"
	for _, layer := range []struct {
		name  string
		flags []string
	}{
		{"Installed IUSE", pkg.IUse}, {"Global USE", cfg.USE}, {"User USE", cfg.UserUSE}, {"Package USE", cfg.PackageUseFor(pkg.CPV(), pkg.Slot, pkg.Repository)}, {"Command USE", cfg.CommandUSE}} {
		for _, raw := range layer.flags {
			if strings.TrimLeft(raw, "+-") == f {
				text += layer.name + "   " + raw + "\n"
			}
		}
	}
	for _, stable := range []bool{false, true} {
		label := "Profile"
		if stable {
			label = "Stable profile"
		}
		if cfg.UseMaskedFor(pkg.CPV(), pkg.Slot, pkg.Repository, f, stable) {
			text += label + "   masked\n"
		}
		if cfg.UseForcedFor(pkg.CPV(), pkg.Slot, pkg.Repository, f, stable) {
			text += label + "   forced\n"
		}
	}
	return text
}
func deskWorldFlag(ctx context.Context, req screenRequest) (deskPage, error) {
	s, err := openExplorer("@world")
	p := deskPage{title: "WORLD  /  " + req.flag + req.arg}
	if err != nil {
		return p, err
	}
	return compareWorldFlag(ctx, s, req)
}

func compareWorldFlag(ctx context.Context, s *exploreSession, req screenRequest) (deskPage, error) {
	p := deskPage{title: "WORLD  /  " + req.flag + req.arg}
	base := s.solve(ctx, nil)
	if !base.Verified {
		return p, fmt.Errorf("original plan blocked: %s", base.Problem)
	}
	policy := *s.cfg.PortageConfig
	token := req.arg
	if req.flag == "-" {
		token = "-" + token
	}
	policy.UserUSE = append(slices.Clone(policy.UserUSE), token)
	policy.USE = append(slices.Clone(policy.USE), token)
	s = &exploreSession{graph: s.graph, cfg: s.cfg, target: s.target, estimates: s.estimates}
	s.cfg.PortageConfig = &policy
	next := s.solve(ctx, nil)
	if !next.Verified {
		return p, fmt.Errorf("preview blocked: %s", next.Problem)
	}
	p.summary = fmt.Sprintf("User USE %s   %d → %d builds   %d → %d removals", token, base.Builds, next.Builds, base.Removals, next.Removals)
	m := newExplorer(ctx, s, nil, base, next, nil)
	cost := func(label string, x explorePlan) string {
		return fmt.Sprintf("# %s\n%d builds   %d removals\nDownload   %s known (%d/%d)\nSerial time   %s known (%d/%d)\n%s", label, x.Builds, x.Removals, formatSize(x.DownloadBytes), x.Sized, x.Builds, formatEstimate(time.Duration(x.MergeSeconds)*time.Second), x.Timed, x.Builds, strings.Join(x.Warnings, "\n"))
	}
	p.add("Cost comparison", "preview", "User USE draft only. Package overrides and profile locks still apply.\n\n"+cost("Original", base)+"\n"+cost("Preview", next))
	for _, line := range m.changes() {
		p.add(line, "change", line)
	}
	return p, nil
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
