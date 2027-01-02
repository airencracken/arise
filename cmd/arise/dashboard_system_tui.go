//go:build tui

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/clean"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

func loadDesk(ctx context.Context, r screenRequest) (deskPage, error) {
	switch r.name {
	case "bugs":
		return deskBugs(ctx, r)
	case "tui":
		return deskHome(ctx)
	case "news":
		return deskNews(ctx)
	case "news-plan":
		return deskImpact(ctx, r)
	case "library-members":
		return deskLibraryMembers(ctx, r)
	case "commands", "libraries":
		b, err := browseFiles(ctx, r.name, r.flag)
		return deskBrowse(b), err
	case "use":
		return deskUse(ctx, "")
	case "flag":
		return deskUse(ctx, r.arg)
	case "world-flag":
		return deskWorldFlag(ctx, r)
	case "search":
		return deskPackages(ctx, r.flag)
	case "versions":
		pkgs, _, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
		if err != nil {
			return deskPage{}, err
		}
		inventory := deskInventory{}
		for _, pkg := range pkgs {
			if pkg.CP() == r.arg && (r.flag == "" || pkg.Repository == r.flag) {
				inventory.add(pkg)
			}
		}
		return inventory.load(ctx, r)
	case "insights":
		return deskInsights(ctx, r.arg)
	case "solve":
		return deskSolve(ctx, r.arg)
	case "why-suggest":
		return deskRelease(ctx, r.arg)
	case "why":
		return deskWhy(ctx, r.arg)
	case "profile":
		return deskProfiles(ctx)
	case "profile-why":
		return deskProfileWhy(ctx, r)
	case "binaries", "binary-check":
		return deskBinaries(ctx, r)
	case "overlay-plan":
		return deskOverlayPlan(ctx, r.arg, r.flag)
	case "sets", "set-members", "retirement", "slots":
		return deskSetsAndSlots(ctx, r)
	case "profile-plan":
		return deskProfilePlan(ctx, r.arg)
	case "profile-diff":
		return deskProfileDiff(ctx, r.arg)
	case "alternatives":
		return deskAlternatives()
	case "rescue":
		return deskRescue(), nil
	case "python-cleaner":
		report, plan, err := inspectPythonCleanerContext(ctx, commandRootPath("/etc/python-exec/python-exec.conf"), false)
		if err != nil {
			return deskPage{}, err
		}
		return pythonReview(report, plan), ctx.Err()
	case "perl-cleaner":
		return deskPerl(ctx)
	case "bootstrap-plan":
		b, err := previewWorldBootstrap(ctx)
		if err != nil {
			return deskPage{}, err
		}
		p := deskPage{title: "WORLD BOOTSTRAP", summary: "Read-only simulation"}
		p.add("Overview", "", b.text())
		for i, s := range b.Stages {
			for _, a := range s.Actions {
				p.add(a.CPV, fmt.Sprintf("stage %d", i+1), reportText(a.Reason)+"\n\nUSE   "+reportText(strings.Join(a.UseEnabled, " ")))
			}
		}
		return p, nil
	case "doctor":
		if systemArea(r.arg) {
			d, err := systemReport(r.arg)
			if err != nil {
				return deskPage{}, err
			}
			p := deskPage{title: strings.ToUpper(r.arg), summary: d.Target + "   Read-only"}
			p.add("Overview", "", d.Text())
			for _, c := range d.Checks {
				p.add(c.ID, c.Status, c.Detail+"\n\n"+c.Next)
			}
			return p, nil
		}
		return deskDoctor(ctx)
	case "recover":
		return deskJournals(ctx, r.arg)
	case "clean":
		return deskStorage(ctx, r.arg)
	case "depclean":
		return deskDepclean(ctx, r.arg)
	case "dispatch-conf":
		return deskConfig(ctx, r.arg)
	}
	return deskPage{}, fmt.Errorf("unknown view %q", r.name)
}

