package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

type solveOptions struct {
	Avoid         []string `json:"avoid,omitempty"`
	KeepUse       []string `json:"keep_use,omitempty"`
	Fast          bool     `json:"minimize_build_time,omitempty"`
	existingSlots bool
	NoRemovals    bool     `json:"no_removals"`
	Keep          []string `json:"keep,omitempty"`
	NoDowngrades  bool     `json:"no_downgrades"`
	Minimize      bool     `json:"minimize_rebuilds"`
	Binary        bool     `json:"prefer_binary"`
}

type solution struct {
	Forecast      *buildForecast `json:"forecast,omitempty"`
	Holds         []string       `json:"hold_versions,omitempty"`
	ExistingSlots bool           `json:"existing_slots_only,omitempty"`
	Strategy      string         `json:"strategy"`
	Removals      int            `json:"removals"`
	Builds        int            `json:"source_builds"`
	Binaries      int            `json:"binary_installs"`
	Plan          repairPlan     `json:"plan"`
}

type solutionReport struct {
	lookup    func(string) ([]*binpkg.BinPkgInfo, error)
	Schema    int          `json:"schema"`
	Options   solveOptions `json:"options"`
	Solutions []solution   `json:"solutions"`
	Rejected  []string     `json:"rejected"`
}

func parseSolve(args []string) (solveOptions, []string, error) {
	var opt solveOptions
	var targets []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--avoid", "--keep-use":
			option := args[i]
			i++
			if i == len(args) {
				return opt, nil, fmt.Errorf("%s requires a value", option)
			}
			if err := opt.addGoal(option, args[i]); err != nil {
				return opt, nil, err
			}
		case "--minimize-build-time":
			opt.Fast = true
		case "--keep":
			i++
			if i == len(args) {
				return opt, nil, fmt.Errorf("--keep requires an installed atom")
			}
			ids, err := resolveUninstallTargets(*vdbDir, args[i:i+1])
			if err != nil {
				return opt, nil, err
			}
			opt.Keep = append(opt.Keep, ids...)
		case "--no-removals":
			opt.NoRemovals = true
		case "--no-downgrades":
			opt.NoDowngrades = true
		case "--minimize-rebuilds":
			opt.Minimize = true
		case "--prefer-binary":
			opt.Binary = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return opt, nil, fmt.Errorf("unsupported solve option %q", args[i])
			}
			targets = append(targets, args[i])
		}
	}
	if opt.goals() && (len(targets) == 0 || opt.Binary || opt.Minimize) {
		return opt, nil, fmt.Errorf("build goals require explicit source targets or a package set without repair-only options")
	}
	if targetsNeedCompleteGraph(targets) && (opt.Binary || opt.Minimize) {
		return opt, nil, fmt.Errorf("--prefer-binary and --minimize-rebuilds are for repairs only")
	}
	if len(targets) > 0 && opt.Minimize {
		return opt, nil, fmt.Errorf("--minimize-rebuilds requires automatic repair targets")
	}
	slices.Sort(opt.Keep)
	opt.Keep = slices.Compact(opt.Keep)
	return opt, targets, nil
}

func compareSolutions(ctx context.Context, args []string) (solutionReport, error) {
	r := solutionReport{Schema: 1, Solutions: []solution{}, Rejected: []string{}}
	opt, targets, err := parseSolve(args)
	if err != nil {
		return r, err
	}
	r.Options = opt
	p, err := withRepairScenario(ctx, targets, func(ctx context.Context, s repairScenario) (repairPlan, error) {
		return repairPlan{}, r.search(ctx, s)
	})
	if err != nil {
		return r, err
	}
	if p.Verified {
		r.add("No repairs needed", p, nil)
	}
	slices.SortStableFunc(r.Solutions, opt.rank)
	return r, nil
}

func (o solveOptions) rank(a, b solution) int {
	if o.Fast {
		if c := cmp.Compare(a.Forecast.score(), b.Forecast.score()); c != 0 {
			return c
		}
	}
	// Never hide the price of a policy exception or a removal.
	if c := cmp.Compare(len(a.Plan.Changes), len(b.Plan.Changes)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Removals, b.Removals); c != 0 {
		return c
	}
	// A smaller world update can just be deferring requested upgrades.
	if c := cmp.Compare(len(a.Holds), len(b.Holds)); c != 0 {
		return c
	}
	if o.Minimize || o.Binary {
		if c := cmp.Compare(a.Builds, b.Builds); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.Builds+a.Binaries, b.Builds+b.Binaries)
}

