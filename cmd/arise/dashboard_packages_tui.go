//go:build tui

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/search"
	"github.com/airencracken/arise/internal/vdb"
)

func deskExplore(ctx context.Context, req screenRequest, draft useDraft) (*explorer, error) {
	cp, err := explorePackage(req.arg)
	if err != nil {
		return nil, err
	}
	s, err := openExplorer(req.arg)
	if err != nil {
		return nil, err
	}
	base := s.solve(ctx, nil)

	groups := exploreChoices(base, cp)
	next := base
	if len(draft) > 0 {
		if err := validateDraft(groups, draft); err != nil {
			return nil, err
		}
		next = s.solve(ctx, draft)
	}
	m := newExplorer(ctx, s, groups, base, next, draft)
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
	p.inventory = deskInventory{}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err != nil {
		return p, err
	}
	for _, pkg := range pkgs {
		if repo != "" && pkg.Repository != repo {
			continue
		}
		p.inventory.add(pkg)
	}
	names, err := deskIndexedNames(ctx, repo)
	if repo != "" {
		p.title += "  ::" + repo
	}
	names = slices.AppendSeq(names, maps.Keys(p.inventory))
	slices.Sort(names)
	names = slices.Compact(names)
	p.summary = reportCount(len(names), "name") + "   " + reportCount(len(p.inventory), "installed package") + "   / filter by name"
	if err != nil {
		p.summary = "Installed packages only. Run arise index for repository search."
	}
	if len(issues) > 0 {
		p.summary = "Incomplete installed database. Check arise doctor vdb."
	}
	for _, cp := range names {
		tag, text := "", "Installed   none recorded"
		if records := p.inventory[cp]; len(records) > 0 {
			vs := make([]string, len(records))
			for i, record := range records {
				vs[i] = record.version + ":" + record.slot
			}
			tag = "installed"
			text = "Installed   " + strings.Join(vs, "  ")
		}
		r := p.add(cp, tag, text, screenRequest{name: "versions", arg: cp, flag: repo})
		r.local = tag != ""
		r.action("p", "preview", screenRequest{name: "explore", arg: scopedPackage(cp, repo)})
		if tag != "" {
			r.action("b", "binaries", screenRequest{name: "binary-check", arg: cp})
			r.action("w", "why", screenRequest{name: "why", arg: cp})
			r.action("u", "USE", screenRequest{name: "use", arg: cp})
			r.action("c", "commands", screenRequest{name: "commands", flag: cp})
			r.action("L", "libraries", screenRequest{name: "libraries", flag: cp})
		}
		r.action("v", "slots", screenRequest{name: "slots", arg: cp})
		r.bugAction(cp)
	}
	p.packageColumns(pkgs, repo)
	return p, nil
}

// Reuse the package list's installed snapshot on every cursor movement.
type installedVersion struct{ version, repo, slot, use string }
type deskInventory map[string][]installedVersion

func (inv deskInventory) add(pkg vdb.Package) {
	inv[pkg.CP()] = append(inv[pkg.CP()], installedVersion{pkg.Version, pkg.Repository, pkg.Slot, strings.Join(pkg.Use, " ")})
}

func (r *deskRow) hasRecipe() bool {
	return slices.ContainsFunc(r.extra, func(a deskAction) bool { return a.target.name == "explore" })
}

func (inv deskInventory) load(ctx context.Context, req screenRequest) (deskPage, error) {
	if req.name == "versions" && inv != nil {
		return deskVersions(req.arg, req.flag, inv[req.arg])
	}
	return loadDesk(ctx, req)
}

func versionTarget(cp, version, repo string) string {
	return scopedPackage("="+cp+"-"+version, repo)
}