func deskHome(ctx context.Context) (deskPage, error) {
	p := deskPage{title: "SYSTEM", summary: "Ctrl+P  Find a tool     T  Themes     M  Mouse", column: "Area"}
	host, _ := os.Hostname()
	status := "# " + host + "   " + commandEnv("ROOT", "/") + "\n"
	if profile, err := filepath.EvalSymlinks(filepath.Join(*portageConfigRoot, "make.profile")); err == nil {
		status += "Profile   " + profile + "\n"
	}
	for _, item := range deskViews {
		req := screenRequest{name: item.name}
		if item.name == "explore" {
			req.arg = "@world"
		}
		p.add(item.title, item.group, item.help+"\n\n# Try in the shell\n$ "+deskCLI[item.name]+"\n\n"+status+"\n# Shortcuts\nCtrl+P   Find a tool or action\nT        Preview themes\nM        Toggle mouse and wheel", req)
	}
	return p, ctx.Err()
}

func deskDoctor(ctx context.Context) (deskPage, error) {
	r, err := diagnoseHealth(ctx, currentHealthPaths())
	if err != nil {
		return deskPage{}, err
	}
	return healthPage(r), nil
}
func healthPage(r healthReport) deskPage {
	p := deskPage{title: "SYSTEM HEALTH"}
	p.add("Overview", r.Status, r.text(false))
	p.summary = fmt.Sprintf("%d installed records   %d findings", r.Records, len(r.Findings))
	if !r.DependenciesChecked {
		p.summary += "   Dependencies unchecked"
	}
	for _, f := range r.Findings {
		p.add(f.Subject, f.Area, "# "+f.Subject+"\n"+f.Problem+"\n\n# Next check\n"+f.Next)
	}
	return p
}

func deskJournals(ctx context.Context, id string) (deskPage, error) {
	p := deskPage{title: "RECOVERY"}
	var rows []journalContext
	err := journal.Visit(*journalDir, func(j *journal.Journal) {
		if ctx.Err() != nil {
			return
		}
		if id != "" {
			if j.Summary().ID == id {
				p.summary = id + "   Recorded paths"
				for _, path := range slices.Sorted(j.Paths) {
					p.add(path, "", path)
				}
			}
			return
		}
		rows = append(rows, describeJournal(j, *vdbDir, false))
	})
	if err != nil {
		return p, fmt.Errorf("open journals as the account that ran the operation: %w", err)
	}
	if id != "" {
		if p.summary == "" {
			return p, fmt.Errorf("journal no longer available")
		}
		return p, ctx.Err()
	}
	slices.SortStableFunc(rows, func(a, b journalContext) int {
		if (a.Status == "active") != (b.Status == "active") {
			if a.Status == "active" {
				return -1
			}
			return 1
		}
		return b.updated.Compare(a.updated)
	})
	updated := p.sortColumn("Updated", true)
	active := 0
	for _, r := range rows {
		name := strings.Join(r.packages, ", ")
		if name == "" {
			name = r.ID
		}
		var text strings.Builder
		fmt.Fprintf(&text, "# %s\n%s\n", r.ID, r.Status)
		writeJournalContext(&text, r, false)
		if r.Status == "active" {
			active++
			text.WriteString("\n! Check for running operations before recovery.\nInspect with arise recover status.")
		}
		if !r.updated.IsZero() {
			updated[len(p.rows)] = sortDate(r.updated)
		}
		p.add(name, r.Status, text.String(), screenRequest{name: "recover", arg: r.ID})
	}
	p.summary = fmt.Sprintf("%d active   %d total   Enter shows recorded paths", active, len(rows))
	return p, ctx.Err()
}