func (r *solutionReport) search(ctx context.Context, s repairScenario) error {
	if r.Options.Binary {
		r.lookup = binpkg.NewLocalLookupWithPolicy(ctx, s.cfg.BinpkgDir, binpkg.SignaturePolicy(*binpkgRequireSignature, *binpkgTrustedKeyring))
	}
	original := s.nodes
	if len(r.Options.Keep) > 0 {
		if len(s.cfg.PortageConfig.SystemSet) == 0 {
			return fmt.Errorf("missing profile system set, cannot protect installed selections")
		}
		policy := *s.cfg.PortageConfig
		policy.SystemSet = slices.Clone(policy.SystemSet)
		for _, id := range r.Options.Keep {
			policy.SystemSet = append(policy.SystemSet, "="+id)
		}
		s.cfg.PortageConfig = &policy
	}
	s.nodes = r.Options.restrict(original)
	if r.Options.goals() {
		return r.searchGoals(ctx, s)
	}
	if slices.Contains(s.targets, "@world") {
		return r.world(ctx, s, original)
	}
	if targetsNeedCompleteGraph(s.targets) {
		// A scoped update must not schedule unrelated cleanup or migration.
		s.cfg.Deep = *deep
		probe := projectWorld(ctx, s)
		p := s.baseline
		p.Attempts++
		if !probe.Verified {
			return r.worldAlternatives(ctx, s, p, probe)
		}
		p.Verified = true
		p.Stages = []rescueStage{{Targets: s.targets, Actions: probe.Actions, Warnings: probe.Warnings}}
		r.add("Update "+strings.Join(s.targets, " "), p, s.pkgs)
		return ctx.Err()
	}
	if err := r.try(ctx, s, nil); err != nil {
		return err
	}
	if !s.automatic || r.Options.NoRemovals {
		return ctx.Err()
	}
	preview, removed, targets, err := automaticScope(ctx, original, s.pkgs, s.needs, s.cfg)
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		return ctx.Err()
	}
	s.nodes = withoutCleanup(s.nodes, removed)
	s.pkgs = slices.DeleteFunc(slices.Clone(s.pkgs), func(p vdb.Package) bool { return removed[p.CPV()] })
	s.targets = targets
	return r.try(ctx, s, &preview)
}

func (r *solutionReport) try(ctx context.Context, s repairScenario, cleanup *cleanupPreview) error {
	suffix := " without removal"
	if cleanup != nil {
		suffix = " after targeted cleanup"
	}
	p := s.baseline
	p.Cleanup = cleanup
	if len(s.targets) == 0 {
		p.Verified = cleanup != nil && cleanup.After == 0
		r.add("Cleanup only", p, s.pkgs)
		return nil
	}
	var builds []jsonAction
	if missing := s.unavailable(); len(missing) > 0 {
		r.Rejected = append(r.Rejected, "Source"+suffix+" needs unavailable slots: "+strings.Join(missing, ", "))
	} else {
		source, err := solveRepairs(ctx, s.nodes, s.targets, s.cfg, p)
		if err != nil {
			return err
		}
		r.add("Source"+suffix, source, s.pkgs)
		if source.Verified && len(source.Stages) == 1 && len(source.Changes) == 0 {
			builds = source.Stages[0].Actions
		}
		if r.Options.Minimize && s.automatic && len(builds) > 0 && len(s.targets) > 1 {
			if err := r.reduce(ctx, s, p, source); err != nil {
				return err
			}
		}
	}
	if r.Options.Binary {
		r.binary(ctx, s, p, builds, suffix)
	}
	return ctx.Err()
}

func (s repairScenario) unavailable() []string {
	var missing []string
	if s.automatic {
		for _, target := range s.targets {
			cp, slot, _ := strings.Cut(target, ":")
			if !hasSlotRecipe(s.nodes[cp], slot) {
				missing = append(missing, target)
			}
		}
	}
	return missing
}

func (s repairScenario) reducible() map[string]bool {
	allowed := map[string]bool{}
	for _, p := range s.pkgs {
		if s.needs[p.CPV()] && !s.payload[p.CPV()] {
			allowed[p.CP()+":"+p.Slot] = true
		}
	}
	return allowed
}

