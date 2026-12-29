package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/upgradehistory"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
	"github.com/airencracken/gentooling"
)

// Record the final locked inventory and the inputs used by the solver.
// Never infer a complete world update from the last package in a resume.
func recordWorldUpdate(err error, targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult, guard *packageMutationGuard, nodes graph.ResolverNodes, orphans []string) {
	if err != nil || !isWorldBaseline(targets, cfg, result) {
		return
	}
	s, err := upgradeSnapshot(commandContext, cfg.PortageConfig, guard.installed, guard.snapshot.configEntries, nodes, nil)
	if err == nil {
		if orphans != nil {
			s.Cleanup = &upgradehistory.Cleanup{VDB: *vdbDir, World: *worldFile, Orphans: orphans}
		}
		err = upgradehistory.Save(commandEnv("ROOT", "/"), targetPrefix(), s)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "arise: warning: could not save world update history: %s\n", reportText(err.Error()))
	}
}

func isWorldBaseline(targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) bool {
	return cfg.Update && !cfg.Resume && !cfg.BuildPkgOnly && !cfg.OnlyDeps && !cfg.NoDeps &&
		len(cfg.Exclude) == 0 && !cfg.Pretend && !cfg.FetchOnly && len(targets) == 1 && targets[0] == "@world" &&
		result.Verified && result.DeferredUpdates == nil && len(result.Conflicts) == 0 && len(result.Install) > 0
}

func depDigest(fields ...string) string {
	hash := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return hex.EncodeToString(hash[:])
}

func historySlot(slot, sub string) string {
	if sub != "" {
		return slot + "/" + sub
	}
	return slot
}

func upgradeSnapshot(ctx context.Context, cfg *portage.Config, installed []planvalidate.Package, config map[string]string, nodes graph.ResolverNodes, scope map[string]bool) (upgradehistory.Snapshot, error) {
	s := upgradehistory.Snapshot{At: time.Now().UTC(), Version: 1, Policy: upgradehistory.Rows{}, Config: upgradehistory.Rows{}, World: upgradehistory.Rows{}, Installed: upgradehistory.Rows{}, Recipes: upgradehistory.Rows{}, News: upgradehistory.Rows{}}
	if cfg == nil || len(installed) == 0 || config == nil {
		return s, fmt.Errorf("missing installed state or Portage policy")
	}
	worldSet, err := world.LoadWorld(*worldFile)
	if err != nil {
		return s, err
	}
	for _, entry := range worldSet.Atoms {
		s.World[entry] = upgradehistory.Fields{}
	}
	for path, digest := range config {
		s.Config[path] = upgradehistory.Fields{"fingerprint": digest}
	}
	s.Policy["profile"] = upgradehistory.Fields{"path": cfg.ProfilePath}
	s.Policy["ACCEPT_KEYWORDS"] = upgradehistory.Fields{"keywords": strings.Join(cfg.ACCEPT_KEYWORDS, " ")}
	s.SetGlobalUse(cfg.USE)
	newsContext := gentooling.NewsContext{Architecture: cfg.MakeConf["ARCH"], Profile: cfg.ProfilePath}
	if _, profile, ok := strings.Cut(filepath.ToSlash(cfg.ProfilePath), "/profiles/"); ok {
		newsContext.Profile = profile
	}
	for _, p := range installed {
		cat, name, version, err := atom.SplitCPV(p.CPV)
		if err != nil {
			return s, err
		}
		newsContext.InstalledPackages = append(newsContext.InstalledPackages, gentooling.PackageID{Category: cat, Name: name, Version: version, Slot: p.Slot, Subslot: p.Subslot, Repository: p.Repository})
		d := p.Dependencies
		s.Installed[p.CPV] = upgradehistory.Fields{
			"repository": p.Repository, "slot": historySlot(p.Slot, p.Subslot),
			"USE":          strings.Join(slices.Sorted(maps.Keys(p.Use)), " "),
			"dependencies": depDigest(d["BDEPEND"], d["DEPEND"], d["RDEPEND"], d["IDEPEND"], d["PDEPEND"], p.RequiredUse),
		}
	}
	if scope == nil {
		scope, err = s.PackageNames()
		if err != nil {
			return s, err
		}
	}
	if err := captureRecipes(ctx, &s, cfg, nodes, scope); err != nil {
		return s, err
	}
	items, err := gentooling.ReadNewsState(ctx, gentooling.NewsPaths{RepositoryName: "gentoo", NewsDirectory: filepath.Join(*repoPath, "metadata/news"), StateDirectory: commandStatePath("/var/lib/gentoo/news")}, newsContext)
	if err != nil {
		return s, err
	}
	for _, item := range items.Relevant {
		s.News[item.ID] = upgradehistory.Fields{"title": item.Title, "revision": strconv.Itoa(item.Revision)}
	}
	return s, nil
}