func deskStorage(ctx context.Context, target string) (deskPage, error) {
	p := deskPage{title: "STORAGE"}
	sizes := p.sortColumn("Size", true)
	if target != "" {
		o, _, err := cleanOptions([]string{target})
		if err != nil {
			return p, err
		}
		o.Apply = false
		report, err := clean.Run(ctx, o, time.Now())
		if err != nil {
			return p, err
		}
		p.summary = target + "   " + formatSize(report.Bytes) + " eligible   Preview only"
		for _, section := range report.Sections {
			if section.Error != "" {
				p.add(section.Kind, "blocked", section.Error)
			}
			for _, i := range section.Items {
				sizes[len(p.rows)] = sortValue{number: i.Bytes, label: formatSize(i.Bytes)}
				p.add(filepath.Base(i.Path), formatSize(i.Bytes), i.Path+"\n\n"+i.Reason)
			}
		}
		return p, nil
	}
	f := inspectFootprint(ctx, *dbPath, filepath.Join(*binpkgDir, ".arise-recovery"), *journalDir)
	p.summary = formatSize(f.Total) + " measured   Preview cleanup by category"
	if f.Partial {
		p.summary += "   Partial data"
	}
	for _, name := range []string{"journals", "failed-builds", "builds", "cache", "distfiles", "binpkgs"} {
		p.add(name, "preview", "Review eligible "+name+" under your retention settings. No files are removed.", screenRequest{name: "clean", arg: name})
	}
	for _, u := range f.Usage {
		tag := formatSize(u.Bytes)
		if u.Error != "" {
			tag = "partial"
		} else {
			sizes[len(p.rows)] = sortValue{number: u.Bytes, label: tag}
		}
		p.add(u.Role, tag, u.Path+"\n"+u.Error)
	}
	return p, ctx.Err()
}

func deskDepclean(ctx context.Context, target string) (deskPage, error) {
	p := deskPage{title: "DEPENDENCY CLEANUP"}
	var args []string
	if target != "" {
		args = []string{target}
	}
	plan, pkgs, cfg, err := reviewCleanup(context.WithValue(ctx, cleanupViewKey{}, true), args)
	if err != nil {
		return p, err
	}
	costs, err := measureCleanup(ctx, pkgs, cfg, plan.Results)
	if err != nil {
		return p, err
	}
	p.summary = fmt.Sprintf("%d proposed   %d retained   %s   Preview only", len(plan.Results), len(plan.Protected), cleanupLogicalSize(costs.Bytes, costs.Skipped))
	if plan.Blocker != "" {
		p.summary = "Blocked   " + plan.Blocker
		p.add("Ordering conflict", "blocked", plan.Blocker)
	}
	for _, warning := range costs.Warnings {
		p.add("Measurement", "warning", warning)
	}
	evidence := map[string][]string{}
	byCPV := map[string]cleanupCost{}
	for _, c := range costs.Rows {
		byCPV[c.CPV] = c
		evidence[c.CPV] = append(evidence[c.CPV], fmt.Sprintf("Size   %s   %d unmeasured files\nCompile   %s\nLocal binary   %s", formatSize(c.Bytes), c.Skipped, c.Compile.display(1), c.Binary))
	}
	for _, e := range plan.edges {
		evidence[e.from] = append(evidence[e.from], "→ "+e.to+"   "+e.kind)
		evidence[e.to] = append(evidence[e.to], "← "+e.from+"   "+e.kind)
	}
	p.pinned = len(p.rows)
	sizes, compiles, rebuilds := p.sortColumn("Size", true), p.sortColumn(sortCompile, true), p.sortColumn(sortRebuild, true)
	for _, list := range [][]cleanupItem{plan.Results, plan.Protected} {
		for _, i := range list {
			text := fmt.Sprintf("# %s   %s\n%s\n\n→ needs    ← used by\n%s", i.CPV, i.Action, i.Reason, strings.Join(evidence[i.CPV], "\n"))
			if c, ok := byCPV[i.CPV]; ok {
				idx := len(p.rows)
				if c.Skipped == 0 {
					sizes[idx] = sortValue{number: c.Bytes, label: formatSize(c.Bytes)}
				}
				if c.Compile.Packages > 0 {
					compiles[idx] = sortSeconds(c.Compile.Seconds)
				}
				if c.Rebuild.Packages > 0 {
					rebuilds[idx] = sortSeconds(c.Rebuild.Seconds)
				}
			}
			r := p.add(i.CPV, i.Action, text, screenRequest{name: "why", arg: "=" + i.CPV})
			r.action("p", "check alone", screenRequest{name: "depclean", arg: "=" + i.CPV})
		}
	}
	if plan.Complete && plan.Scope == "installed" {
		p.retention = newCleanupRetention(&p, plan.cleanupPreview, byCPV)
	}
	return p, nil
}

