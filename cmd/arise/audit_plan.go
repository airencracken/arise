package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
)

func runPlanAudit(ctx context.Context, args []string, out, stderr io.Writer) int {
	o := worldAuditOptions{sort: "review", now: time.Now()}
	f := flag.NewFlagSet("audit plan", flag.ContinueOnError)
	f.SetOutput(stderr)
	o.binaries.flags(f)
	f.Var(&o.transactions, "transaction-log", "Arise transaction log, repeat oldest first")
	f.Var(&o.logs, "log", "merge log for context, repeat oldest first")
	since := f.String("since", "180d", "use completed merges since a date or duration ago")
	machine := f.Bool("json", *jsonOutput, "emit JSON")
	f.Usage = func() {
		fmt.Fprintln(stderr, "Usage: arise audit plan [options] [@world|CATEGORY/NAME ...]\nCompare a source -uDN update with selective binaries. Defaults to @world and the local cache. Read-only.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	targets := f.Args()
	if len(targets) == 0 {
		targets = []string{"@world"}
	}
	if len(o.binaries.hosts) == 0 {
		o.binaries.local = true
	}
	if err := o.validate(*since); err != nil {
		fmt.Fprintln(stderr, "audit plan:", err)
		return 2
	}
	for _, target := range targets {
		if target == "@world" || target == "@system" {
			continue
		}
		if a, err := atom.ParsePackageAtom(target); err != nil || a.Category == "" {
			fmt.Fprintf(stderr, "audit plan: expected @world, @system or a category-qualified atom, got %q\n", target)
			return 2
		}
	}
	if *resolverTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *resolverTimeout)
		defer cancel()
	}
	report, err := auditUpdatePlan(ctx, targets, o)
	if err == nil {
		if *machine {
			err = json.NewEncoder(out).Encode(report)
		} else {
			_, err = io.WriteString(out, report.render(*verbose))
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "audit plan:", err)
		return 1
	}
	return 0
}

func auditPlanConfig(targets []string) (resolve.ResolveConfig, error) {
	cfg := resolveFlagsToConfig(true, true)
	if cfg.NoDeps || cfg.OnlyDeps || cfg.Resume || cfg.AutoUnmaskWrite || cfg.SkipFirst || cfg.FetchOnly || cfg.BuildPkgOnly || cfg.KeepGoing {
		return cfg, fmt.Errorf("use a fresh update with all dependencies and no policy writes")
	}
	cfg.NewUse, cfg.Pretend, cfg.Quiet, cfg.BinpkgRespectUse = true, true, true, true
	cfg.UsePkg, cfg.UsePkgOnly, cfg.GetBinPkg, cfg.GetBinPkgOnly = false, false, false, false
	cfg.CompleteGraph = cfg.CompleteGraph || targetsNeedCompleteGraph(targets)
	cfg.AllowWorldHolds = true
	cfg.SignedBinaryHooks = *binpkgRequireSignature && *binpkgTrustedKeyring != ""
	conf, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return cfg, err
	}
	cfg.PortageConfig = conf
	ws, err := world.LoadWorld(*worldFile)
	if err != nil {
		return cfg, err
	}
	cfg.WorldSet = &resolve.WorldSet{Entries: ws.Atoms}
	cfg.SystemSet = &resolve.WorldSet{Entries: slices.Clone(conf.SystemSet)}
	_, err = prepareBuildDatabases(commandBuildRoots(), &cfg)
	return cfg, err
}

func auditPlanGraph() (*resolve.DepGraph, []vdb.Package, error) {
	pkgs, err := vdb.ScanResolverState(*vdbDir)
	if err != nil {
		return nil, nil, err
	}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open the resolver index (check arise sync): %w", err)
	}
	nodes, err := graph.LoadInstallSnapshot(db, pkgs)
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, nil, err
	}
	return nodes.ToResolveGraph(), pkgs, nil
}

func auditUpdatePlan(ctx context.Context, targets []string, o worldAuditOptions) (planComparison, error) {
	var empty planComparison
	cfg, err := auditPlanConfig(targets)
	if err != nil {
		return empty, err
	}
	g, pkgs, err := auditPlanGraph()
	if err != nil {
		return empty, err
	}
	base, err := resolveAuditUpdate(ctx, g, targets, cfg)
	if err != nil {
		return empty, fmt.Errorf("source update: %w. Review arise -puDN %s", err, strings.Join(targets, " "))
	}
	report, err := compareUpdateActions(ctx, cfg, targets, base, pkgs, o)
	if err != nil {
		return empty, err
	}
	mixed := base
	if inventory := report.inventory(); len(inventory) > 0 {
		// Constrain the second solve to the specific profitable builds.
		// It must check runtime bindings, dependencies, and the final graph.
		cfg.UsePkg, cfg.BinaryInventory = true, inventory
		mixed, err = resolveAuditUpdate(ctx, g, targets, cfg)
		if err != nil {
			return empty, fmt.Errorf("mixed update: %w. Keep the source plan", err)
		}
	}
	if err := report.finish(base, mixed); err != nil {
		return empty, err
	}
	for _, warning := range mixed.Warnings {
		if !slices.Contains(report.Warnings, warning) {
			report.Warnings = append(report.Warnings, warning)
		}
	}
	return report, ctx.Err()
}

// Use the same independent impact validation as an install. An incomplete
// solve must never produce a recommendation based on its partial action list.
func resolveAuditUpdate(ctx context.Context, g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig) (*resolve.ResolveResult, error) {
	result, err := resolve.ResolveContext(ctx, g, targets, cfg)
	if err != nil {
		return nil, err
	}
	if result != nil && len(result.Conflicts) > 0 {
		return nil, fmt.Errorf("unresolved conflict: %s", result.Conflicts[0])
	}
	if err := planExecutionVerificationError(result); err != nil {
		return nil, err
	}
	audit, err := prepareIndependentPlanAudit(g, result, targets, cfg)
	if err != nil {
		return nil, err
	}
	validation := audit.validate()
	if audit == nil || !validation.Valid {
		if len(validation.Violations) > 0 {
			v := validation.Violations[0]
			return nil, fmt.Errorf("independent validation of %s: %s", v.Package, v.Message)
		}
		return nil, fmt.Errorf("independent validation rejected the plan")
	}
	if warning := existingIssueWarning(&validation); warning != "" {
		result.Warnings = append(result.Warnings, warning)
	}
	return result, nil
}

func (r planComparison) inventory() map[string][]*binpkg.BinPkgInfo {
	items := make(map[string][]*binpkg.BinPkgInfo)
	for _, row := range r.Rows {
		if row.Switch {
			p := row.Candidate.selected
			items[p.CP()] = append(items[p.CP()], p)
		}
	}
	return items
}
