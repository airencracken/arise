package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/news"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
	"github.com/airencracken/gentooling"
)

type newsPlan struct {
	Schema  string          `json:"schema"`
	Root    string          `json:"root"`
	Profile string          `json:"profile"`
	Arch    string          `json:"architecture"`
	Since   string          `json:"since,omitempty"`
	Item    string          `json:"item,omitempty"`
	Items   []news.Guidance `json:"items"`
	Checks  int             `json:"package_checks"`
	Blocked int             `json:"blocked"`
	Digest  string          `json:"plan_sha256"`
}

func newsSince(value string, now time.Time) (string, error) {
	if value == "" {
		return "", nil
	}
	if strings.HasSuffix(value, "y") {
		years, err := strconv.Atoi(strings.TrimSuffix(value, "y"))
		if err != nil || years < 1 || years > 100 {
			return "", errors.New("invalid number of years")
		}
		return now.AddDate(-years, 0, 0).Format("2006-01-02"), nil
	}
	date, err := historyDate(value, now, now.Location(), false)
	if err != nil {
		return "", err
	}
	return date.Format("2006-01-02"), nil
}

func runNewsPlan(ctx context.Context, args []string, out, diag io.Writer, now time.Time) int {
	f := flag.NewFlagSet("news plan", flag.ContinueOnError)
	f.SetOutput(diag)
	since := f.String("since", "", "include applicable read items since a date or duration such as 1y")
	id := f.String("item", "", "review one applicable news ID, even if read")
	export := f.String("export", "", "create a private review script without overwriting a file")
	machine := f.Bool("json", *jsonOutput, "emit versioned JSON")
	check := f.String("check-sha256", "", "require a matching news and package state")
	step := f.Int("step", 0, "show one numbered step of a checked plan")
	f.Usage = func() {
		fmt.Fprintln(diag, "Usage: arise news plan [--since DATE|--item ID] [--export FILE] [--json]")
		fmt.Fprintln(diag, "Review applicable unread items. Package previews are independent. No news is marked read.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	date, err := newsSince(*since, now)
	if err != nil || f.NArg() != 0 || date != "" && *id != "" || *export != "" && (*pretend || *check != "") || *step < 0 || *step > 0 && (*check == "" || *machine) {
		f.Usage()
		return 2
	}
	p, err := buildNewsPlan(ctx, date, *id)
	return finishNewsPlan(p, err, out, diag, *check, *export, *step, *machine)
}

func finishNewsPlan(p newsPlan, err error, out, diag io.Writer, check, export string, step int, machine bool) int {
	if err == nil && check != "" && check != p.Digest {
		err = errors.New("news, policy, package state, or resolution changed. Regenerate and review the plan")
	}
	if err == nil && export != "" {
		err = p.export(export)
	}
	if err != nil {
		fmt.Fprintln(diag, "news plan:", err)
		return 1
	}
	if machine {
		err = json.NewEncoder(out).Encode(p)
	} else {
		err = p.print(out, step)
	}
	if err != nil {
		fmt.Fprintln(diag, "news plan:", err)
		return 1
	}
	if export != "" && !machine {
		fmt.Fprintf(out, "Saved a preview-only review script in %q. Inspect it before running it with sh.\n", export)
	}
	return 0
}

func newsContext(cfg *portage.Config, pkgs []vdb.Package) gentooling.NewsContext {
	n := gentooling.NewsContext{Architecture: cfg.MakeConf["ARCH"], Profile: cfg.ProfilePath}
	if _, profile, ok := strings.Cut(filepath.ToSlash(cfg.ProfilePath), "/profiles/"); ok {
		n.Profile = profile
	}
	for _, p := range pkgs {
		n.InstalledPackages = append(n.InstalledPackages, gentooling.PackageID{Category: p.Category, Name: p.Package, Version: p.Version, Slot: p.Slot, Subslot: p.Subslot, Repository: p.Repository})
	}
	return n
}

func newsPaths() (gentooling.NewsPaths, error) {
	name, err := os.ReadFile(filepath.Join(*repoPath, "profiles/repo_name"))
	if err != nil {
		return gentooling.NewsPaths{}, err
	}
	repo := strings.TrimSpace(string(name))
	if !atom.ValidRepositoryName(repo) {
		return gentooling.NewsPaths{}, errors.New("invalid repository name for news")
	}
	return gentooling.NewsPaths{RepositoryName: repo, NewsDirectory: filepath.Join(*repoPath, "metadata/news"), StateDirectory: commandStatePath("/var/lib/gentoo/news")}, nil
}

func buildNewsPlan(ctx context.Context, since, id string) (newsPlan, error) {
	p := newsPlan{Schema: "arise.news-plan.v1", Since: since, Item: id, Root: commandEnv("ROOT", "/")}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return p, err
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return p, err
	}
	n := newsContext(cfg, pkgs)
	p.Profile, p.Arch = n.Profile, n.Architecture
	paths, err := newsPaths()
	if err != nil {
		return p, err
	}
	state, err := gentooling.ReadNewsState(ctx, paths, n)
	if err != nil {
		return p, err
	}
	p.Items, err = news.Select(state, since, id)
	if err != nil {
		return p, err
	}
	var actions []resolve.PkgAction
	if p.needsPreview() {
		actions, err = p.preview(ctx, cfg, pkgs)
		if err != nil {
			return p, err
		}
	}
	p.Digest, err = p.fingerprint(actions)
	return p, err
}

func (p newsPlan) fingerprint(actions []resolve.PkgAction) (string, error) {
	stateHash, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, actions)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal([]any{p, stateHash, *repoPath, *dbPath, *worldFile, *vdbDir, *portageConfigRoot, commandEnv("EPREFIX", "")})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (p newsPlan) needsPreview() bool {
	for _, item := range p.Items {
		for _, step := range item.Steps {
			if step.Kind != "review" {
				return true
			}
		}
	}
	return false
}

func installedRecipeSnapshot(pkgs []vdb.Package) (graph.ResolverNodes, error) {
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return nil, fmt.Errorf("open the package index (run arise index): %w", err)
	}
	defer db.Close()
	return graph.LoadInstallSnapshot(db, pkgs)
}