func captureRecipes(ctx context.Context, s *upgradehistory.Snapshot, cfg *portage.Config, nodes graph.ResolverNodes, scope map[string]bool) error {
	for cp := range scope {
		if err := ctx.Err(); err != nil {
			return err
		}
		node := nodes[cp]
		if node == nil {
			continue
		}
		for _, m := range node.AvailableVersions {
			cpv, slot, repo := m.CPV(), historySlot(m.SLOT, m.Subslot), m.Repository
			key := cpv + "::" + repo
			if _, duplicate := s.Recipes[key]; duplicate {
				return fmt.Errorf("ambiguous recipe %q", key)
			}
			mask := cfg.PackageMaskStatus(cpv, slot, repo)
			s.Recipes[key] = upgradehistory.Fields{
				"slot": slot, "IUSE": m.IUSE, "REQUIRED_USE": m.REQUIRED_USE, "KEYWORDS": m.KEYWORDS,
				"masked":                  strconv.FormatBool(mask.Masked),
				"package.use":             strings.Join(cfg.PackageUseFor(cpv, slot, repo), " "),
				"package.accept_keywords": strings.Join(cfg.PackageAcceptKeywordsFor(cpv, slot, repo, cfg.MakeConf["ARCH"]), " "),
				"dependencies":            depDigest(m.BDEPEND, m.DEPEND, m.RDEPEND, m.IDEPEND, m.PDEPEND),
			}
		}
	}
	return nil
}

func historyChanges(ctx context.Context) (upgradehistory.Report, error) {
	old, err := upgradehistory.Load(commandEnv("ROOT", "/"), targetPrefix())
	if err != nil || old == nil {
		return upgradehistory.EmptyReport(), err
	}
	scope, err := old.PackageNames()
	if err != nil {
		return upgradehistory.Report{}, err
	}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return upgradehistory.Report{}, err
	}
	digests := map[string]string{}
	if err := hashStatePathEntries(io.Discard, "portage-config", *portageConfigRoot, digests); err != nil {
		return upgradehistory.Report{}, err
	}
	packages, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err != nil {
		return upgradehistory.Report{}, err
	}
	if len(issues) > 0 || len(packages) == 0 {
		return upgradehistory.Report{}, fmt.Errorf("incomplete installed database, check arise doctor vdb before comparing packages")
	}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return upgradehistory.Report{}, fmt.Errorf("open current index: %w", err)
	}
	nodes, err := graph.LoadInstallSnapshot(db, packages)
	closeErr := db.Close()
	if err != nil {
		return upgradehistory.Report{}, err
	}
	if closeErr != nil {
		return upgradehistory.Report{}, closeErr
	}
	current, err := upgradeSnapshot(ctx, cfg, planadapter.InstalledState(packages), digests, nodes, scope)
	if err != nil {
		return upgradehistory.Report{}, err
	}
	report := upgradehistory.Compare(*old, current)
	err = addMoveChecks(&report, nodes, cfg)
	return report, err
}