// Try dropping explicit rebuilds whose runtime dependency failures may be
// fixed by other actions. Never skip a package flagged by a payload scan.
func (r *solutionReport) reduce(ctx context.Context, s repairScenario, base, best repairPlan) error {
	allowed := s.reducible()
	g := s.nodes.ToResolveGraph()
	targets := slices.Clone(s.targets)
	count := len(best.Stages[0].Actions)
	for _, target := range s.targets {
		if !allowed[target] || len(targets) < 2 || base.Attempts >= 12 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		trial := slices.DeleteFunc(slices.Clone(targets), func(id string) bool { return id == target })
		base.Attempts++
		result, _, err := checkedStage(ctx, g, trial, s.cfg)
		if err == nil && len(result.Install) < count {
			targets, count = trial, len(result.Install)
			base.Stages = []rescueStage{stageFor(trial, result, nil)}
			base.Verified = true
		}
	}
	if base.Verified {
		r.add("Fewer explicit rebuilds", base, s.pkgs)
	}
	return ctx.Err()
}

func (o solveOptions) allows(pkg vdb.Package, version, repo string) bool {
	if slices.Contains(o.Keep, pkg.CPV()) {
		return pkg.Version == version && pkg.Repository == repo
	}
	if !o.NoDowngrades {
		return true
	}
	a, err := atom.ParseVersion(version)
	if err != nil {
		return false
	}
	b, err := atom.ParseVersion(pkg.Version)
	return err == nil && a.Compare(b) >= 0
}

func (o solveOptions) restrict(nodes graph.ResolverNodes) graph.ResolverNodes {
	if !o.existingSlots && !o.NoDowngrades && len(o.Keep) == 0 {
		return nodes
	}
	filtered := maps.Clone(nodes)
	for cp, n := range nodes {
		if len(n.InstalledVersions) == 0 {
			continue
		}
		clone := *n
		clone.AvailableVersions = nil
		clone.Metadata = nil
		for _, m := range n.AvailableVersions {
			slot, _, _ := strings.Cut(m.SLOT, "/")
			if o.existingSlots && !slices.ContainsFunc(n.InstalledVersions, func(p vdb.Package) bool { return slot == p.Slot }) {
				continue
			}
			if !slices.ContainsFunc(n.InstalledVersions, func(p vdb.Package) bool { return slot == p.Slot && !o.allows(p, m.Version, m.Repository) }) {
				clone.AvailableVersions = append(clone.AvailableVersions, m)
			}
		}
		filtered[cp] = &clone
	}
	return filtered
}

func (r *solutionReport) add(name string, p repairPlan, pkgs []vdb.Package) {
	if !p.Verified {
		reason := "no verified solution"
		if len(p.Problems) > 0 {
			reason = p.Problems[len(p.Problems)-1]
		}
		r.Rejected = append(r.Rejected, name+": "+reason)
		return
	}
	result := solution{Strategy: name, Plan: p}
	if p.Cleanup != nil {
		result.Removals = len(p.Cleanup.Results)
		for _, item := range p.Cleanup.Results {
			if r.Options.NoRemovals || slices.Contains(r.Options.Keep, item.CPV) {
				r.Rejected = append(r.Rejected, name+" would remove "+item.CPV)
				return
			}
		}
	}
	for _, stage := range p.Stages {
		for _, action := range stage.Actions {
			a, err := atom.Parse(action.CPV)
			if err != nil || a.Version == nil || slices.ContainsFunc(pkgs, func(old vdb.Package) bool {
				return old.CP() == a.CP() && old.Slot == action.Slot && !r.Options.allows(old, a.Version.Raw, action.Repository)
			}) {
				r.Rejected = append(r.Rejected, name+" violates version constraints for "+action.CPV)
				return
			}
			if action.MergeType == "binary" {
				result.Binaries++
			} else {
				result.Builds++
			}
		}
	}
	r.Solutions = append(r.Solutions, result)
}

func (r solutionReport) print() {
	fmt.Printf("Read-only search  |  Verified options  %d\n", len(r.Solutions))
	if r.Options.goals() {
		fmt.Printf("Checked %d plan(s), with a limit of %d additional USE trials. Review feature changes before editing package.use.\n", len(r.Solutions)+len(r.Rejected), goalBudget)
	}
	for i, x := range r.Solutions {
		fmt.Printf("\n%d. %s\n   Removals  %d  |  Source builds  %d  |  Binaries  %d  |  Policy edits  %d\n", i+1, x.Strategy, x.Removals, x.Builds, x.Binaries, len(x.Plan.Changes))
		if x.Forecast != nil {
			fmt.Println("  ", x.Forecast.text())
		}
		if !*verbose {
			x.Plan.printSearch(os.Stdout)
		}
		if len(x.Holds) > 0 {
			fmt.Println("  Hold versions ", strings.Join(x.Holds, ", "))
		}
		x.printStages()
	}
	for _, reason := range r.Rejected {
		fmt.Println("  Unavailable ", reportText(reason))
	}
	fmt.Println("Bounded search. Dependency validation cannot establish payload health or guarantee a successful build.")
}