func deskProfiles(ctx context.Context) (deskPage, error) {
	p := deskPage{title: "PROFILES"}
	c, err := portage.ListProfiles(ctx, *portageConfigRoot, false)
	if err != nil {
		c, err = portage.ListProfiles(ctx, *portageConfigRoot, true)
	}
	if err != nil {
		return p, err
	}
	p.summary = "Active   " + c.ActivePath
	if c.ActiveError != "" {
		p.summary = c.ActiveError
	}
	for _, i := range c.Profiles {
		tag := i.Status
		if i.Deprecated {
			tag = "deprecated"
		}
		if i.Selected {
			tag = "active"
		}
		p.add(i.Selector, tag, fmt.Sprintf("%s\n%s   %s\n%s:%d", i.Path, i.Arch, i.Status, i.Source.Path, i.Source.Line), screenRequest{name: "profile-diff", arg: i.Selector}).action("p", "preview @world", screenRequest{name: "profile-plan", arg: i.Selector})
		if i.Selected && len(p.rows) > 1 {
			last := len(p.rows) - 1
			selected := p.rows[last]
			copy(p.rows[1:], p.rows[:last])
			p.rows[0] = selected
		}
	}
	return p, nil
}
func deskProfileDiff(ctx context.Context, target string) (deskPage, error) {
	p := deskPage{title: "PROFILE COMPARISON", summary: "Active → " + target + "   Profile inputs only"}
	d, err := portage.CompareProfiles(ctx, *portageConfigRoot, "active", target)
	if err != nil {
		return p, err
	}
	p.overview = profileOverview(d)
	p.add("Changes", "summary", p.overview).action("p", "preview @world", screenRequest{name: "profile-plan", arg: target})
	sources := func(c []portage.ProfileContribution) string {
		var s strings.Builder
		for _, v := range c {
			fmt.Fprintf(&s, "%s:%d   %s\n", v.Source.Path, v.Source.Line, v.Value)
		}
		return s.String()
	}
	for _, c := range d.Defaults {
		side := func(v *portage.ProfileDefault) string {
			if v == nil {
				return "(unset)"
			}
			return v.Value + "\n" + sources(v.Contributions)
		}
		p.add(c.Name, "default", "- "+side(c.Before)+"\n+ "+side(c.After)).action("w", "trace setting", screenRequest{name: "profile-why", arg: target, flag: c.Name})
	}
	for _, c := range d.Policies {
		p.add(c.Name, c.Kind, "- "+strings.Join(c.Before, " ")+"\n+ "+strings.Join(c.After, " ")+"\n\n# Before\n"+sources(c.BeforeSources)+"\n# After\n"+sources(c.AfterSources))
	}
	p.add("Inheritance", "layers", "# Before\n"+strings.Join(d.Before.Layers, "\n")+"\n\n# After\n"+strings.Join(d.After.Layers, "\n")+"\n\nUnsupported files\n"+strings.Join(append(slices.Clone(d.Before.Unsupported), d.After.Unsupported...), "\n"))
	return p, nil
}

