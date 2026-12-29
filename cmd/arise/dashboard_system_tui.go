//go:build tui

package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/clean"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

func loadDesk(ctx context.Context, r screenRequest) (deskPage, error) {
	switch r.name {
	case "tui":
		return deskHome(ctx)
	case "news":
		return deskNews(ctx)
	case "news-plan":
		return deskImpact(ctx, r)
	case "use":
		return deskUse(ctx, "")
	case "flag":
		return deskUse(ctx, r.arg)
	case "world-flag":
		return deskWorldFlag(ctx, r)
	case "search":
		return deskPackages(ctx, r.flag)
	case "versions":
		return deskVersions(r.arg, r.flag)
	case "why":
		return deskWhy(ctx, r.arg)
	case "profile":
		return deskProfiles(ctx)
	case "profile-diff":
		return deskProfileDiff(ctx, r.arg)
	case "alternatives":
		return deskAlternatives()
	case "doctor":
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
	p := deskPage{title: "SYSTEM", summary: "Enter opens a view. Checks run on demand."}
	host, _ := os.Hostname()
	status := "# " + host + "   " + commandEnv("ROOT", "/") + "\n"
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err == nil {
		status += reportCount(len(pkgs), "installed record") + "\n"
		if len(issues) > 0 {
			status += "! " + reportCount(len(issues), "inventory issue") + "\n"
		}
	} else {
		status += "! " + err.Error() + "\n"
	}
	if profile, err := filepath.EvalSymlinks(filepath.Join(*portageConfigRoot, "make.profile")); err == nil {
		status += "Profile   " + profile + "\n"
	}
	for _, item := range []struct{ name, title, group, help string }{
		{"search", "Packages", "Explore", "Browse indexed and installed packages. Follow installed dependency paths or preview a build."},
		{"overlays", "Overlays", "Explore", "Browse local repositories and the Gentoo overlay catalog. Inspect packages by origin."},
		{"use", "USE flags", "Explore", "Search flag descriptions and see which installed packages declare each flag. Compare world plans with a temporary USE setting."},
		{"explore", "World plan", "Explore", "Preview deep world updates and experiment with USE flags. Changes stay in memory."},
		{"history", "Merge history", "Watch", "Watch live builds. Press b to rank packages by total or median merge time."},
		{"news", "News", "Review", "Read articles without marking them read. Preview independent migration steps with p."},
		{"dispatch-conf", "Configuration", "Review", "Compare protected files and stage new settings. Review archived versions."},
		{"profile", "Profiles", "Review", "Compare a profile with your active profile, including inherited sources."},
		{"alternatives", "System selections", "Review", "Inspect toolchain and system links without executing selection modules."},
		{"depclean", "Dependency cleanup", "Inspect", "Review proposed removals, retained packages, reverse dependencies, and measured costs."},
		{"clean", "Storage", "Inspect", "Measure retained data and preview cleanup without removing files."},
		{"doctor", "System health", "Rescue", "Inspect installed records, linkages, and dependencies. No target programs are run."},
		{"recover", "Recovery", "Rescue", "Check interrupted transactions first. Inspect recorded paths without initiating rollback."},
	} {
		req := screenRequest{name: item.name}
		if item.name == "explore" {
			req.arg = "@world"
		}
		p.add(item.title, item.group, status+"\n# "+item.title+"\n"+item.help+"\n\n/   Find a screen\n?   Keyboard shortcuts\nEsc   Back one screen", req)
	}
	return p, ctx.Err()
}

func deskDoctor(ctx context.Context) (deskPage, error) {
	p := deskPage{title: "SYSTEM HEALTH"}
	r, err := diagnoseRescue(ctx, commandEnv("ROOT", "/"), *vdbDir)
	if err != nil {
		return p, err
	}
	p.summary = fmt.Sprintf("%d installed records   %d findings", r.Records, len(r.Findings))
	if !r.DependenciesChecked {
		p.summary += "   Dependencies unchecked"
	}
	for _, f := range r.Findings {
		p.add(f.Subject, f.Area, "# "+f.Subject+"\n"+f.Problem+"\n\n# Next check\n"+f.Next)
	}
	return p, nil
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
		p.add(name, r.Status, text.String(), screenRequest{name: "recover", arg: r.ID})
	}
	p.summary = fmt.Sprintf("%d active   %d total   Enter shows recorded paths", active, len(rows))
	return p, ctx.Err()
}