// Require a newly vanished recipe and a destination in the same repository.
// A similarly named package in an overlay is not evidence of a move.
func addMoveChecks(report *upgradehistory.Report, nodes graph.ResolverNodes, cfg *portage.Config) error {
	removed := map[string]map[string]bool{}
	for _, change := range report.Changes {
		if change.Area != "recipe" || change.Kind != "removed" {
			continue
		}
		cpv, repo, _ := strings.Cut(change.Subject, "::")
		cat, pn, _, err := atom.SplitCPV(cpv)
		if err != nil {
			return err
		}
		if removed[repo] == nil {
			removed[repo] = map[string]bool{}
		}
		removed[repo][cat+"/"+pn] = true
	}
	if len(removed) == 0 {
		return nil
	}
	repos, err := maintainMoveInstRepositories(*repoPath, *portageConfigRoot)
	if err != nil {
		return err
	}
	for _, repo := range repos {
		if len(removed[repo.Name]) == 0 {
			continue
		}
		rules, err := portage.ReadRepositoryUpdates(repo.Root)
		if err != nil {
			return err
		}
		for _, cp := range slices.Sorted(maps.Keys(removed[repo.Name])) {
			dest := portage.MovedPackage(cp, rules)
			if dest == cp || hasRecipe(nodes[cp], repo.Name) || !hasRecipe(nodes[dest], repo.Name) {
				continue
			}
			change := upgradehistory.Change{Area: "move", Subject: cp, Kind: "review", After: dest}
			if _, ok := cfg.PackageUse[cp]; ok {
				change.Field = "package.use"
			}
			if _, ok := cfg.PackageAcceptKeywords[cp]; ok {
				change.Field = strings.TrimSpace(change.Field + " package.accept_keywords")
			}
			report.Changes = append(report.Changes, change)
			if nodes[cp] != nil && len(nodes[cp].InstalledVersions) > 0 {
				report.Next = "arise maintain moveinst --check"
			}
		}
	}
	return nil
}

func hasRecipe(node *graph.PkgNode, repo string) bool {
	if node == nil {
		return false
	}
	for _, m := range node.AvailableVersions {
		if m.Repository == repo {
			return true
		}
	}
	return false
}

func runHistoryChanges(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("history changes", flag.ContinueOnError)
	flags.SetOutput(stderr)
	machine := flags.Bool("json", *jsonOutput, "emit arise.changes.v1 JSON")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: arise history changes [--json]")
		return 2
	}
	r, err := historyChanges(ctx)
	if err == nil {
		if *machine {
			err = json.NewEncoder(stdout).Encode(r)
		} else {
			_, err = io.WriteString(stdout, historyChangesText(r, *verbose))
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "history changes:", reportText(err.Error()))
		return 1
	}
	return 0
}

func historyChangesText(r upgradehistory.Report, detail bool) string {
	if r.Baseline == nil {
		return "No recorded world update yet. A successful Arise -u @world run with package changes saves a comparison point.\n"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Since the world update on %s  |  %s\n", r.Baseline.Local().Format("2006-01-02 15:04 MST"), reportCount(len(r.Changes), "change"))
	if len(r.Changes) == 0 {
		return out.String() + "No differences found in the tracked inputs and installed packages.\n"
	}
	labels := map[string]string{"policy": "Profile and USE settings", "config": "Portage configuration", "world": "World selections", "installed": "Installed packages", "recipe": "Indexed ebuilds", "news": "Applicable Gentoo news", "move": "Package moves"}
	shown := map[string]int{}
	hidden := 0
	for _, change := range r.Changes {
		if !detail && shown[change.Area] >= 5 {
			hidden++
			continue
		}
		if shown[change.Area] == 0 {
			fmt.Fprintf(&out, "\n%s\n", labels[change.Area])
		}
		shown[change.Area]++
		if change.Area == "move" {
			fmt.Fprintf(&out, "  Moved  %s → %s", reportText(change.Subject), reportText(change.After))
			if change.Field != "" {
				fmt.Fprintf(&out, "  (review the old name in %s)", change.Field)
			}
			out.WriteByte('\n')
			continue
		}
		fmt.Fprintf(&out, "  %-8s %s", reportText(change.Kind), reportText(change.Subject))
		if change.Field != "" && change.Area != "config" {
			fmt.Fprintf(&out, "  %s", reportText(change.Field))
		}
		if change.Kind == "added" && change.Area == "news" {
			fmt.Fprintf(&out, "  %q", change.After)
		} else if change.Before != "" || change.After != "" {
			fmt.Fprintf(&out, "  %q → %q", change.Before, change.After)
		}
		out.WriteByte('\n')
	}
	if hidden > 0 {
		fmt.Fprintf(&out, "Use arise --verbose history changes for %d more.\n", hidden)
	}
	fmt.Fprintf(&out, "\nNext check  %s\n", r.Next)
	return out.String()
}