// Report policy changes separately from an effective rebuild plan. Package
// overrides, the active environment and repository visibility can all differ.
func profileOverview(d portage.ProfileDiff) string {
	var out strings.Builder
	fmt.Fprintf(&out, "# %s and %s changed\nProfile only. Local overrides excluded.\n", reportCount(len(d.Defaults), "default"), reportCount(len(d.Policies), "policy section"))
	if n := len(d.Before.Unsupported) + len(d.After.Unsupported); n > 0 {
		out.WriteString("! Partial comparison. See Inheritance for unsupported files.\n")
	}
	if len(d.Defaults)+len(d.Policies) == 0 {
		out.WriteString("No default or policy changes.\n")
	}
	// USE changes should be visible before potentially long variable values.
	for _, use := range []bool{true, false} {
		for _, c := range d.Defaults {
			if (c.Name == "USE") != use {
				continue
			}
			fmt.Fprintf(&out, "\n# %s\n", c.Name)
			if c.Kind == "tokens" && c.Before != nil && c.After != nil {
				a, b := strings.Fields(c.Before.Value), strings.Fields(c.After.Value)
				if removed := profileSetDifference(a, b); len(removed) > 0 {
					fmt.Fprintln(&out, "-", strings.Join(removed, " "))
				}
				if added := profileSetDifference(b, a); len(added) > 0 {
					fmt.Fprintln(&out, "+", strings.Join(added, " "))
				}
			} else {
				fmt.Fprintf(&out, "- %s\n+ %s\n", profileDiffValue(c.Before), profileDiffValue(c.After))
			}
		}
	}
	for _, c := range d.Policies {
		fmt.Fprintf(&out, "\n# %s\n", c.Name)
		removed, added := profileSetDifference(c.Before, c.After), profileSetDifference(c.After, c.Before)
		if c.Kind == "ordered_rules" {
			out.WriteString("Rule order matters. Open this section for both sequences.\n")
		}
		for _, line := range removed {
			fmt.Fprintln(&out, "-", line)
		}
		for _, line := range added {
			fmt.Fprintln(&out, "+", line)
		}
	}
	return strings.TrimSpace(out.String())
}

var deskViews = []struct{ name, title, group, help string }{
	{"search", "Packages", "Explore", "Browse indexed and installed packages. Preview with p, stage with + or -, and review with P."},
	{"overlays", "Overlays", "Explore", "Browse local repositories and the Gentoo overlay catalog. Inspect packages by origin or press p to preview an update without a repository."},
	{"commands", "Commands", "Explore", "Which package installed this command? Search for a command, symlink target, path, or package."},
	{"libraries", "Shared libraries", "Explore", "Which programs depend on this library? Browse recorded providers and direct consumers by ABI."},
	{"use", "USE flags", "Explore", "Search flag descriptions and see which installed packages declare each flag. Compare world plans with a temporary USE setting."},
	{"explore", "World plan", "Explore", "Preview deep world updates and experiment with USE flags. Press P to stage a preview."},
	{"sets", "Package sets", "Explore", "Inspect system, selected, installed, rebuild, and local sets. Preview updates, binaries, and overlay changes."},
	{"slots", "Slots", "Explore", "See which versions can coexist, which replace each other, and who depends on their subslots."},
	{"binaries", "Binary packages", "Explore", "Compare source and binary @world plans, merge times, USE flags, and build settings. Start with local packages."},
	{"history", "Merge history", "Watch", "Watch live builds. Press b to rank packages by total or median merge time."},
	{"insights", "Build insights", "Watch", "Check unusually slow merges, historical compile settings, and prior medians."},
	{"news", "News", "Review", "Read current articles without marking them read. Press i for the archive or p for migration steps."},
	{"dispatch-conf", "Configuration", "Review", "Compare protected files and stage new settings. Review archived versions."},
	{"profile", "Profiles", "Review", "Compare inherited settings, trace overrides, and preview @world changes."},
	{"alternatives", "System selections", "Review", "Inspect toolchain and system links without executing selection modules."},
	{"depclean", "Dependency cleanup", "Inspect", "Review proposed removals, retained packages, reverse dependencies, and measured costs."},
	{"clean", "Storage", "Inspect", "Measure retained data and preview cleanup without removing files."},
	{"rescue", "Rescue", "Rescue", "Review system health, interrupted work, and Python and Perl repair plans without running repairs."},
	{"doctor", "System health", "Rescue", "Inspect installed records, linkages, and dependencies. No target programs are run."},
	{"recover", "Recovery", "Rescue", "Check interrupted transactions first. Inspect recorded paths without initiating rollback."},
}

