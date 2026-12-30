package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/upgradehistory"
	"github.com/airencracken/arise/internal/vdb"
)

type cleanupItem struct {
	Atom       string `json:"atom"`
	CPV        string `json:"cpv"`
	Slot       string `json:"slot"`
	Subslot    string `json:"subslot"`
	Repository string `json:"repository"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
}
type cleanupPreview struct {
	edges     []graphEdge   // Optional presentation data, excluded from plans and their digests.
	Update    string        `json:"world_update,omitempty"`
	Recipes   int           `json:"matched_recipes,omitempty"`
	Scope     string        `json:"scope,omitempty"`
	Keep      []string      `json:"keep,omitempty"`
	Deselect  []string      `json:"after_deselect,omitempty"`
	Targets   []string      `json:"targets"`
	Before    int           `json:"dependency_findings_before"`
	After     int           `json:"dependency_findings_after"`
	Results   []cleanupItem `json:"results"`
	Protected []cleanupItem `json:"protected"`
}

func cleanupRoots(path string, cfg *portage.Config) ([]string, error) {
	direct, inherited, err := selectionRoots(path, cfg)
	return slices.Concat(direct, inherited), err
}

// Keep literal selections separate. Deselecting one cannot cancel
// protection inherited through another set or the active profile.
func selectionRoots(path string, cfg *portage.Config) (direct, inherited []string, err error) {
	if cfg == nil || len(cfg.SystemSet) == 0 {
		return nil, nil, fmt.Errorf("missing profile system set, cannot establish protected packages")
	}
	if _, err = os.Stat(path); err != nil {
		return nil, nil, fmt.Errorf("read world: %w", err)
	}
	c := newSetCatalog(cfg)
	c.worldPath = path
	c.staticRoots = true
	direct, err = c.expand("@selected-packages")
	if err != nil {
		return nil, nil, err
	}
	saved, err := c.expand("@selected-sets")
	if err != nil {
		return nil, nil, fmt.Errorf("cannot establish protected packages for world set: %w", err)
	}
	return direct, slices.Concat(saved, cfg.ProfileSet), nil
}

// Older NEEDED.ELF.2 records omit the optional multilib category.
func linkageKey(abi, name string) string {
	machine, _, _ := strings.Cut(abi, "/")
	return machine + " " + name
}

// Collect recorded reverse consumers in one pass for the entire target set.
// Conservatively retain duplicate providers, even for private search paths.
func cleanupELF(ctx context.Context, path string, pkgs []vdb.Package, targets []string) (map[string][]string, error) {
	db, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	selected := map[string]bool{}
	for _, id := range targets {
		selected[id] = true
	}
	providers := map[string][]string{}
	var consumers []linkageRow
	for _, pkg := range pkgs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := readLinkage(db, pkg.CPV())
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if selected[row.owner] && row.soname != "" {
				key := linkageKey(row.abi, row.soname)
				providers[key] = append(providers[key], row.owner)
			}
			if row.needed != "" {
				consumers = append(consumers, row)
			}
		}
	}
	users := map[string][]string{}
	for _, row := range consumers {
		for name := range strings.SplitSeq(row.needed, ",") {
			for _, id := range providers[linkageKey(row.abi, strings.TrimSpace(name))] {
				if id != row.owner {
					users[id] = append(users[id], row.owner)
				}
			}
		}
	}
	for id, list := range users {
		slices.Sort(list)
		users[id] = slices.Compact(list)
	}
	return users, nil
}

func previewCleanup(ctx context.Context, pkgs []vdb.Package, g *planvalidate.CleanupGraph, targets []string, cfg *portage.Config, reasons map[string]string) (cleanupPreview, error) {
	p := cleanupPreview{Targets: []string{}, Results: []cleanupItem{}, Protected: []cleanupItem{}}
	roots, err := cleanupRoots(*worldFile, cfg)
	if err != nil {
		return p, err
	}
	elf, err := cleanupELF(ctx, *vdbDir, pkgs, targets)
	if err != nil {
		return p, err
	}
	result, err := g.Select(targets, roots, cfg.SystemSet, elf)
	if err != nil {
		return p, err
	}
	p = describeCleanup(pkgs, result, reasons)
	p.edges = previewEdges(ctx, g, elf)
	return p, nil
}

func describeCleanup(pkgs []vdb.Package, result planvalidate.CleanupResult, reasons map[string]string) cleanupPreview {
	p := cleanupPreview{Targets: []string{}, Results: []cleanupItem{}, Protected: []cleanupItem{}, Before: result.Before, After: result.After}
	byID := map[string]vdb.Package{}
	for _, pkg := range pkgs {
		byID[pkg.CPV()] = pkg
	}
	item := func(id, action, reason string) cleanupItem {
		pkg := byID[id]
		return cleanupItem{id + ":" + pkg.Slot, id, pkg.Slot, pkg.Subslot, pkg.Repository, action, reason}
	}
	for _, id := range result.Remove {
		reason := reasons[id]
		if reason == "" {
			reason = "not required by retained packages"
		}
		p.Targets = append(p.Targets, "="+id)
		p.Results = append(p.Results, item(id, "uninstall", reason))
	}
	for id, why := range result.Kept {
		p.Protected = append(p.Protected, item(id, "keep", why))
	}
	slices.SortFunc(p.Protected, func(a, b cleanupItem) int { return strings.Compare(a.CPV, b.CPV) })
	return p
}

func (p cleanupPreview) removals() ([]resolve.PkgAction, error) {
	actions := make([]resolve.PkgAction, 0, len(p.Results))
	for _, item := range p.Results {
		a, err := atom.Parse(item.CPV)
		if err != nil {
			return nil, err
		}
		actions = append(actions, resolve.PkgAction{Atom: a, Action: "uninstall", Slot: item.Slot,
			Subslot: item.Subslot, Repository: item.Repository, Reason: item.Reason})
	}
	return actions, nil
}

func (p cleanupPreview) print() {
	heading := "Targeted cleanup preview"
	switch p.Scope {
	case "since-last-update":
		heading = "New orphans from the world update at " + p.Update
		fmt.Println("Only packages orphaned by that recorded update are candidates. Current protections still apply.")
	case "installed":
		heading = "System-wide cleanup preview"
		fmt.Println("This includes older orphans. To isolate one change, use arise --pretend depclean --after-deselect CATEGORY/PACKAGE.")
	case "after-deselect":
		heading = "Cleanup after deselecting " + reportText(strings.Join(p.Deselect, ", "))
		fmt.Println("Only the named selections and their dependencies are candidates. Unrelated orphans stay installed.")
	}
	fmt.Printf("%s  |  %d proposed removals  |  %d protected\n", heading, len(p.Results), len(p.Protected))
	for _, id := range p.Keep {
		fmt.Println("  Keep by request ", reportText(id))
	}
	for _, item := range p.Results {
		fmt.Printf("  Remove  %-48s  %s\n", reportText(item.Atom), reportText(item.Reason))
	}
	shown := 0
	for _, item := range p.Protected {
		if *verbose || p.Scope == "targeted" || p.Scope == "" || strings.HasPrefix(item.Reason, "matching ebuild") {
			fmt.Printf("  Keep    %-48s  %s\n", reportText(item.Atom), reportText(item.Reason))
			shown++
		}
	}
	if shown < len(p.Protected) {
		fmt.Println("Use --verbose to see why packages are protected.")
	}
	if p.Scope != "" {
		fmt.Printf("Checked installed records and %d matching cached recipes. Check local scripts and services before removing packages.\n", p.Recipes)
	}
	fmt.Printf("Installed dependency findings before %d, after cleanup %d.\n", p.Before, p.After)
	if *verbose && (p.Scope == "" || p.Scope == "targeted") && len(p.Targets) > 0 {
		fmt.Println("Repeat this preview with exact versions")
		fmt.Printf("  arise --pretend depclean %s\n", strings.Join(p.Targets, " "))
	}
}

func installedCleanupPreview(ctx context.Context, pkgs []vdb.Package, cfg *portage.Config, deselect []string) (cleanupPreview, error) {
	return installedCleanupWithPins(ctx, pkgs, cfg, deselect, nil)
}

// Pins narrow the candidate set before normal installed, recipe, and ELF
// checks. They never become world selections or alter targeted cleanup.
func installedCleanupWithPins(ctx context.Context, pkgs []vdb.Package, cfg *portage.Config, deselect, keep []string) (cleanupPreview, error) {
	direct, inherited, err := selectionRoots(*worldFile, cfg)
	if err != nil {
		return cleanupPreview{}, err
	}
	for i, raw := range deselect {
		if !slices.Contains(direct, raw) || slices.Contains(deselect[:i], raw) {
			return cleanupPreview{}, fmt.Errorf("%q is not an exact world entry or was already deselected. Use the spelling in the world file", raw)
		}
	}
	roots := slices.Concat(direct, inherited)
	ids := make([]string, len(pkgs))
	for i, pkg := range pkgs {
		ids[i] = pkg.CPV()
	}
	elf, err := cleanupELF(ctx, *vdbDir, pkgs, ids)
	if err != nil {
		return cleanupPreview{}, err
	}
	g, err := planvalidate.NewInstalledCleanupGraph(planadapter.InstalledState(pkgs))
	if err != nil {
		return cleanupPreview{}, err
	}
	n, err := guardCleanupRecipes(ctx, g, pkgs)
	if err != nil {
		return cleanupPreview{}, err
	}
	var result planvalidate.CleanupResult
	var reasons map[string]string
	if len(keep) == 0 {
		result, reasons, err = g.InstalledCleanup(roots, cfg.SystemSet, deselect, elf)
	} else {
		if len(deselect) != 0 {
			return cleanupPreview{}, fmt.Errorf("--keep requires a system-wide preview")
		}
		pinned := map[string]bool{}
		for _, raw := range keep {
			pinned[raw] = true
		}
		targets := slices.DeleteFunc(ids, func(id string) bool { return pinned["="+id] })
		slices.Sort(targets)
		if len(targets)+len(keep) != len(pkgs) {
			return cleanupPreview{}, fmt.Errorf("--keep requires distinct, exact installed versions")
		}
		result, err = g.Select(targets, roots, cfg.SystemSet, elf)
		if err == nil {
			for _, raw := range keep {
				result.Kept[strings.TrimPrefix(raw, "=")] = "kept by request"
			}
		}
	}
	if err != nil {
		return cleanupPreview{}, err
	}
	p := describeCleanup(pkgs, result, reasons)
	p.edges = previewEdges(ctx, g, elf)
	p.Keep = keep
	p.Recipes = n
	p.Scope = "installed"
	if len(deselect) != 0 {
		p.Scope, p.Deselect = "after-deselect", deselect
	}
	return p, nil
}

func planDepclean(ctx context.Context, args []string) (cleanupPreview, error) {
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return cleanupPreview{}, err
	}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return cleanupPreview{}, err
	}
	return selectCleanup(ctx, args, pkgs, cfg)
}

func selectCleanup(ctx context.Context, args []string, pkgs []vdb.Package, cfg *portage.Config) (cleanupPreview, error) {

	if len(args) == 0 {
		return installedCleanupPreview(ctx, pkgs, cfg, nil)
	}
	if slices.Contains(args, "--keep") {
		var keep []string
		for len(args) > 0 {
			if len(args) < 2 || args[0] != "--keep" || !strings.HasPrefix(args[1], "=") {
				return cleanupPreview{}, fmt.Errorf("use depclean --keep =category/package-version, repeating --keep for each version without other targets")
			}
			keep = append(keep, args[1])
			args = args[2:]
		}
		return installedCleanupWithPins(ctx, pkgs, cfg, nil, keep)
	}
	if args[0] == "--after-deselect" {
		if len(args) == 1 {
			return cleanupPreview{}, fmt.Errorf("--after-deselect requires at least one world entry")
		}
		return installedCleanupPreview(ctx, pkgs, cfg, args[1:])
	}
	var targets []string
	var update string
	if args[0] == "--since-last-update" {
		if len(args) != 1 {
			return cleanupPreview{}, fmt.Errorf("--since-last-update cannot be combined with other targets")
		}
		snapshot, err := upgradehistory.Load(commandEnv("ROOT", "/"), targetPrefix())
		if err != nil {
			return cleanupPreview{}, err
		}
		if snapshot == nil || snapshot.Cleanup == nil || snapshot.Cleanup.Orphans == nil || snapshot.Cleanup.VDB != *vdbDir || snapshot.Cleanup.World != *worldFile {
			return cleanupPreview{}, fmt.Errorf("no matching orphan list from a completed Arise @world update. Review arise audit cleanup for system-wide candidates")
		}
		update = snapshot.At.Format(time.RFC3339Nano)
		// Never pass an empty list back through argument parsing. It means
		// no candidates here, whereas bare depclean means every orphan.
		wanted := map[string]bool{}
		for _, id := range snapshot.Cleanup.Orphans {
			if _, ok := snapshot.Installed[id]; !ok {
				return cleanupPreview{}, fmt.Errorf("inconsistent orphan history for %q", id)
			}
			wanted[id] = true
		}
		for _, pkg := range pkgs {
			id := pkg.CPV()
			row := snapshot.Installed[id]
			if wanted[id] && row["slot"] == historySlot(pkg.Slot, pkg.Subslot) && row["repository"] == pkg.Repository {
				targets = append(targets, id)
			}
		}
	} else {
		var err error
		targets, err = resolveUninstallTargets(*vdbDir, args)
		if err != nil {
			return cleanupPreview{}, err
		}
	}
	var g *planvalidate.CleanupGraph
	var err error
	installed := planadapter.InstalledState(pkgs)
	if update != "" {
		// A historical list must still protect every current matching
		// provider, just like the system-wide check that produced it.
		g, err = planvalidate.NewInstalledCleanupGraph(installed)
	} else {
		g, err = planvalidate.NewCleanupGraph(installed, targets)
	}
	if err != nil {
		return cleanupPreview{}, err
	}
	n, err := guardCleanupRecipes(ctx, g, pkgs)
	if err != nil {
		return cleanupPreview{}, err
	}
	p, err := previewCleanup(ctx, pkgs, g, targets, cfg, nil)
	p.Recipes = n
	p.Scope = "targeted"
	if update != "" {
		p.Scope, p.Update = "since-last-update", update
	}
	return p, err
}