func (x solution) printStages() {
	if *verbose {
		printRepairPlan(x.Plan)
		return
	}
	if x.Plan.Cleanup != nil {
		x.Plan.Cleanup.print()
	}
	for _, change := range x.Plan.Changes {
		fmt.Println("  Review policy ", reportText(change))
	}
	for i, stage := range x.Plan.Stages {
		fmt.Printf("  Stage %d  |  Actions  %d  |  %s\n", i+1, len(stage.Actions), reportText(strings.Join(stage.Targets, " ")))
		printStageWarnings(os.Stdout, stage.Warnings)
	}
	for _, limit := range x.Plan.Limits {
		fmt.Println("  ", reportText(limit))
	}
	if len(x.Plan.Stages) > 0 {
		fmt.Println("  Use --verbose to review every proposed action.")
	}
}

// Scope mixed plans to the selected source actions. A source-free search
// can also use archives for targets that have disappeared from the index.
func (r *solutionReport) binary(ctx context.Context, s repairScenario, p repairPlan, builds []jsonAction, suffix string) {
	cfg := s.cfg
	cfg.SignedBinaryHooks = *binpkgRequireSignature && *binpkgTrustedKeyring != ""
	inventory, err := r.candidates(s.targets, builds, cfg.SignedBinaryHooks)
	if err != nil {
		r.Rejected = append(r.Rejected, "Binary"+suffix+": "+err.Error())
		return
	}
	if len(builds) == 0 {
		p.Source = "local binary"
		binary, err := binaryRepairPlan(ctx, s.pkgs, s.targets, cfg, p)
		if err != nil {
			r.Rejected = append(r.Rejected, err.Error())
			return
		}
		r.add("Binary"+suffix, binary, s.pkgs)
		return
	}
	cfg.UsePkg, cfg.BinpkgRespectUse, cfg.BinaryInventory = true, true, inventory
	result, _, err := checkedStage(ctx, s.nodes.ToResolveGraph(), s.targets, cfg)
	if err != nil {
		r.Rejected = append(r.Rejected, "Mixed"+suffix+": "+err.Error())
		return
	}
	if !slices.ContainsFunc(result.Install, func(a resolve.PkgAction) bool { return a.MergeType == "binary" }) {
		r.Rejected = append(r.Rejected, "No compatible binary substitution"+suffix)
		return
	}
	p.Verified = true
	p.Source = "binary preferred"
	p.Attempts++
	p.Limits = append(p.Limits, "Mixed preview limited to selected build candidates. Check architecture and trust before installing.")
	p.Stages = []rescueStage{stageFor(s.targets, result, nil)}
	r.add("Binary preferred"+suffix, p, s.pkgs)
}

func (r *solutionReport) candidates(targets []string, builds []jsonAction, signedHooks bool) (map[string][]*binpkg.BinPkgInfo, error) {
	inventory := map[string][]*binpkg.BinPkgInfo{}
	candidates := targets
	if len(builds) > 0 {
		candidates = nil
		for _, a := range builds {
			candidates = append(candidates, "="+a.CPV)
		}
	}
	for _, target := range candidates {
		a, err := atom.ParsePackageAtom(target)
		if err != nil {
			continue
		}
		if _, ok := inventory[a.CP()]; ok {
			continue
		}
		items, err := r.lookup(a.CP())
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if binpkg.BinaryExecutionABIError(item.PhaseEnvABI) == nil && item.CheckLifecycle(signedHooks) == nil {
				inventory[a.CP()] = append(inventory[a.CP()], item)
			}
		}
		if len(builds) == 0 && len(inventory[a.CP()]) == 0 {
			return nil, fmt.Errorf("no usable local build of %s", a.CP())
		}
	}
	return inventory, nil
}

func (o *solveOptions) addGoal(option, v string) error {
	if option == "--avoid" {
		if !validGoalScope(v) {
			return fmt.Errorf("--avoid needs category/package[:slot]")
		}
		o.Avoid = append(o.Avoid, v)
		return nil
	}
	if _, _, err := parseFeature(v); err != nil {
		return err
	}
	o.KeepUse = append(o.KeepUse, v)
	return nil
}

func (f *buildForecast) score() float64 {
	if f == nil || f.Elapsed == nil {
		return math.Inf(1)
	}
	return *f.Elapsed
}