func deskSolve(ctx context.Context, raw string) (deskPage, error) {
	var args []string
	if raw != "" {
		args = strings.Split(raw, "\x00")
	}
	report, err := compareSolutions(ctx, args)
	if err != nil {
		return deskPage{}, err
	}
	p := deskPage{title: "SOLVE", summary: fmt.Sprintf("%d verified · %d rejected · Read-only bounded search", len(report.Solutions), len(report.Rejected))}
	for i, x := range report.Solutions {
		lines := []string{fmt.Sprintf("%d builds · %d binaries · %d removals", x.Builds, x.Binaries, x.Removals)}
		if x.Forecast != nil {
			lines = append(lines, x.Forecast.text())
		}
		lines = append(lines, x.Plan.Changes...)
		for _, stage := range x.Plan.Stages {
			lines = append(lines, stage.Warnings...)
			for _, a := range stage.Actions {
				lines = append(lines, a.CPV+"  "+a.Reason)
			}
		}
		lines = append(lines, x.Plan.Limits...)
		p.add(fmt.Sprintf("%d. %s", i+1, x.Strategy), "verified", strings.Join(lines, "\n"))
	}
	for _, why := range report.Rejected {
		p.add(why, "rejected", why)
	}
	return p, nil
}

func deskInsights(ctx context.Context, raw string) (deskPage, error) {
	var args []string
	if raw != "" {
		args = strings.Split(raw, "\x00")
	}
	if slices.Contains(args, "--json") {
		return deskPage{}, fmt.Errorf("choose --tui or --json")
	}
	report, err := readInsights(ctx, args, time.Now(), io.Discard)
	if err != nil {
		return deskPage{}, err
	}
	p := deskPage{title: "BUILD INSIGHTS", summary: fmt.Sprintf("%d packages · Unusually slow merges first", len(report.Rows))}
	for _, w := range report.Warnings {
		p.add("History warning", "review", w)
	}
	for _, x := range report.Rows {
		row := p.add(x.CPV, x.label(), x.text()+"\n\n"+insightNote, screenRequest{name: "why", arg: "=" + x.CPV})
		row.action("p", "compare build plans", screenRequest{name: "solve", arg: "=" + x.CPV + "\x00--minimize-build-time"})
	}
	if len(report.Rows) == 0 {
		p.add("No matching builds", "history", "Try arise history insights --since 365d or --log FILE.")
	}
	return p, ctx.Err()
}

func deskProfilePlan(ctx context.Context, target string) (deskPage, error) {
	p := deskPage{title: "PROFILE  /  @WORLD", summary: "Active → " + target + "   Read only"}
	r, err := compareProfilePlans(ctx, target)
	if err != nil {
		return p, err
	}
	p.overview = r.overview()
	p.add("Plan comparison", "summary", p.overview)
	for _, row := range r.changes() {
		p.add(row.name, row.kind, row.kind+"   "+row.name+"\n"+row.detail)
	}
	return p, nil
}

func deskProfileWhy(ctx context.Context, req screenRequest) (deskPage, error) {
	p := deskPage{title: "PROFILE  /  " + req.flag, summary: "Global configuration   Active → " + req.arg}
	var traces [2]portage.ProfileVariableTrace
	for i, selector := range []string{"active", req.arg} {
		t, err := portage.ExplainProfileVariable(ctx, *portageConfigRoot, selector, req.flag, os.Environ())
		if err != nil {
			return p, err
		}
		traces[i] = t
	}
	a, b := traceValue(traces[0].Effective), traceValue(traces[1].Effective)
	status := "changed"
	if a == b {
		status = "same"
	}
	p.add("Global value", status, "# Active\n"+a+"\n\n# Candidate\n"+b+"\n\nSelect either trace to see each assignment and local override.")
	p.add("Active", "trace", profileTraceText(traces[0]))
	p.add("Candidate", "trace", profileTraceText(traces[1]))
	return p, nil
}