func deskVersions(cp, repo string, installed []installedVersion) (deskPage, error) {
	p := deskPage{title: "VERSIONS", summary: scopedPackage(cp, repo) + "   Indexed recipes"}
	versions, err := indexedVersions(cp)
	if err != nil {
		if len(installed) == 0 {
			return p, err
		}
		p.summary = "Index unavailable. Showing installed versions only."
	}
	slices.SortStableFunc(versions, func(a, b *metadata.PackageMetadata) int {
		if ingest.PreferMetadata(a, b) {
			return -1
		}
		if ingest.PreferMetadata(b, a) {
			return 1
		}
		return 0
	})
	history := keywordHistory{}
	deltas := make(map[*metadata.PackageMetadata]string)
	for _, v := range slices.Backward(versions) {
		if !v.Complete() || (repo != "" && v.Repository != repo) {
			continue
		}
		c := history.add(versionTarget(cp, v.Version, v.Repository), v.Repository, v.SLOT, v.KEYWORDS)
		if c.Previous != "" {
			deltas[v] = "\n" + c.differences()
		}
	}
	// Prefer releases over live sources only after comparing versions.
	live := func(v *metadata.PackageMetadata) bool {
		return v.Version == "9999" || slices.Contains(strings.Fields(v.PROPERTIES), "live")
	}
	slices.SortStableFunc(versions, func(a, b *metadata.PackageMetadata) int {
		if live(a) == live(b) {
			return 0
		}
		if live(a) {
			return 1
		}
		return -1
	})
	origins, iuse := p.sortColumn("Repository", false), p.sortColumn("IUSE flags", true)
	for _, v := range versions {
		if !v.Complete() || (repo != "" && v.Repository != repo) {
			continue
		}
		text := fmt.Sprintf("%s\n%s\n\n# Recipe\n%s   EAPI %s   Slot %s\n%s\n\n# Keywords\n%s\n\n# IUSE\n%s\n\n# Runtime dependencies\n%s\n\n# Build dependencies\n%s\n%s", v.DESCRIPTION, v.HOMEPAGE, v.Repository, v.EAPI, v.SLOT, v.LICENSE, v.KEYWORDS+deltas[v], v.IUSE, v.RDEPEND, v.DEPEND, v.BDEPEND)
		origins[len(p.rows)] = sortValue{label: v.Repository}
		iuse[len(p.rows)] = sortCount(len(strings.Fields(v.IUSE)))
		r := p.add(v.Version+"::"+v.Repository, v.SLOT, text)
		r.id = versionTarget(cp, v.Version, v.Repository)
		r.action("p", "preview", screenRequest{name: "explore", arg: r.id})
		r.bugAction(cp + "-" + v.Version)
	}
	if err != nil {
		p.overview = p.summary
	} else if len(p.rows) == 0 {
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
	for _, record := range installed {
		if repo != "" && record.repo != repo {
			continue
		}
		p.addInstalledVersion(cp, record, origins)
	}
	if len(installed) > 0 {
		p.summary += "   " + reportCount(len(installed), "installed version")
	}
	return p, nil
}

func (p *deskPage) addInstalledVersion(cp string, record installedVersion, origins map[int]sortValue) {
	target := versionTarget(cp, record.version, record.repo)
	i := slices.IndexFunc(p.rows, func(r deskRow) bool { return r.id == target })
	if i < 0 {
		i = len(p.rows)
		origins[i] = sortValue{label: record.repo}
		name := scopedPackage(record.version, record.repo)
		r := p.add(name, "", "No matching indexed recipe. Only the installed record is available.")
		r.id = target
		r.bugAction(cp + "-" + record.version)
	}
	row := &p.rows[i]
	row.local = true
	row.tag = "installed"
	row.text = fmt.Sprintf("# Installed   %s   slot %s\nUSE   %s\n\n%s", target, record.slot, record.use, row.text)
	row.action("w", "why", screenRequest{name: "why", arg: target})
}

func deskWhy(ctx context.Context, cp string) (deskPage, error) {
	p := deskPage{title: "DEPENDENCY PATHS", summary: "Installed evidence for " + cp}
	report, err := explainInstalled(ctx, []string{"--trace", cp})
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
		row := p.add(x.CPV, "path", strings.Join(append(path, report.Limits...), "\n"))
		row.action("a", "check USE alternatives", screenRequest{name: "why-suggest", arg: "=" + x.CPV})
		row.action("b", "build history", screenRequest{name: "insights", arg: x.CPV})
		for _, route := range x.Trace.Routes {
			root := route[0]
			r := p.add(root.Requirement, root.From, tracePath(route))
			if root.To != x.CPV {
				r.next = screenRequest{name: "why", arg: "=" + root.To}
			}
		}
		for _, e := range x.Trace.Needs {
			p.add(e.To, traceTag(x, e.To, "needs"), tracePath([]planvalidate.Edge{e}), screenRequest{name: "why", arg: "=" + e.To})
		}
		for _, g := range []struct {
			name  string
			edges []planvalidate.Edge
		}{{"runtime", x.Runtime}, {"build", x.Build}, {"ELF", x.ELF}} {
			for _, e := range g.edges {
				r := p.add(e.From, traceTag(x, e.From, "used by · "+g.name), e.From+" → "+e.To+"\n\n"+edgeLabel(e))
				if _, _, v, err := atom.SplitCPV(e.From); err == nil && v != "" {
					r.next = screenRequest{name: "why", arg: "=" + e.From}
				}
			}
		}
	}
	return p, nil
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

func traceTag(x planvalidate.Explanation, neighbor, label string) string {
	if slices.Contains(x.Trace.Cycles, neighbor) {
		return "cycle · " + label
	}
	return label
}

func deskRelease(ctx context.Context, cp string) (deskPage, error) {
	p := deskPage{title: "CONSUMER REBUILDS", summary: "Read-only projection · Verify linkage after rebuilding"}
	report, err := explainInstalled(ctx, []string{"--suggest", cp})
	if err != nil {
		return p, err
	}
	for _, t := range report.Suggestions {
		tag := "review"
		if t.Verified {
			tag = "verified"
		}
		p.add(t.CPV, tag, t.text())
	}
	return p, nil
}