// Previews are independent. A manual migration can change package policy
// between commands, so never assume the result of an earlier instruction.
func (p *newsPlan) preview(ctx context.Context, cfg *portage.Config, pkgs []vdb.Package) ([]resolve.PkgAction, error) {
	var nodes graph.ResolverNodes
	var indexErr error
	base := resolve.DefaultResolveConfig()
	base.PortageConfig = cfg
	base.SystemSet = &resolve.WorldSet{Entries: cfg.SystemSet}
	base.Pretend, base.CompleteGraph = true, true
	base.Backtrack = *backtrackVal
	var all []resolve.PkgAction
	type outcome struct {
		steps []string
		issue string
	}
	cache := map[string]outcome{}
	for _, item := range p.Items {
		for i := range item.Steps {
			s := &item.Steps[i]
			if s.Kind == "review" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			key := previewCommand(*s)
			v, found := cache[key]
			if !found {
				var actions []resolve.PkgAction
				var err error
				if len(cache) >= 32 {
					err = errors.New("preview limit reached. Select a single article with --item")
				} else if s.Kind == "depclean" {
					var cleanup cleanupPreview
					cleanup, err = installedCleanupPreview(ctx, pkgs, cfg, nil)
					if err == nil {
						actions, err = cleanup.removals()
					}
				} else {
					if nodes == nil && indexErr == nil {
						nodes, indexErr = installedRecipeSnapshot(pkgs)
					}
					if err = indexErr; err == nil {
						actions, err = previewNewsOperation(ctx, base, nodes, *s)
					}
				}
				if err != nil {
					v.issue = previewBlocker(err)
				} else {
					for _, a := range actions {
						v.steps = append(v.steps, a.Action+" "+a.Atom.CPV()+"::"+a.Repository)
					}
					all = append(all, actions...)
				}
				cache[key] = v
			}
			s.Actions, s.Issue = v.steps, v.issue
			p.Checks++
			if s.Issue != "" {
				p.Blocked++
			}
		}
	}
	return all, ctx.Err()
}

func previewNewsOperation(ctx context.Context, cfg resolve.ResolveConfig, nodes graph.ResolverNodes, s news.Step) ([]resolve.PkgAction, error) {
	g := nodes.ToResolveGraph()
	if slices.Contains(s.Targets, "@world") {
		set, err := world.LoadWorld(*worldFile)
		if err != nil {
			return nil, err
		}
		cfg.WorldSet = &resolve.WorldSet{Entries: set.Atoms}
	}
	cfg = newsInstallConfig(cfg, s.Flags)
	result, _, err := checkedStage(ctx, g, s.Targets, cfg)
	if err != nil {
		return nil, err
	}
	return result.Install, nil
}

func newsInstallConfig(cfg resolve.ResolveConfig, flags []string) resolve.ResolveConfig {
	cfg.Update = slices.Contains(flags, "--update")
	cfg.Deep = slices.Contains(flags, "--deep")
	cfg.NewUse = slices.Contains(flags, "--newuse")
	cfg.ChangedUse = slices.Contains(flags, "--changed-use")
	cfg.NoReplace = slices.Contains(flags, "--noreplace")
	cfg.Oneshot = slices.Contains(flags, "--oneshot")
	cfg.ExplicitReinstall = !cfg.Update
	return cfg
}
