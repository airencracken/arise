package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/githistory"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

type gitStep struct {
	Target string              `json:"target"`
	Inputs githistory.Evidence `json:"inputs"`
}

type gitPreview struct {
	Schema        string            `json:"schema"`
	Target        string            `json:"target"`
	Installed     string            `json:"installed,omitempty"`
	Profile       string            `json:"active_profile,omitempty"`
	Status        string            `json:"status"`
	Search        githistory.Search `json:"search"`
	Timeout       string            `json:"timeout"`
	StageLimit    int               `json:"stage_limit"`
	Attempts      int               `json:"attempts"`
	DirectProblem string            `json:"direct_problem,omitempty"`
	Rejected      []string          `json:"rejected,omitempty"`
	Steps         []gitStep         `json:"stages"`
	Review        string            `json:"review"`
}

const gitReview = "Dependency preview only. Current policy applies to every stage. Review commit provenance, security advisories, build scripts, and profile compatibility on a disposable clone. Recheck each stage before installing."

func runGitRescue(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	f := flag.NewFlagSet("rescue history", flag.ContinueOnError)
	f.SetOutput(stderr)
	fetch := f.Bool("fetch", false, "extend shallow history from origin or --repo-url in temporary storage")
	count := f.Int("commits", 512, "maximum local first-parent commits including HEAD (1 to 10000)")
	timeout := f.Duration("timeout", 15*time.Second, "search time limit (at most 5m)")
	f.Usage = func() {
		fmt.Fprintln(stderr, "Usage: arise rescue history [--fetch] [--effort LEVEL] [--commits N] [--timeout DURATION] =category/package-version[::repo]")
		fmt.Fprintln(stderr, "Preview staged upgrades offline by default. No checkout, ebuild execution, or package changes.")
		fmt.Fprintln(stderr, "With --fetch, trust only an HTTPS origin or local mirror. Set --repo-url before rescue to override origin.")
		fmt.Fprintln(stderr, "Use quick for a direct check, normal for two stages, deep for three, or exhaustive for five. Auto tries normal, then deep.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if f.NArg() != 1 || *count < 1 || *count > 10000 || *timeout <= 0 || *timeout > 5*time.Minute || *savePlan != "" || *approvePlan != "" || *approvePlanSHA256 != "" {
		f.Usage()
		return 2
	}
	target, err := atom.ParsePackageAtom(f.Arg(0))
	if err != nil || target.Op != atom.OpEq || target.Version == nil || target.Slot != "" || target.SlotOp != "" || len(target.UseFlags) > 0 || target.String() != f.Arg(0) {
		f.Usage()
		return 2
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	var source *githistory.FetchOptions
	if *fetch {
		source = &githistory.FetchOptions{URL: *repoURL}
	} else if *repoURL != "" {
		fmt.Fprintln(stderr, "rescue history requires --fetch to use --repo-url")
		return 2
	}
	report, err := previewGitUpgrade(ctx, target, *count, *timeout, source)
	if err != nil {
		report.Steps = []gitStep{}
		report.Status = "error"
		report.Search.Stop = "error"
		if errors.Is(err, context.DeadlineExceeded) {
			report.Search.Stop = "time-limit"
		}
		report.Rejected = append([]string{err.Error()}, report.Rejected...)
	}
	if *jsonOutput {
		if err := json.NewEncoder(stdout).Encode(report); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else if _, err := io.WriteString(stdout, report.text()); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(report.Steps) == 0 {
		return 1
	}
	return 0
}

func (p *gitPreview) reject(reason string) {
	if len(p.Rejected) < 8 && !slices.Contains(p.Rejected, reason) {
		p.Rejected = append(p.Rejected, reason)
	}
}

// The ordinary resolver may append shell commands to relax package policy.
// Reviewing recipes or news should leave package policy decisions separate.
func previewBlocker(err error) string {
	message, _, _ := strings.Cut(err.Error(), "\nTo apply ")
	message = strings.TrimPrefix(message, "resolve: dependency resolution failed: ")
	return strings.ReplaceAll(message, "\nbest matching candidate: ", ". Best matching candidate is ")
}

func (p gitPreview) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Git upgrade preview  |  %s  |  %s examined (limit %d)\n", reportText(p.Target), reportCount(p.Search.Visited, "commit"), p.Search.Limit)
	if f := p.Search.Fetch; f != nil && f.Source != "" {
		fmt.Fprintf(&b, "History source  %s  |  pinned at %s  |  %d bytes received\n", reportText(f.Source), f.Anchor, f.Bytes)
	}
	if p.Profile != "" {
		fmt.Fprintf(&b, "Current profile  %s\n", reportText(p.Profile))
	}
	if p.DirectProblem != "" {
		fmt.Fprintf(&b, "Direct upgrade blocked  %s\n", reportText(p.DirectProblem))
	}
	if len(p.Steps) == 0 {
		fmt.Fprintln(&b, "No complete upgrade path verified.")
		if p.Search.Stop == "shallow" {
			if p.Search.Fetch == nil {
				fmt.Fprintf(&b, "Reached the shallow boundary. If you trust origin, try arise rescue history --fetch %s\n", reportText(p.Target))
			} else {
				b.WriteString("The mirror is also shallow. Try --repo-url with a deeper mirror.\n")
			}
		}
		if p.Search.Stop == "commit-limit" {
			b.WriteString("Increase --commits to search farther back.\n")
		}
		switch p.Search.Stop {
		case "direct-only", "candidate-limit", "attempt-limit":
			b.WriteString("Try a higher --effort level to check more upgrade paths.\n")
		case "time-limit":
			b.WriteString("Increase --timeout to allow more time for verification.\n")
		case "root":
			b.WriteString("Reached the first commit. Only upgrades of this package in its current slot and repository were considered.\n")
		}
	}
	if len(p.Steps) == 0 || *verbose {
		for _, reason := range p.Rejected {
			fmt.Fprintf(&b, "  %s\n", reportText(reason))
		}
	}
	if len(p.Steps) > 0 {
		fmt.Fprintf(&b, "Starting from %s. Dependency and local distfile checks passed.\n", reportText(p.Installed))
	}
	for i, step := range p.Steps {
		in := step.Inputs
		kind := "historical"
		if in.Commit == p.Search.Head {
			kind = "HEAD"
		}
		fmt.Fprintf(&b, "\n%d. %s  (%s)\n   Commit  %s\n   Package tree  %s\n   Profiles tree  %s\n", i+1, step.Target, kind, in.Commit, in.PackageTree, in.ProfilesTree)
		if in.EclassTree != "" {
			fmt.Fprintf(&b, "   Eclass tree  %s\n", in.EclassTree)
		}
		fmt.Fprintf(&b, "   Ebuild SHA256  %s\n", in.Ebuild)
		if in.Cache != "" {
			fmt.Fprintf(&b, "   Metadata cache SHA256  %s\n", in.Cache)
		}
		if in.Manifest != "" {
			fmt.Fprintf(&b, "   Manifest SHA256  %s\n", in.Manifest)
		}
		for _, name := range in.Distfiles {
			fmt.Fprintf(&b, "   Verified local file  %s\n", reportText(name))
		}
	}
	fmt.Fprintf(&b, "\n%s\n", p.Review)
	return b.String()
}

// Each trial changes only the target package. Keep just its projected node
// for the next round instead of retaining a full inventory per branch.
type gitBranch struct {
	steps   []gitStep
	node    *graph.PkgNode
	version *atom.Version
}

type gitPlanner struct {
	ctx        context.Context
	cfg        resolve.ResolveConfig
	target     *atom.Atom
	active     *os.Root
	nodes      graph.ResolverNodes
	old        *atom.Version
	goal       *githistory.Recipe
	budget     effortBudget
	report     *gitPreview
	candidates []*githistory.Recipe
	queue      []gitBranch
	seen       map[string]bool
}

func previewGitUpgrade(ctx context.Context, target *atom.Atom, count int, timeout time.Duration, source *githistory.FetchOptions) (gitPreview, error) {
	budget := effortFor(ctx).budget
	p := gitPreview{Schema: "arise.rescue-history.v1", Target: target.String(), Search: githistory.Search{Limit: count, Stop: "error"}, Timeout: timeout.String(), StageLimit: budget.stages, Status: "no-path", Steps: []gitStep{}, Review: gitReview}
	if err := checkRescueQueues(commandEnv("ROOT", "/")); err != nil {
		return p, err
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return p, err
	}
	cfg := defaultRepairConfig()
	cfg.Pretend, cfg.CompleteGraph, cfg.Oneshot, cfg.ExplicitReinstall = true, true, true, true
	cfg.PortageConfig, err = portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return p, err
	}
	p.Profile = cfg.PortageConfig.ProfilePath
	cfg.SystemSet = &resolve.WorldSet{Entries: cfg.PortageConfig.SystemSet}
	active, err := os.OpenRoot(*repoPath)
	if err != nil {
		return p, err
	}
	defer active.Close()
	s := gitPlanner{ctx: ctx, cfg: cfg, active: active, target: target, nodes: installedGitNodes(pkgs), budget: budget, report: &p, seen: map[string]bool{}}
	if s.nodes[target.CP()] == nil {
		return p, errors.New("target is not installed")
	}
	err = p.Search.Walk(ctx, *repoPath, source, s.visit)
	if err != nil {
		return p, err
	}
	if len(p.Steps) == 0 && p.Search.Stop == "found" {
		p.Search.Stop = "candidate-limit"
		if budget.stages == 1 {
			p.Search.Stop = "direct-only"
		}
	}
	if len(p.Steps) == 0 && len(s.candidates) >= 2 {
		s.escalate()
	}
	if len(p.Steps) == 0 && s.budget.stages > 2 {
		s.longerPaths()
		if p.Attempts >= s.budget.attempts {
			p.Search.Stop = "attempt-limit"
		}
	}
	if len(p.Steps) > 0 {
		p.Status = "staged"
		if len(p.Steps) == 1 {
			p.Status = "direct"
		}
		p.Search.Stop = "found"
	}
	return p, ctx.Err()
}

// Each solve exposes just one source recipe and the full installed inventory.
// No unrelated packages can slip into an intermediate stage from today's index.
func installedGitNodes(pkgs []vdb.Package) graph.ResolverNodes {
	nodes := graph.ResolverNodes{}
	for _, pkg := range pkgs {
		cp := pkg.CP()
		if nodes[cp] == nil {
			nodes[cp] = &graph.PkgNode{}
		}
		pkg.Contents = ""
		nodes[cp].InstalledVersions = append(nodes[cp].InstalledVersions, pkg)
	}
	return nodes
}

func (s *gitPlanner) start(rev githistory.Revision) (bool, error) {
	goal, err := rev.Recipe(s.ctx, s.target.CPV(), s.active)
	if err != nil {
		return false, fmt.Errorf("HEAD target: %w", err)
	}
	s.goal = goal
	if s.target.Repo != "" && s.target.Repo != goal.Record.Repository {
		return false, errors.New("requested repository does not match HEAD")
	}
	for _, pkg := range s.nodes[s.target.CP()].InstalledVersions {
		if pkg.Slot != goal.Record.SLOT {
			continue
		}
		if pkg.Repository != goal.Record.Repository || s.old != nil {
			return false, errors.New("installed repository or slot is ambiguous")
		}
		s.old, err = atom.ParseVersion(pkg.Version)
		if err != nil {
			return false, err
		}
		s.report.Installed = pkg.CPV()
	}
	if s.old == nil || s.target.Version.Compare(s.old) <= 0 {
		return false, errors.New("expected a newer version in the installed slot")
	}
	step, _, err := s.trial(s.nodes, goal)
	if err == nil {
		s.report.Steps = []gitStep{step}
		return true, nil
	}
	s.report.DirectProblem = previewBlocker(err)
	return s.budget.stages < 2, nil
}

func (s *gitPlanner) visit(rev githistory.Revision) (bool, error) {
	var active *os.Root
	if s.goal == nil {
		if stop, err := s.start(rev); err != nil || stop {
			return stop, err
		}
		active = s.active
	}
	snapshot, err := rev.SnapshotKey(s.target)
	if err != nil || s.seen[snapshot] {
		return false, err
	}
	s.seen[snapshot] = true
	versions, err := rev.Versions(s.target)
	if err != nil {
		return false, err
	}
	for _, v := range versions {
		if err := s.ctx.Err(); err != nil {
			return false, err
		}
		if v.Compare(s.old) <= 0 || v.Compare(s.target.Version) >= 0 {
			continue
		}
		cpv := s.target.CP() + "-" + v.Raw
		mid, err := rev.Recipe(s.ctx, cpv, active)
		if err != nil {
			s.report.reject(fmt.Sprintf("%s at %.12s: %v", cpv, rev.Commit, err))
			continue
		}
		if mid.Record.Repository != s.goal.Record.Repository || mid.Record.SLOT != s.goal.Record.SLOT {
			continue
		}
		pin := mid.Evidence
		key := strings.Join([]string{cpv, pin.Ebuild, pin.Cache, pin.Manifest}, "/")
		if s.seen[key] {
			continue
		}
		s.seen[key] = true
		if len(s.candidates) >= s.budget.intermediate {
			s.escalate()
		}
		if len(s.candidates) >= s.budget.intermediate {
			return true, nil
		}
		s.candidates = append(s.candidates, mid)
		if s.path(s.nodes, nil, mid) {
			return true, nil
		}
	}
	return false, nil
}

func (s *gitPlanner) escalate() {
	if s.budget == normalSearch && effortFor(s.ctx).adaptive {
		s.budget = deepSearch
		s.report.StageLimit = deepSearch.stages
	}
}

func (s *gitPlanner) trial(nodes graph.ResolverNodes, recipe *githistory.Recipe) (gitStep, *independentPlanAudit, error) {
	if s.report.Attempts >= s.budget.attempts {
		return gitStep{}, nil, errors.New("search attempt limit reached")
	}
	s.report.Attempts++
	cp := recipe.Record.Key()
	one := maps.Clone(nodes)
	copy := *nodes[cp]
	copy.AvailableVersions = []*metadata.PackageMetadata{recipe.Record}
	one[cp] = &copy
	target := "=" + recipe.Record.CPV() + "::" + recipe.Record.Repository
	result, audit, err := checkedStage(s.ctx, one.ToResolveGraph(), []string{target}, s.cfg)
	if err != nil {
		return gitStep{}, nil, err
	}
	if len(result.Install) != 1 || result.Install[0].Atom.CPV() != recipe.Record.CPV() || result.Install[0].Repository != recipe.Record.Repository {
		return gitStep{}, nil, errors.New("stage would change additional packages or miss the exact target")
	}
	pins, err := recipe.CheckFiles(s.ctx, *distfilesDir, result.Install[0].UseFlags)
	return gitStep{Target: target, Inputs: pins}, audit, err
}

func (s *gitPlanner) path(nodes graph.ResolverNodes, prefix []gitStep, mid *githistory.Recipe) bool {
	step, audit, err := s.trial(nodes, mid)
	if err != nil {
		s.report.reject(mid.Record.CPV() + ": " + previewBlocker(err))
		return false
	}
	next, err := projectRepair(nodes, audit)
	if err != nil {
		s.report.reject(err.Error())
		return false
	}
	last, _, err := s.trial(next, s.goal)
	if err == nil {
		s.report.Steps = append(slices.Clone(prefix), step, last)
		return true
	}
	s.report.reject("Return from " + mid.Record.CPV() + " to HEAD failed: " + previewBlocker(err))
	// Auto can still escalate after the first pass over history.
	if len(prefix)+2 < s.budget.stages || (len(prefix) == 0 && effortFor(s.ctx).adaptive) {
		v, _ := atom.ParseVersion(mid.Record.Version)
		s.queue = append(s.queue, gitBranch{append(slices.Clone(prefix), step), next[s.target.CP()], v})
	}
	return false
}

// Breadth-first order minimizes installations among the candidates examined
// within budget. Preserve Git order as the tiebreaker for equal-length paths.
func (s *gitPlanner) longerPaths() {
	nodes := maps.Clone(s.nodes)
	for len(s.queue) != 0 {
		branch := s.queue[0]
		s.queue = s.queue[1:]
		nodes[s.target.CP()] = branch.node
		for _, mid := range s.candidates {
			if s.ctx.Err() != nil || s.report.Attempts >= s.budget.attempts {
				return
			}
			v, _ := atom.ParseVersion(mid.Record.Version)
			if v.Compare(branch.version) > 0 && s.path(nodes, branch.steps, mid) {
				return
			}
		}
	}
}