func deskStorage(ctx context.Context, target string) (deskPage, error) {
	p := deskPage{title: "STORAGE"}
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
	p.summary = fmt.Sprintf("%d proposed   %d retained   %s logical   Preview only", len(plan.Results), len(plan.Protected), formatSize(costs.Bytes))
	if plan.Blocker != "" {
		p.summary = "Blocked   " + plan.Blocker
		p.add("Ordering conflict", "blocked", plan.Blocker)
	}
	for _, warning := range costs.Warnings {
		p.add("Measurement", "warning", warning)
	}
	evidence := map[string][]string{}
	for _, c := range costs.Rows {
		evidence[c.CPV] = append(evidence[c.CPV], fmt.Sprintf("Size   %s   %d unmeasured files\nCompile   %s\nLocal binary   %s", formatSize(c.Bytes), c.Skipped, c.Compile.display(1), c.Binary))
	}
	for _, e := range plan.edges {
		evidence[e.from] = append(evidence[e.from], "→ "+e.to+"   "+e.kind)
		evidence[e.to] = append(evidence[e.to], "← "+e.from+"   "+e.kind)
	}
	for _, list := range [][]cleanupItem{plan.Results, plan.Protected} {
		for _, i := range list {
			text := fmt.Sprintf("# %s   %s\n%s\n\n→ needs    ← used by\n%s", i.CPV, i.Action, i.Reason, strings.Join(evidence[i.CPV], "\n"))
			r := p.add(i.CPV, i.Action, text, screenRequest{name: "why", arg: "=" + i.CPV})
			r.action("p", "check alone", screenRequest{name: "depclean", arg: "=" + i.CPV})
		}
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
		p.add(i.Selector, tag, fmt.Sprintf("%s\n%s   %s\n%s:%d", i.Path, i.Arch, i.Status, i.Source.Path, i.Source.Line), screenRequest{name: "profile-diff", arg: i.Selector})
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
	p.add("Changes", "summary", p.overview)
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
		p.add(c.Name, "default", "- "+side(c.Before)+"\n+ "+side(c.After))
	}
	for _, c := range d.Policies {
		p.add(c.Name, c.Kind, "- "+strings.Join(c.Before, " ")+"\n+ "+strings.Join(c.After, " ")+"\n\n# Before\n"+sources(c.BeforeSources)+"\n# After\n"+sources(c.AfterSources))
	}
	p.add("Inheritance", "layers", "# Before\n"+strings.Join(d.Before.Layers, "\n")+"\n\n# After\n"+strings.Join(d.After.Layers, "\n")+"\n\nUnsupported files\n"+strings.Join(append(slices.Clone(d.Before.Unsupported), d.After.Unsupported...), "\n"))
	return p, nil
}

func deskAlternatives() (deskPage, error) {
	p := deskPage{title: "SYSTEM SELECTIONS", summary: "Filesystem evidence only. No modules or target programs run."}
	root, err := os.OpenRoot(commandStatePath("/"))
	if err != nil {
		return p, err
	}
	defer root.Close()
	for _, s := range []struct{ name, link, dir, prefix string }{
		{"Kernel sources", "usr/src/linux", "usr/src", "linux-"},
		{"Rust", "usr/bin/rustc", "etc/env.d/rust", "provider-"},
		{"Java", "etc/java-config-2/current-system-vm", "usr/lib/jvm", ""},
		{"GCC", "usr/bin/gcc", "etc/env.d/gcc", ""},
		{"Python", "usr/bin/python", "usr/bin", "python3."},
	} {
		dest, err := root.Readlink(s.link)
		tag := "link"
		if err != nil {
			tag = "unknown"
			dest = "No selection link detected at this path"
		}
		text := "# Link\n/" + s.link + "\n" + dest + "\n\n# Related entries\n"
		entries, err := fs.ReadDir(root.FS(), s.dir)
		if err != nil {
			text += err.Error()
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), s.prefix) {
				text += "/" + s.dir + "/" + e.Name() + "\n"
			}
		}
		p.add(s.name, tag, text)
	}
	for _, item := range []struct{ name, key, tools string }{
		{"Editor", "EDITOR", "nano emacs ex mg vi vim nvim xemacs"},
		{"Pager", "PAGER", "less more most"},
	} {
		path := "etc/env.d/99" + strings.ToLower(item.key)
		value, err := envSelection(root, path, item.key)
		tag := "env.d"
		if err != nil {
			tag = "unknown"
			value = err.Error()
		}
		text := "# /" + path + "\n" + value + "\n\n# Installed commands\n"
		for _, tool := range strings.Fields(item.tools) {
			for _, dir := range []string{"usr/bin/", "bin/"} {
				if info, err := root.Stat(dir + tool); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
					text += "/" + dir + tool + "\n"
					break
				}
			}
		}
		p.add(item.name, tag, text)
	}
	p.add("Repository profiles", "browse", "Compare profile settings.", screenRequest{name: "profile"})
	return p, nil
}

// Show the stored assignment literally. Never source an env.d file.
func envSelection(root *os.Root, path, key string) (string, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 32768 {
		return "", fmt.Errorf("expected a small regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil {
		return "", err
	}
	if len(data) > 32768 {
		return "", fmt.Errorf("file grew during review")
	}
	var value string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, key+"=") {
			value = line
		}
	}
	if value == "" {
		return "", fmt.Errorf("no %s assignment", key)
	}
	return value, nil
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
