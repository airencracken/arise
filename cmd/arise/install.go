package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/bugreport"
	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/diagnostic"
	"github.com/airencracken/arise/internal/distfiles"
	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/features"
	"github.com/airencracken/arise/internal/fetch"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/jobserver"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/recoveryset"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/resolvertrace"
	"github.com/airencracken/arise/internal/restartneeded"
	"github.com/airencracken/arise/internal/world"
)

func runInstall(args []string, dbPath, repoDir string) {
	if len(args) == 0 && !*resume {
		fmt.Fprintf(os.Stderr, "install: missing package atom arguments\n")
		os.Exit(1)
	}
	runResolveAndRebuild(args, dbPath, repoDir, *updateMode, false)
}

func writeResolverTrace(path string, trace resolvertrace.Trace) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("output path is empty")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := resolvertrace.Encode(file, trace)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(path)
		return writeErr
	}
	return nil
}

func recoveryPackagesForActions(vdbRoot string, actions []resolve.PkgAction) []recoveryset.Package {
	seen := make(map[string]struct{})
	var packages []recoveryset.Package
	for _, action := range actions {
		if action.Atom == nil {
			continue
		}
		installedVersion := action.InstalledVersion
		if action.Action == "uninstall" && action.Atom.Version != nil {
			installedVersion = action.Atom.Version.Raw
		}
		if installedVersion == "" {
			continue
		}
		// Restoration reverses capture order. Restore the occupant of
		// the destination slot before restoring the displaced exact CPV.
		capture := func(version, movedTo string) {
			path := filepath.Join(vdbRoot, action.Atom.Category, action.Atom.Package+"-"+version)
			if _, exists := seen[path]; exists {
				return
			}
			seen[path] = struct{}{}
			packages = append(packages, recoveryset.Package{VDBEntryPath: path, MovedToSlot: movedTo})
		}
		movedTo := ""
		if action.Action != "uninstall" && action.Atom.Version != nil {
			if action.AlsoReplacesSlot != "" {
				capture(action.Atom.Version.Raw, action.Slot)
			} else if action.InstalledSlot != "" && action.InstalledSlot != action.Slot && installedVersion == action.Atom.Version.Raw {
				movedTo = action.Slot
			}
		}
		capture(installedVersion, movedTo)
	}
	return packages
}

func plannedAddition(action resolve.PkgAction) (recoveryset.Addition, bool) {
	if action.Atom == nil || action.InstalledVersion != "" || action.Action == "uninstall" {
		return recoveryset.Addition{}, false
	}
	return recoveryset.Addition{CPV: action.Atom.CPV(), Slot: action.Slot, Repository: action.Repository}, true
}

func plannedAdditions(installs []resolve.PkgAction) []recoveryset.Addition {
	var list []recoveryset.Addition
	for _, action := range installs {
		if a, ok := plannedAddition(action); ok {
			list = append(list, a)
		}
	}
	return list
}

func recordCommittedAddition(progress *terminalProgress, action resolve.PkgAction, paths ...string) {
	a, ok := plannedAddition(action)
	if !ok {
		return
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := recoveryset.RecordAddition(path, *vdbDir, a); err != nil {
			progress.message(fmt.Sprintf(" * warning: committed %s but could not record rollback evidence in %s: %v", a.CPV, path, err))
		}
	}
}

func reportArchiveReuse(progress *terminalProgress, decisions []recoveryset.ReuseDecision, detail bool) {
	if len(decisions) == 0 {
		return
	}
	count, refreshed := 0, 0
	var bytes int64
	for _, item := range decisions {
		refreshed += item.DirectoryCount
		action := "Captured"
		if item.Reused {
			count++
			bytes += item.Bytes
			action = "Reused"
		}
		if detail {
			progress.message(fmt.Sprintf("    %s %s  |  %s", action, reportText(item.CPV), reportText(item.Reason)))
		}
	}
	progress.message(fmt.Sprintf(">>> Reused %d of %d recovery archives (%s linked)", count, len(decisions), formatSize(bytes)))
	if refreshed > 0 {
		progress.message(fmt.Sprintf(" * Updated %s in the signed set. Keep this Arise binary or a newer one for schema 2 restores.", reportCount(refreshed, "directory record")))
	}
}

func (p *terminalProgress) preflightStarted(current, total int, action resolve.PkgAction) {
	if total < 10 || !progressMilestone(current, total) {
		return
	}
	p.milestone(fmt.Sprintf(">>> Checking package (%d of %d) %s", current, total, executionActionLabel(action)))
}

// Show the first and last package and about ten intermediate updates.
func progressMilestone(current, total int) bool {
	return total > 0 && (current == 1 || current == total || current%((total+9)/10) == 0)
}

// Large updates can spend minutes capturing the old packages before
// the first commit. Keep this separate from installation completion.
func (p *terminalProgress) backupStarted(current, total int) {
	if total < 2 || !progressMilestone(current, total) {
		return
	}
	p.milestone(fmt.Sprintf(">>> Preparing rollback backup (%d of %d)", current, total))
}

func reportRecoverySet(progress *terminalProgress, path string, installs []resolve.PkgAction) {
	var lines []string
	for _, action := range installs {
		if action.Atom == nil || action.InstalledVersion != "" {
			continue
		}
		name := action.Atom.CPV()
		if action.Slot != "" {
			name += ":" + action.Slot
		}
		lines = append(lines, "    "+name)
	}
	progress.message(">>> Published pre-update recovery set " + path)
	if len(lines) > 0 {
		progress.message(" * restore-set leaves new installations in place. Review these packages after rollback:\n" + strings.Join(lines, "\n"))
	}
}

func installWorldSelections(targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) []string {
	if cfg.Oneshot || cfg.OnlyDeps || cfg.BuildPkgOnly || cfg.Resume {
		return nil
	}
	systemPackages := make(map[string]bool)
	if cfg.SystemSet != nil {
		for _, entry := range cfg.SystemSet.Entries {
			a, err := atom.ParsePackageAtom(entry)
			if err == nil && a.Category != "virtual" {
				systemPackages[a.CP()] = true
			}
		}
	}
	selected := make(map[string]bool)
	hasNameOnlyTarget := false
	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" || strings.HasPrefix(target, "@") {
			continue
		}
		a, err := atom.ParsePackageAtom(target)
		if err == nil {
			if !systemPackages[a.CP()] {
				selected[a.CP()] = true
			}
			continue
		}
		if !strings.Contains(target, "/") {
			hasNameOnlyTarget = true
		}
	}
	if hasNameOnlyTarget && result != nil {
		for _, action := range result.Install {
			if action.Atom != nil && action.Reason == "explicit target" {
				if cp := action.Atom.CP(); !systemPackages[cp] {
					selected[cp] = true
				}
			}
		}
	}
	selections := make([]string, 0, len(selected))
	for selection := range selected {
		selections = append(selections, selection)
	}
	sort.Strings(selections)
	return selections
}

func updateInstallWorld(path string, selections []string) error {
	if len(selections) == 0 {
		return nil
	}
	return world.Update(path, func(set *world.WorldSet) error {
		for _, selection := range selections {
			world.Add(set, selection)
		}
		return nil
	})
}

func colorActionAtom(action resolve.PkgAction) string {
	if action.Atom == nil {
		return ""
	}
	cp := action.Atom.Category + "/" + action.Atom.Package
	version := ""
	if action.Atom.Version != nil {
		version = "-" + action.Atom.Version.Raw
	}
	atomText := cp + version
	if action.MergeType == "binary" {
		if strings.Contains(action.Reason, "world target") {
			atomText = color.PortageFuchsia(atomText)
		} else {
			atomText = color.PortagePurple(atomText)
		}
	} else if strings.Contains(action.Reason, "world target") {
		atomText = color.PortageGreen(atomText)
	} else {
		atomText = color.PortageDarkGreen(atomText)
	}
	if action.Slot != "" {
		slot := action.Slot
		if action.Subslot != "" && action.Subslot != action.Slot {
			slot += "/" + action.Subslot
		}
		atomText += color.Yellow(":" + slot)
	}
	if action.Repository != "" {
		atomText += color.Magenta("::" + action.Repository)
	}
	return atomText
}

func runResolveAndRebuild(targets []string, dbPath, repoDir string, update bool, deep bool) {
	cfg := resolveFlagsToConfig(update, deep)
	runResolve(targets, dbPath, repoDir, cfg)
}

func buildRebuildConfig(repoDir string, jobs int, phaseStart func(string), phaseEnd func(string, error)) *rebuild.RebuildConfig {
	portageCfg, _ := portage.LoadEffectiveConfig(*portageConfigRoot)
	return buildRebuildConfigWithPolicy(repoDir, jobs, phaseStart, phaseEnd, portageCfg)
}

func buildRebuildConfigWithPolicy(repoDir string, jobs int, phaseStart func(string), phaseEnd func(string, error), portageCfg *portage.Config) *rebuild.RebuildConfig {
	if portageCfg == nil {
		portageCfg = &portage.Config{MakeConf: make(map[string]string)}
	}
	var featConfig *features.Config
	if portageCfg != nil {
		if rawFeatures, ok := portageCfg.MakeConf["FEATURES"]; ok {
			featConfig = features.ParseFeatures(rawFeatures)
		}
	}

	roots := commandBuildRoots()
	cfg := &rebuild.RebuildConfig{
		RepoDir:      repoDir,
		DistfilesDir: *distfilesDir,
		RootDir:      roots.RootDir, EPrefix: roots.EPrefix, VdbDir: roots.VdbDir,
		BrootDir: roots.BrootDir, SysrootDir: roots.SysrootDir,
		WorkDirBase:                   *workDir,
		CFLAGS:                        portageCfg.CFLAGS,
		CXXFLAGS:                      portageCfg.CXXFLAGS,
		LDFLAGS:                       portageCfg.MakeConf["LDFLAGS"],
		MAKEOPTS:                      portageCfg.MAKEOPTS,
		Arch:                          portageCfg.MakeConf["ARCH"],
		Features:                      featConfig,
		GentooMirrors:                 strings.Fields(portageCfg.MakeConf["GENTOO_MIRRORS"]),
		OnPhaseStart:                  phaseStart,
		OnPhaseEnd:                    phaseEnd,
		PhaseProtocol:                 true,
		PortageConfig:                 portageCfg,
		ConfigRoot:                    *portageConfigRoot,
		JournalDir:                    *journalDir,
		PackageDir:                    *binpkgDir,
		BinaryPackageRequireSignature: *binpkgRequireSignature,
		BinaryPackageTrustedKeyring:   *binpkgTrustedKeyring,
		BuildPackage:                  *buildPkg || *buildPkgOnly,
		BuildOnly:                     *buildPkgOnly,
	}
	if repositories, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot); err == nil {
		cfg.Repositories = repositories
	}
	if portageCfg != nil {
		cfg.PhaseLogDir = portageCfg.MakeConf["PORTAGE_LOGDIR"]
		if cfg.PhaseLogDir == "" {
			cfg.PhaseLogDir = commandStatePath("/var/log/portage")
		} else if commandEnv("ROOT", "/") != "/" && filepath.IsAbs(cfg.PhaseLogDir) {
			cfg.PhaseLogDir = commandRootPath(cfg.PhaseLogDir)
		}
		cfg.LogFilterCommand = portageCfg.MakeConf["PORTAGE_LOG_FILTER_FILE_CMD"]
		cfg.ElogClasses = strings.Fields(portageCfg.MakeConf["PORTAGE_ELOG_CLASSES"])
		cfg.ElogSinks = strings.Fields(portageCfg.MakeConf["PORTAGE_ELOG_SYSTEM"])
		cfg.ElogOutput = os.Stdout
	}
	if featConfig != nil {
		cfg.SplitLogs = featConfig.IsEnabled(features.FeatSplitLog)
		cfg.CompressLogs = featConfig.IsEnabled(features.Flag("compress-build-logs"))
	}
	return cfg
}

func runRebuild(ctx context.Context, atoms []string, cfg *rebuild.RebuildConfig, jobs int, loadAvg float64) error {
	buildCtx := ctx
	if loadAvg > 0 {
		buildCtx = rebuild.WithLoadControl(ctx, loadAvg)
	}
	if jobs > 1 {
		return rebuild.RebuildPackagesParallel(buildCtx, atoms, cfg, jobs)
	}
	return rebuild.RebuildPackages(buildCtx, atoms, cfg)
}

func resolveFlagsToConfig(update, deepParam bool) resolve.ResolveConfig {
	return resolve.ResolveConfig{
		Strictness:                  resolve.Strictness(*strictnessMode),
		Backtrack:                   *backtrackVal,
		Deep:                        deepParam || *deep,
		CompleteGraph:               *completeGraph,
		RebuildConsumers:            true,
		NewUse:                      *newuse,
		Update:                      update,
		Oneshot:                     *oneshot,
		NoDeps:                      *nodeps,
		OnlyDeps:                    *onlydeps,
		OnlyDepsWithRdeps:           *onlydepsWithRdeps,
		OnlyDepsWithIDeps:           *onlydepsWithIDeps,
		RootDeps:                    *rootDeps,
		EmptyTree:                   *emptytree,
		Reinstall:                   *reinstall,
		ExplicitReinstall:           !update,
		ChangedUse:                  *changedUse,
		ChangedDeps:                 *changedDeps,
		DynamicDeps:                 *dynamicDeps,
		KeepGoing:                   *keepGoing,
		FetchOnly:                   *fetchOnly,
		BuildPkgOnly:                *buildPkgOnly,
		BuildPkg:                    *buildPkg,
		UsePkg:                      *usePkg,
		EPrefix:                     targetPrefix(),
		UsePkgOnly:                  *usePkgOnly,
		Pretend:                     *pretend,
		Ask:                         *ask,
		Quiet:                       *quiet,
		Verbose:                     *verbose,
		Tree:                        *tree,
		Resume:                      *resume,
		SkipFirst:                   *skipFirst,
		UnsortedDisplay:             *unorderedDisp,
		AutoUnmaskWrite:             *autoUnmaskW,
		Jobs:                        *jobsVal,
		SmartJobs:                   *smartJobs,
		CompilerJobs:                *compilerJobs,
		JobsMemoryMiB:               *jobsMemoryMiB,
		JobsCPUs:                    *jobsCPUs,
		LoadAverage:                 *loadAverage,
		WithBdeps:                   *withBdeps,
		WithBdepsAuto:               *withBdeps == "auto",
		BinpkgRespectUse:            *binpkgRespectUse,
		IgnoreBuiltSlotOperatorDeps: *ignoreBuiltSlotOps,
		BinpkgDir:                   *binpkgDir,
		GetBinPkg:                   *getbinpkg,
		GetBinPkgOnly:               *getbinpkgOnly,
		NoReplace:                   *noreplace,
	}
}

func printResolveTargets(targets []string, cfg resolve.ResolveConfig) {
	flags := []string{}
	if cfg.Deep {
		flags = append(flags, "-D")
	}
	if cfg.Update {
		flags = append(flags, "-u")
	}
	if cfg.Oneshot {
		flags = append(flags, "-1")
	}
	if cfg.NoDeps {
		flags = append(flags, "-O")
	}
	if cfg.OnlyDeps {
		flags = append(flags, "-o")
	}
	if cfg.EmptyTree {
		flags = append(flags, "-e")
	}
	if cfg.NewUse {
		flags = append(flags, "-N")
	}
	if cfg.Reinstall {
		flags = append(flags, "--reinstall")
	}
	if cfg.Resume {
		flags = append(flags, "--resume")
	}
	if cfg.KeepGoing {
		flags = append(flags, "--keep-going")
	}
	flagStr := ""
	if len(flags) > 0 {
		flagStr = " [" + strings.Join(flags, " ") + "]"
	}
	fmt.Printf("Resolving dependencies for: %s%s\n", strings.Join(targets, ", "), flagStr)
}

func diagnoseConflicts(ctx context.Context, progress *terminalProgress, nodes graph.ResolverNodes, g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, r *resolve.ResolveResult) ([]repairSuggestion, []string) {
	if r == nil || len(r.Conflicts) == 0 || ctx.Err() != nil {
		return nil, nil
	}
	progress.setStatus("Validating conflict alternatives...")
	validateConflictAlternatives(ctx, g, targets, cfg, r)
	cfg.AllowWorldHolds = true
	items := repairSuggestions(ctx, nodes, g, targets, cfg, r)
	hints := repairHints(items, targets, cfg)
	r.Warnings = append(r.Warnings, hints...)
	return items, hints
}

func reportResolutionFailure(err error, repairMessages []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) {
	fmt.Fprintf(os.Stderr, "%v\n", err)
	if !*jsonOutput {
		for _, hint := range repairMessages {
			fmt.Fprintln(os.Stderr, hint)
		}
	}

	// --autounmask-write: generate unmask/license entries on failure
	if cfg.AutoUnmaskWrite && *autoUnmaskW {
		if err := resolve.AutoUnmask(result.Conflicts, *portageConfigRoot); err != nil {
			fmt.Fprintf(os.Stderr, "auto-unmask: %v\n", err)
		} else {
			fmt.Printf("Auto-unmask entries written to %s/package.unmask/\n", *portageConfigRoot)
		}
		if err := resolve.AutoAcceptLicense(result.Conflicts, *portageConfigRoot); err != nil {
			fmt.Fprintf(os.Stderr, "autounmask-write: %v\n", err)
		} else {
			fmt.Printf("Auto-accept-license entries written to %s/package.license/\n", *portageConfigRoot)
		}
		if err := resolve.AutoUseChanges(result.Conflicts, *portageConfigRoot); err != nil {
			fmt.Fprintf(os.Stderr, "autounmask-write USE: %v\n", err)
		}
	}
}

func runResolve(targets []string, dbPath, repoDir string, cfg resolve.ResolveConfig) {
	jsonMode := *jsonOutput
	rootDir := commandEnv("ROOT", "/")
	resumeOptions, optionsErr := currentResumeOptions(cfg, rootDir)
	if optionsErr != nil {
		fmt.Fprintf(os.Stderr, "resolve: capture resume options: %v\n", optionsErr)
		os.Exit(1)
	}
	// --resume: load remaining packages from previous interrupted operation
	var resumeSelections []string
	resumeSHA256 := ""
	if cfg.Resume {
		if cfg.OnlyDeps || cfg.NoDeps && !cfg.Pretend {
			fmt.Fprintln(os.Stderr, "resume: cannot drop saved package actions or their dependencies. Use --pretend --resume to inspect the remaining plan.")
			os.Exit(2)
		}
		remaining, selections, digest, savedOptions, err := loadResumeRequestOptions(*resumeFile, cfg.SkipFirst)
		if err != nil {
			printResumeLoadError(os.Stderr, *resumeFile, err)
			os.Exit(1)
		}
		if err := restoreResumeOptions(&cfg, resumeOptions, savedOptions, explicitFlags(flag.CommandLine)); err != nil {
			printResumeLoadError(os.Stderr, *resumeFile, err)
			os.Exit(1)
		}
		if savedOptions != nil {
			resumeOptions = savedOptions
		}
		// A synced VDB entry may still belong to an uncommitted merge.
		// Resolving against it could drop an action or misplan a reinstall
		// before automatic rollback at the next merge boundary.
		if err := checkActiveJournals(rootDir); err != nil {
			fmt.Fprintf(os.Stderr, "arise: cannot resume: %v\n", err)
			os.Exit(1)
		}
		if !cfg.Oneshot && !cfg.OnlyDeps && !cfg.BuildPkgOnly {
			resumeSelections = selections
		}
		resumeSHA256 = digest
		targets = remaining
	}
	var compilerPool *jobserver.Pool
	if cfg.CompilerJobs != 0 {
		var err error
		compilerPool, err = jobserver.New(cfg.CompilerJobs)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	if err := buildusage.CheckLimits(cfg.SmartJobs, cfg.JobsMemoryMiB, cfg.JobsCPUs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cfg.PackageSetExpander = func(setName string) ([]string, error) {
		return world.ExpandSet(setName, rootDir, *vdbDir)
	}
	for _, target := range targets {
		if target == "@preserved-rebuild" {
			cfg.Reinstall = true
			cfg.Oneshot = true
		}
	}
	// Portage's ordinary -uD @world/@system operation repairs the selected
	// installed closure as providers change. Requiring users to add Arise's
	// lower-level --complete-graph switch makes the familiar emerge invocation
	// produce a knowingly non-executable plan, so enable that repair mode for
	// deep set updates.
	if cfg.Update && cfg.Deep && targetsNeedCompleteGraph(targets) {
		cfg.CompleteGraph = true
	}
	if jsonMode {
		cfg.Quiet = true
	}
	// Fetching binary packages also selects them. Portage treats -g as -k plus
	// acquisition and -G as -K plus acquisition.
	if cfg.GetBinPkg {
		cfg.UsePkg = true
	}
	if cfg.GetBinPkgOnly {
		cfg.UsePkgOnly = true
	}
	if *pretend && !jsonMode {
		fmt.Println("(pretend mode: no actions will be performed)")
	}

	// Parse PORTAGE_BINHOST from portage config
	portageCfg, configErr := portage.LoadEffectiveConfig(*portageConfigRoot)
	if configErr != nil {
		fmt.Fprintf(os.Stderr, "resolve: load effective Portage configuration: %v\n", configErr)
		os.Exit(1)
	}
	if portageCfg != nil {
		if cfg.PortageConfig == nil {
			cfg.PortageConfig = portageCfg
		}
		binhostURLs := portage.ParseBinhostConfig(portageCfg)
		if len(binhostURLs) > 0 {
			cfg.BinhostURLs = binhostURLs
		}
		cfg.SignedBinaryHooks = resumeOptions != nil && resumeOptions.RequireSignature && resumeOptions.TrustedKeyring != ""
		cfg.SystemSet = &resolve.WorldSet{Entries: append([]string(nil), portageCfg.SystemSet...)}
	}
	// Blockers can propose removing a selected package even for a single
	// explicit target. Only @world expands these entries into new targets.
	worldState, err := world.LoadWorld(*worldFile)
	cfg.WorldSet = &resolve.WorldSet{LoadError: err}
	if err == nil {
		cfg.WorldSet.Entries = worldState.Atoms
	}

	// Remote planning reads advertised metadata, never archive payloads.
	if cfg.GetBinPkg || cfg.GetBinPkgOnly {
		if len(cfg.BinhostURLs) == 0 {
			fmt.Fprintf(os.Stderr, "--getbinpkg: no PORTAGE_BINHOST configured in make.conf\n")
			if cfg.GetBinPkgOnly {
				os.Exit(1)
			}
		}
	}
	if cfg.Resume {
		if len(targets) == 0 {
			if err := finishEmptyResume(*resumeFile, *worldFile, cfg, *preflightOnly, resumeSelections, resumeSHA256); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
		if !cfg.Quiet {
			fmt.Printf("Resuming %d packages...\n", len(targets))
		}
	}

	resolveCtx := commandContext
	cancelResolve := func() {}
	if *resolverTimeout > 0 {
		resolveCtx, cancelResolve = context.WithTimeout(resolveCtx, *resolverTimeout)
	}
	defer cancelResolve()
	remoteArchives, err := loadRemoteBinaryCandidates(resolveCtx, &cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "--getbinpkg: %v\n", err)
		os.Exit(1)
	}

	if !cfg.Quiet {
		printResolveTargets(targets, cfg)
	}

	resolutionStarted := time.Now()
	progress := startTerminalProgressMode("Calculating dependencies...", !cfg.Quiet && !jsonMode, false)
	stageStarted := time.Now()
	progress.setStatus("Loading resolver index...")
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		progress.stop()
		fmt.Fprintf(os.Stderr, "resolve: open db: %v\n", err)
		os.Exit(1)
	}
	openDuration := time.Since(stageStarted)

	stageStarted = time.Now()
	progress.setStatus("Building installed-state graph...")
	loadNodes := graph.LoadInstallNodes
	if cfg.Tree || cfg.NoDeps || cfg.KeepGoing {
		loadNodes = graph.LoadResolverNodes
	}
	validateBuildRoots, err := prepareBuildDatabases(commandBuildRoots(), &cfg)
	if err != nil {
		progress.stop()
		_ = db.Close()
		fmt.Fprintf(os.Stderr, "resolve: build dependencies: %v\n", err)
		exitAfterRuntimeProfiles(1)
	}
	nodes, err := loadNodes(db, *vdbDir, 0)
	if err != nil {
		progress.stop()
		fmt.Fprintf(os.Stderr, "resolve: build graph: %v\n", err)
		os.Exit(1)
	}
	if errors.Is(commandContext.Err(), context.Canceled) {
		progress.stop()
		_ = db.Close()
		fmt.Fprintln(os.Stderr, "resolve: interrupted by user")
		exitAfterRuntimeProfiles(130)
	}
	stateDuration := time.Since(stageStarted)

	executing := !cfg.Pretend && !*preflightOnly
	needsFingerprint := jsonMode || *savePlan != "" || *approvePlanSHA256 != "" || *approvePlan != "" || executing
	var finishPreview func(string, string, []resolve.PkgAction) (string, error)
	if cfg.Pretend && needsFingerprint {
		finishPreview = startPreviewFingerprint(*vdbDir)
	}

	stageStarted = time.Now()
	progress.setStatus("Constructing resolver graph...")
	rg := nodes.ToResolveGraph()
	if errors.Is(commandContext.Err(), context.Canceled) {
		progress.stop()
		_ = db.Close()
		fmt.Fprintln(os.Stderr, "resolve: interrupted by user")
		exitAfterRuntimeProfiles(130)
	}
	graphDuration := time.Since(stageStarted)

	stageStarted = time.Now()
	progress.setStatus("Solving dependency graph...")
	var result *resolve.ResolveResult
	var suggestions []repairSuggestion
	var repairMessages []string
	if err == nil {
		updateCfg := cfg
		updateCfg.AllowWorldHolds = true
		result, err = resolve.ResolveContext(resolveCtx, rg, targets, updateCfg)
		suggestions, repairMessages = diagnoseConflicts(resolveCtx, progress, nodes, rg, targets, cfg, result)
	}
	solverDuration := time.Since(stageStarted)
	if closeErr := db.Close(); closeErr != nil {
		progress.stop()
		fmt.Fprintf(os.Stderr, "resolve: close db: %v\n", closeErr)
		exitAfterRuntimeProfiles(1)
	}
	progress.stop()
	if errors.Is(commandContext.Err(), context.Canceled) {
		fmt.Fprintln(os.Stderr, "resolve: interrupted by user")
		exitAfterRuntimeProfiles(130)
	}
	if result == nil {
		result = &resolve.ResolveResult{}
	}
	cfg.WorldSelections = installWorldSelections(targets, cfg, result)
	if cfg.Resume {
		cfg.WorldSelections = resumeSelections
	}
	resolutionDuration := time.Since(resolutionStarted)
	stateSHA256 := ""
	var executionState mutationStateSnapshot
	stateFingerprintStarted := time.Now()
	if result.Verified && needsFingerprint {
		// This timer covers the time added after solving, excluding overlap.
		if finishPreview != nil {
			stateSHA256, err = finishPreview(*worldFile, *portageConfigRoot, result.Install)
		} else if !executing {
			stateSHA256, err = mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, result.Install)
		} else {
			executionState, err = captureMutationState(*vdbDir, *worldFile, *portageConfigRoot, result.Install)
			stateSHA256 = executionState.sha256
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "arise: fingerprint mutation state: %v\n", err)
			exitAfterRuntimeProfiles(1)
		}
	}
	stateFingerprintDuration := time.Since(stateFingerprintStarted)
	var planAudit *independentPlanAudit
	var planAuditResult *planvalidate.ValidationResult
	if err == nil {
		var auditErr error
		planAudit, auditErr = prepareIndependentPlanEvidence(rg, result, targets, cfg, *includeValidationFixture)
		if auditErr != nil {
			fmt.Fprintf(os.Stderr, "arise: independent plan validation could not freeze the executable plan: %v\n", auditErr)
			exitAfterRuntimeProfiles(1)
		} else if planAudit != nil {
			validation := planAudit.validate()
			planAuditResult = &validation
		}
	}
	estimates := mergeEstimates{}
	if !cfg.FetchOnly && (cfg.SmartJobs || *showEstimates && !cfg.Quiet) {
		estimates = loadMergeEstimates(*emergeLog)
	}
	schedule := planSchedule(result, cfg, estimates)
	if schedule != nil {
		estimates.rank = schedule.Rank
		cfg.ReadyRank = schedule.Rank
		cfg.Resources, estimates.resources = schedule.Resources, schedule.Resources
	}
	if jsonMode || *savePlan != "" {
		var encoded bytes.Buffer
		if jsonErr := writePlanJSON(&encoded, targets, cfg, result, err, planTimings{
			Suggestions: suggestions, Schedule: schedule, Total: resolutionDuration, Index: openDuration, State: stateDuration, Graph: graphDuration, Solver: solverDuration,
			StateFingerprint: stateFingerprintDuration, StateSHA256: stateSHA256,
			Validation: func() *independentPlanAudit {
				if *includeValidationFixture {
					return planAudit
				}
				return nil
			}(),
			ValidationResult: planAuditResult,
		}); jsonErr != nil {
			fmt.Fprintf(os.Stderr, "encode JSON plan: %v\n", jsonErr)
			exitAfterRuntimeProfiles(1)
		}
		if jsonMode {
			if _, writeErr := os.Stdout.Write(encoded.Bytes()); writeErr != nil {
				fmt.Fprintf(os.Stderr, "write JSON plan: %v\n", writeErr)
				exitAfterRuntimeProfiles(1)
			}
		}
		if *savePlan != "" {
			path, saveErr := savePlanDocument(*savePlan, *planDir, encoded.Bytes())
			if saveErr != nil {
				fmt.Fprintf(os.Stderr, "save plan: %v\n", saveErr)
				exitAfterRuntimeProfiles(1)
			}
			fmt.Fprintf(os.Stderr, "Saved plan to %s\n", path)
		}
	}
	if *saveResolverTrace != "" {
		trace := resolvertrace.New(targets, result, bugreport.NewRedactor())
		if traceErr := writeResolverTrace(*saveResolverTrace, trace); traceErr != nil {
			fmt.Fprintf(os.Stderr, "save resolver trace: %v\n", traceErr)
			exitAfterRuntimeProfiles(1)
		}
		fmt.Fprintf(os.Stderr, "Saved private resolver trace to %s\n", *saveResolverTrace)
	}
	if !cfg.Quiet {
		fmt.Printf("Dependency resolution took %.3f s (backtrack: %d/%d).\n",
			resolutionDuration.Seconds(), result.BacktrackLevel, cfg.Backtrack)
		for _, line := range renderResolverDiagnostics(*debugOutput, planTimings{
			Index: openDuration, State: stateDuration, Graph: graphDuration, Solver: solverDuration,
		}, result.Metrics) {
			fmt.Println(line)
		}
	}
	if err != nil {
		printResolutionChoices(os.Stdout, result, cfg)
		reportResolutionFailure(err, repairMessages, cfg, result)
		exitAfterRuntimeProfiles(1)
	}
	if planAudit != nil {
		reportIndependentPlanAudit(os.Stderr, "post-resolution", *planAuditResult)
		if !planAuditResult.Valid {
			printResolutionChoices(os.Stdout, result, cfg)
			exitAfterRuntimeProfiles(1)
		}
	}
	if !cfg.Quiet {
		fmt.Printf("\n%s\n", planHeading(result, cfg.FetchOnly))
		binarySizes := binaryDownloadSizes(commandContext, result.Install, remoteArchives, cfg.BinpkgDir, resumeOptions)
		downloadSizes := planActionDownloadSizes(result.Install, *distfilesDir, cfg.Verbose, binarySizes)

		if cfg.Tree && !cfg.FetchOnly {
			fmt.Print(resolve.FormatTree(result.Install, rg))
		} else {
			for i, a := range result.Install {
				fmt.Printf("  %s %s", portageActionHeader(a, cfg.FetchOnly), colorActionAtom(a))
				if previous := portagePreviousIdentity(a); previous != "" {
					fmt.Printf(" [%s]", previous)
				}
				if estimate, ok := estimates.forAction(a); *showEstimates && ok {
					fmt.Printf("  (estimated %s)", formatEstimate(estimate))
				}
				if cfg.Verbose && cfg.Resources != nil {
					c := cfg.Resources.Costs[i]
					if c.MemoryMiB > 0 {
						fmt.Printf("  (last build %d MiB, %.2f CPUs)", c.MemoryMiB, float64(c.MilliCPU)/1000)
					}
				}
				if use := portageUseDisplayForVerbosity(a, cfg.Verbose); use != "" {
					fmt.Printf(" %s", use)
				}
				fmt.Print(" ", actionDownloadLabel(a, downloadSizes))
				fmt.Println()
				if reason := displayedActionReason(a); reason != "" && (*debugOutput || cfg.Verbose && reason != a.Reason) {
					fmt.Printf("           reason: %s\n", reason)
				}
				if *debugOutput {
					enabled, disabled := sortedUseFlags(a.UseFlags)
					if len(enabled) > 0 || len(disabled) > 0 {
						fmt.Printf("           USE: %s\n", strings.Join(append(enabled, disabled...), " "))
					}
				}
			}
			for _, a := range result.Uninstall {
				fmt.Printf("  [%s] %s\n", color.Red(a.Action), a.Atom)
				for _, requester := range result.Install {
					if slices.Contains(requester.BeforeBuildRemovals, resolve.ActionIdentity(a)) {
						fmt.Printf("           Removed before building %s. A failed build leaves this package uninstalled.\n", requester.Atom.CPV())
					}
				}
			}
		}
		printActionTotals(result.Install, downloadSizes, cfg.FetchOnly)
		if compilerPool != nil && !cfg.FetchOnly {
			fmt.Printf("Compiler pool  %d shared slots for cooperating src_compile tools\n", cfg.CompilerJobs)
		}
		for _, line := range renderDebugDecisionLedger(*debugOutput && !*explainOutput, result.DecisionLedger, 10, warningBlockers(result.WarningDiagnostics)...) {
			fmt.Println(line)
		}
		if *showEstimates && !cfg.FetchOnly {
			writePlanEstimates(os.Stdout, result.Install, cfg.Jobs, estimates)
		}
		if schedule != nil {
			writeSchedule(os.Stdout, *schedule)
		}
		if warning := existingIssueWarning(planAuditResult); warning != "" {
			fmt.Fprintln(os.Stdout, warning)
		}
		printResolutionWarnings(os.Stdout, result, cfg.Verbose)
	} else if !jsonMode && result.DeferredUpdates != nil {
		fmt.Fprintln(os.Stderr, result.DeferredUpdates.Summary())
	}
	if *explainOutput {
		for _, line := range renderExplanationLedger(result.DecisionLedger) {
			fmt.Println(line)
		}
	}

	// Keep the reason for a rejected plan next to the refusal, even
	// when a long action list and unrelated warnings precede it.
	printResolutionChoices(os.Stdout, result, cfg)
	if len(result.Conflicts) > 0 {
		if cfg.Quiet {
			for _, c := range result.Conflicts {
				fmt.Fprintf(os.Stderr, "conflict: %s\n", c)
			}
		}
		if !cfg.KeepGoing {
			// --autounmask-write: generate entries before exiting
			if cfg.AutoUnmaskWrite {
				resolve.AutoUnmask(result.Conflicts, *portageConfigRoot)
				resolve.AutoAcceptLicense(result.Conflicts, *portageConfigRoot)
				resolve.AutoUseChanges(result.Conflicts, *portageConfigRoot)
				if !jsonMode {
					fmt.Printf("Auto-unmask entries written to %s/package.unmask/ and %s/package.license/\n", *portageConfigRoot, *portageConfigRoot)
					fmt.Println("Re-run with the same command to continue.")
				}
			}
			if !jsonMode {
				if hint := strictnessHint(cfg, result.Conflicts); hint != "" {
					fmt.Println("\n" + hint)
				}
				fmt.Println("\nCannot proceed with unresolved conflicts.")
			}
			exitAfterRuntimeProfiles(1)
		}
	}
	if !result.Verified && (jsonMode || cfg.Pretend) {
		// --keep-going controls how much diagnostic work the resolver preserves;
		// it must never turn an unresolved, non-executable pretend plan into a
		// successful command result.
		exitAfterRuntimeProfiles(1)
	}

	worldSelections := cfg.WorldSelections
	if len(result.Install) == 0 && len(result.Uninstall) == 0 {
		finish := func() error {
			if !cfg.Pretend && !*preflightOnly {
				if !confirmInstall(os.Stdin, os.Stdout, cfg.Ask) {
					fmt.Println("Aborted.")
					return nil
				}
				if _, err := authorizeInstallExecution(targets, cfg, result, stateSHA256); err != nil {
					return fmt.Errorf("refusing execution: %w", err)
				}
				if err := updateInstallWorld(*worldFile, worldSelections); err != nil {
					return fmt.Errorf("update world selection: %w", err)
				}
			}
			if !cfg.Quiet {
				if len(result.Warnings) != 0 {
					fmt.Println("\nNo package changes planned.")
				} else {
					fmt.Println("\nNothing to do.")
				}
			}
			if cfg.Resume {
				removeNoopResume(*resumeFile, cfg.Pretend, *preflightOnly)
			}
			return nil
		}
		var finishErr error
		if cfg.Resume && !cfg.Pretend && !*preflightOnly {
			finishErr = executor.FinalizeResumeCheckpoint(*resumeFile, resumeSHA256, finish)
		} else {
			finishErr = finish()
		}
		if finishErr != nil {
			fmt.Fprintf(os.Stderr, "arise: %v\n", finishErr)
			os.Exit(1)
		}
		return
	}
	if *preflightOnly {
		if err := planExecutionVerificationError(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			exitAfterRuntimeProfiles(1)
		}
		// A read-only preflight does not require mutation authorization, but when
		// the caller supplies one it must audit the same approval that execution
		// will enforce. Otherwise a stale saved plan can appear to pass preflight
		// and then fail before the real run starts.
		if *approvePlanSHA256 != "" || *approvePlan != "" {
			// Supplying approval to read-only preflight means "audit this
			// digest", not "enable mutation". The live-mutation pairing is
			// enforced only on the execution path below.
			if err := requestedPlanAuthorizationError(*approvePlanSHA256, *approvePlan, *planDir, targets, cfg, result, stateSHA256); err != nil {
				fmt.Fprintf(os.Stderr, "arise: refusing preflight: %v\n", err)
				exitAfterRuntimeProfiles(1)
			}
		}
		rebuildCfg := buildRebuildConfig(repoDir, cfg.Jobs, nil, nil)
		rebuildCfg.ValidateBuildRoots = validateBuildRoots
		applyResumeBuildOptions(rebuildCfg, resumeOptions)
		if filepath.Clean(rebuildCfg.RootDir) == string(filepath.Separator) {
			rebuildCfg.AllowLiveRoot = true
		}
		if err := os.MkdirAll(rebuildCfg.WorkDirBase, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "Preflight could not prepare work directory %s: %v\n", rebuildCfg.WorkDirBase, err)
			exitAfterRuntimeProfiles(1)
		}
		progress := startTerminalProgressWriter("", !cfg.Quiet && !jsonMode, false, false, os.Stderr)
		failures := executor.PreflightAllContext(commandContext, result, *rebuildCfg, progress.preflightStarted)
		if len(failures) > 0 {
			fmt.Fprintf(os.Stderr, "Preflight found %d issue(s) across %d installs and %d blocker removals:\n\n", len(failures), len(result.Install), len(result.Uninstall))
			for _, failure := range failures {
				printCommandError(os.Stderr, failure.ErrorHeading(), failure.Err, *verbose)
			}
			exitAfterRuntimeProfiles(1)
		}
		fmt.Printf("Preflight passed for all %d install actions (recipe/policy only) and %d blocker removals; build tools were not executed and no package state was mutated.\n", len(result.Install), len(result.Uninstall))
		return
	}

	// Pretend is a read-only operation and must work for unprivileged users.
	if cfg.Pretend {
		if !cfg.Quiet {
			fmt.Println("\nPreview complete. No packages were changed.")
		}
		return
	}
	if err := planExecutionVerificationError(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !confirmInstall(os.Stdin, os.Stdout, cfg.Ask) {
		fmt.Println("Aborted.")
		return
	}
	// Close the most obvious approval TOCTOU window: authorization is bound to
	// a fresh fingerprint taken after all interactive/output work and directly
	// before execution. The merge lock and journal provide the mutation-side
	// boundary; a changed package database, policy, recipe, or eclass changes
	// the canonical plan digest and fails closed here.
	stateSHA256, err = authorizeInstallExecution(targets, cfg, result, stateSHA256)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arise: refusing execution: %v\n", err)
		os.Exit(1)
	}
	if cfg.FetchOnly {
		progress := newFetchProgress(!cfg.Quiet, cfg.Verbose, os.Stdout)
		progress.setConcurrent(normalizedFetchJobs(*fetchJobs, len(result.Install)) > 1)
		fetchCfg := buildRebuildConfig(repoDir, cfg.Jobs, nil, nil)
		fetchCfg.Fetcher = &fetch.Fetcher{}
		fetchCfg.FetchProgress = progress.Report
		fetchCfg.OnNotice = func(class, message string) { fmt.Fprintf(os.Stderr, "%s: %s\n", class, message) }
		if err := fetchPlanActions(commandContext, result.Install, fetchCfg, *fetchJobs); err != nil {
			printCommandError(os.Stderr, "arise: fetch-only failed", err, *verbose)
			os.Exit(1)
		}
		if !cfg.Quiet {
			fmt.Println("All source artifacts are present and Manifest-verified.")
		}
		return
	}
	if err := acquirePlannedBinaries(commandContext, remoteArchives, result.Install, cfg.BinpkgDir, resumeOptions); err != nil {
		fmt.Fprintf(os.Stderr, "--getbinpkg: acquire approved binary packages: %v\n", err)
		os.Exit(1)
	}
	{
		// Package transactions remain dependency-ordered by the executor, while
		// the package's build system follows explicit --jobs or configured
		// MAKEOPTS. Serializing every compiler invocation made large canaries look
		// stalled and diverged from the approved Portage configuration.
		executionProgress := startTerminalProgressMode("Executing package transaction...", !cfg.Quiet && !jsonMode, cfg.Jobs <= 1)
		executionProgress.setConcurrent(cfg.Jobs > 1)
		rebuildCfg := buildRebuildConfig(repoDir, cfg.Jobs, nil, nil)
		rebuildCfg.ValidateBuildRoots = validateBuildRoots
		applyResumeBuildOptions(rebuildCfg, resumeOptions)
		rebuildCfg.CompilerPool = compilerPool
		rebuildCfg.Fetcher = &fetch.Fetcher{}
		fetchProgress := newFetchProgress(!cfg.Quiet, cfg.Verbose, os.Stdout)
		// Fetch and package events share one terminal owner. Even a serial
		// package job can have concurrent fetch workers, so disable the separate
		// carriage-return display and route complete lines through that owner.
		fetchProgress.setConcurrent(true)
		fetchProgress.line = executionProgress.message
		rebuildCfg.FetchProgress = fetchProgress.Report
		if filepath.Clean(rebuildCfg.RootDir) == string(filepath.Separator) {
			rebuildCfg.AllowLiveRoot = true
		}
		var mutationDiagnostics bytes.Buffer
		mutationGuard := &packageMutationGuard{
			vdbDir: *vdbDir, worldPath: *worldFile, configRoot: *portageConfigRoot,
			actions: result.Install, snapshot: executionState, audit: planAudit, output: &mutationDiagnostics,
			validateBuildRoots: validateBuildRoots,
			onRevalidate:       func() { executionProgress.message(">>> Installed state changed; remaining package plan revalidated") },
		}
		rebuildCfg.OnSavedConfig = mutationGuard.savedConfig
		compatLog, logErr := openPackageExecutionLog(*emergeLog, cfg.BuildPkgOnly)
		if logErr != nil {
			executionProgress.stopAndClear()
			fmt.Fprintf(os.Stderr, "arise: open Portage-compatible merge log: %v\n", logErr)
			os.Exit(1)
		}
		execCtx, cancelExecution := context.WithCancel(commandContext)
		defer cancelExecution()
		var liveEstimate *executionEstimate
		if *showEstimates && !cfg.Quiet {
			liveEstimate = newExecutionEstimate(result.Install, len(result.Install)+len(result.Uninstall), cfg.Jobs, estimates, time.Now())
		}
		stopEstimate := watchExecutionEstimate(executionProgress, liveEstimate)
		defer stopEstimate()
		var completedActions atomic.Int64
		initialStatus := fmt.Sprintf("%s 0 of %d complete", colorExecutionStage("Jobs:"), len(result.Install)+len(result.Uninstall))
		if load := currentLoadAverages(); load != "" {
			initialStatus += "    Load avg: " + load
		}
		executionProgress.setStatus(initialStatus)
		if liveEstimate != nil {
			executionProgress.setStatus(liveEstimate.status(time.Now()))
		}
		var prepareMutation func(context.Context) error
		var publishedRecoverySet string
		var firstSet string
		if filepath.Clean(rebuildCfg.RootDir) == string(filepath.Separator) {
			store := filepath.Join(rebuildCfg.PackageDir, ".arise-recovery")
			previousID := resumeOptions.RecoverySetID
			if previousID != "" {
				// A checkpoint can precede the first mutation and its capture.
				path := filepath.Join(store, "sets", previousID)
				if _, err := os.Lstat(path); os.IsNotExist(err) {
					previousID = ""
					resumeOptions.RecoverySetID = ""
				} else {
					firstSet = path
				}
			}
			recoveryActions := append(append([]resolve.PkgAction(nil), result.Install...), result.Uninstall...)
			recoveryPackages := recoveryPackagesForActions(*vdbDir, recoveryActions)
			if len(recoveryPackages) > 0 {
				recoverySetID, idErr := recoveryset.NewID()
				if idErr != nil {
					stopEstimate()
					executionProgress.stopAndClear()
					fmt.Fprintf(os.Stderr, "arise: initialize recovery set: %v\n", idErr)
					os.Exit(1)
				}
				if previousID == "" {
					resumeOptions.RecoverySetID = recoverySetID
				}
				planSHA256 := canonicalPlanSHA256(targets, cfg, result, stateSHA256)
				prepareMutation = func(ctx context.Context) error {
					configurationFingerprint, err := binpkg.FingerprintConfiguration(*portageConfigRoot)
					if err != nil {
						return fmt.Errorf("fingerprint Portage configuration: %w", err)
					}
					var sourceInputs []binpkg.FingerprintInput
					for _, action := range result.Install {
						if action.Atom == nil || action.RepositoryPath == "" {
							continue
						}
						sourceInputs = append(sourceInputs, binpkg.SelectedSourceInputs(action.Repository, action.RepositoryPath, action.Atom.CP())...)
					}
					repositoryFingerprint, err := binpkg.FingerprintSelectedSourceClosure(sourceInputs)
					if err != nil {
						return fmt.Errorf("fingerprint selected repository sources: %w", err)
					}
					var decisions []recoveryset.ReuseDecision
					path, err := recoveryset.Publish(ctx, recoveryset.Request{
						OnCaptureStart: executionProgress.backupStarted,
						ReportReuse:    func(d recoveryset.ReuseDecision) { decisions = append(decisions, d) },
						Directory:      store, ReuseSetID: previousID,
						VDBDir: *vdbDir, Additions: plannedAdditions(result.Install),
						SetID: recoverySetID, OperationID: recoverySetID, PlanSHA256: planSHA256,
						RootDir: rebuildCfg.RootDir, Packages: recoveryPackages,
						ConfigurationFingerprint: configurationFingerprint,
						RepositoryFingerprint:    repositoryFingerprint,
					})
					if err != nil {
						return err
					}
					publishedRecoverySet = path
					reportRecoverySet(executionProgress, path, result.Install)
					reportArchiveReuse(executionProgress, decisions, *verbose)
					return nil
				}
			}
		}
		if firstSet != "" {
			executionProgress.message(">>> Original recovery set for this resume: " + firstSet)
		}
		var processesBefore map[int]restartneeded.Process
		if filepath.Clean(rebuildCfg.RootDir) == string(filepath.Separator) {
			processesBefore = restartneeded.Snapshot("/proc")
		}
		executionResumePath := *resumeFile
		var bookkeepingErr error
		history := beginInstallHistory(cfg, len(result.Install)+len(result.Uninstall))
		executionErr := executor.Execute(execCtx, result, executor.Config{
			WorldSelections: worldSelections,
			Resume:          cfg.Resume,
			ResumeSHA256:    resumeSHA256,
			ResumeOptions:   resumeOptions,
			OnResumePath: func(path string) {
				executionResumePath = path
				executionProgress.message(fmt.Sprintf(">>> Existing progress preserved. This transaction uses: %s (use --resume-file with this path if interrupted)", path))
			},
			FinishTransaction: func() error {
				if cfg.BuildPkgOnly {
					return nil
				}
				if err := updateInstallWorld(*worldFile, worldSelections); err != nil {
					bookkeepingErr = fmt.Errorf("packages committed but world selection failed: %w", err)
					return bookkeepingErr
				}
				return nil
			},
			ReadyRank:       cfg.ReadyRank,
			Resources:       cfg.Resources,
			OnBuildUsage:    usageRecorder(cfg.SmartJobs, rootDir, executionProgress),
			OnActionCompile: history.RecordCompile,
			Rebuild:         *rebuildCfg, ResumePath: *resumeFile,
			Jobs: cfg.Jobs, LoadAverage: cfg.LoadAverage, TmpdirRequireFreeGB: resumeOptions.SpaceReserve,
			ValidateLocked: mutationGuard.validate, RecordLockedMutation: mutationGuard.record, PrepareMutation: prepareMutation,
			OnPreflightStart: executionProgress.preflightStarted,
			OnSpaceWait: func(path string, available, required uint64) {
				executionProgress.message(fmt.Sprintf("%s %s has insufficient free space; package parallelism reduced (free: %s, required: %s)", colorExecutionStage("Warning:"), path, formatSize(int64(available)), formatSize(int64(required))))
			},
			OnActionStart: func(index, total int, action resolve.PkgAction) {
				liveEstimate.start(action, time.Now())
				if liveEstimate != nil {
					executionProgress.setStatus(liveEstimate.status(time.Now()))
				}
				label := "Building package"
				if action.Action == "uninstall" {
					label = "Removing blocker"
				}
				message := fmt.Sprintf("%s (%d of %d) %s", label, index, total, colorActionAtom(action))
				if *showEstimates && action.Action != "uninstall" {
					if estimate, ok := estimates.forAction(action); ok {
						message += " (estimated " + formatEstimate(estimate) + ")"
					}
				}
				message = colorExecutionStage(label) + strings.TrimPrefix(message, label)
				if executionProgress.enabled {
					executionProgress.setLabel(message)
				} else {
					executionProgress.milestone(message)
				}
				history.Package(index, action.Action, action.Atom.CPV(), false)
				if compatLog.event(false, index, total, action) != nil {
					cancelExecution()
				}
			},
			OnActionInstall: func(index, total int, action resolve.PkgAction) {
				executionProgress.milestone(fmt.Sprintf("%s (%d of %d) %s", colorExecutionStage("Installing into staging area"), index, total, colorActionAtom(action)))
			},
			OnActionStage: func(index, total int, action resolve.PkgAction, stage string) {
				label := packageStageLabel(stage)
				if label != "" {
					label = fmt.Sprintf("%s (%d of %d) %s", colorExecutionStage(label), index, total, colorActionAtom(action))
				}
				executionProgress.stage(label, "")
			},
			OnActionProgress: func(index, total int, action resolve.PkgAction, stage string, current, stageTotal int) {
				if !executionProgress.hidden && stage == "merge" && stageTotal > 0 {
					executionProgress.setProgress(formatInstallProgress(index, total, action, current, stageTotal), current, stageTotal)
				}
			},
			OnActionNotice: func(index, total int, action resolve.PkgAction, class, message string) {
				executionProgress.notice(class, message)
			},
			OnActionFollowUpError: func(index, total int, action resolve.PkgAction, err error) {
				var message bytes.Buffer
				printExecutionErrorWithOptions(&message, err, *verbose)
				executionProgress.message(strings.TrimSpace(message.String()))
			},
			OnActionComplete: func(index, total int, action resolve.PkgAction) {
				mutationGuard.complete(action)
				recordCommittedAddition(executionProgress, action, firstSet, publishedRecoverySet)
				liveEstimate.complete(action)
				completed := completedActions.Add(1)
				status := fmt.Sprintf("%s %d of %d complete", colorExecutionStage("Jobs:"), completed, total)
				if liveEstimate != nil {
					status = liveEstimate.status(time.Now())
				} else if load := currentLoadAverages(); load != "" {
					status += "    Load avg: " + load
				}
				executionProgress.stage(fmt.Sprintf("%s (%d of %d) %s", colorExecutionStage("Completed package"), index, total, colorActionAtom(action)), status)
				history.CompleteMerge(index, action.Action, action.Atom.CPV(), action.MergeType, action.Repository)
				if compatLog.event(true, index, total, action) != nil {
					cancelExecution()
				}
			},
		})
		stopEstimate()
		executionProgress.stop()
		mutationDiagnostics.WriteTo(os.Stderr)
		executionErr = finishExecutionLog(compatLog, executionErr)
		finishHistory(history, executionErr)
		if publishedRecoverySet != "" {
			if statusErr := markRecoverySetOutcome(publishedRecoverySet, executionErr); statusErr != nil {
				executionProgress.message(" * warning: recovery set remains conservatively active: " + statusErr.Error())
			}
		}
		recordWorldUpdate(executionErr, targets, cfg, result, mutationGuard, nodes)
		// Report this even when a later package failed: an earlier transaction may
		// already have committed a replacement executable used by a critical
		// daemon. The operator must see this before deciding whether to resume.
		if processesBefore != nil {
			if warning := restartneeded.Warning(restartneeded.NewlyDeleted(processesBefore, restartneeded.Snapshot("/proc")), *verbose); warning != "" {
				fmt.Fprint(os.Stderr, warning)
			}
		}
		if executionErr != nil {
			if bookkeepingErr != nil {
				printCommandError(os.Stderr, "arise: package transaction bookkeeping failed", &merge.PostCommitError{Err: executionErr}, *verbose)
				os.Exit(1)
			}
			if executor.OnlyCanceled(executionErr) {
				printExecutionInterrupted(os.Stderr, executionResumePath)
				os.Exit(130)
			}
			printExecutionErrorWithOptions(os.Stderr, executionErr, *verbose)
			os.Exit(1)
		}
		if cfg.BuildPkgOnly {
			printSuccessfulExecution(os.Stdout, cfg, rebuildCfg, repoDir)
			return
		}
		printSuccessfulExecution(os.Stdout, cfg, rebuildCfg, repoDir)
		return
	}

}

func printResolutionWarnings(writer io.Writer, result *resolve.ResolveResult, verbose bool) {
	if result.DeferredUpdates != nil {
		fmt.Fprintln(writer, "Run arise rescue cycles for a read-only rehearsal of a staged update.")
	}
	if verbose && result.DeferredUpdates != nil {
		fmt.Fprintln(writer, "\nWhy the full update failed")
		for _, reason := range result.DeferredUpdates.Reasons {
			fmt.Fprintf(writer, "  %s\n", reason)
		}
	}
	displayWarnings := warningsForDisplay(result.Warnings, verbose)
	if len(displayWarnings) == 0 {
		return
	}
	fmt.Fprintln(writer, "\nWarnings:")
	advised := make(map[string]bool)
	for _, warning := range displayWarnings {
		details := warningDiagnostics(result.WarningDiagnostics, warning)
		if len(details) == 0 {
			fmt.Fprintf(writer, "  %s\n", warning)
			continue
		}
		for index, detail := range details {
			summary := ""
			if index == 0 {
				summary = detail.Message
				if summary == "" {
					summary = warning
				}
			}
			diagnostic.Render(writer, diagnostic.SourceSpan{
				Summary: summary, Source: detail.Source, Start: detail.Start,
				End: detail.End, Annotation: detail.Annotation,
			})
			if detail.Blocker == "" || advised[detail.Blocker] {
				continue
			}
			advised[detail.Blocker] = true
			fmt.Fprintf(writer, "    inspect dependent versions: arise search --exact --versions %s\n", detail.Blocker)
			if detail.BlockerCPV != "" {
				fmt.Fprintf(writer, "    if no longer needed: arise --pretend uninstall =%s\n", detail.BlockerCPV)
			}
		}
	}
}

func colorExecutionStage(label string) string {
	return color.PortageGreen(">>>") + " " + color.Bold(label)
}

func packageStageLabel(stage string) string {
	switch stage {
	case "validate":
		return "Validating package contents"
	case "merge":
		return "Preparing package merge"
	case "sync":
		return "Syncing package contents"
	case "commit":
		return "Committing package transaction"
	case "finalize":
		return "Finalizing package"
	default:
		return ""
	}
}

func renderResolverDiagnostics(enabled bool, timings planTimings, metrics resolve.ResolveMetrics) []string {
	if !enabled {
		return nil
	}
	return []string{
		fmt.Sprintf("  Stages: index %.3f s, state %.3f s, graph %.3f s, solver %.3f s",
			timings.Index.Seconds(), timings.State.Seconds(), timings.Graph.Seconds(), timings.Solver.Seconds()),
		fmt.Sprintf("  Solver: search %.3f s, direct-refresh %.3f s, complete-graph %.3f s, verification %.3f s, sort %.3f s",
			metrics.Search.Seconds(), metrics.DirectUpdateRefresh.Seconds(), metrics.CompleteGraph.Seconds(), metrics.Verification.Seconds(), metrics.Sort.Seconds()),
	}
}

func renderDecisionLedger(ledger resolve.DecisionLedger, detailLimit int, focusPackages ...string) []string {
	counts := map[string]int{}
	for _, record := range ledger.Records {
		counts[record.Outcome]++
	}
	summary := fmt.Sprintf(
		"Decision ledger: %d selected, %d retained, %d rejected, %d skipped",
		counts[resolve.DecisionSelected], counts[resolve.DecisionRetained],
		counts[resolve.DecisionRejected], counts[resolve.DecisionSkipped],
	)
	if ledger.OmittedRecords > 0 {
		summary += fmt.Sprintf(", %d omitted by bounds", ledger.OmittedRecords)
	}
	lines := []string{summary}
	if detailLimit <= 0 {
		return lines
	}
	records := append([]resolve.CandidateDecision(nil), ledger.Records...)
	sort.SliceStable(records, func(i, j int) bool {
		left := decisionMatchesAnyPackage(records[i], focusPackages)
		right := decisionMatchesAnyPackage(records[j], focusPackages)
		return left && !right
	})
	details := 0
	for _, record := range records {
		if record.Outcome == resolve.DecisionSelected || record.Outcome == resolve.DecisionRetained {
			continue
		}
		lines = append(lines, fmt.Sprintf("  %s %s: %s", record.Outcome, record.CPV, strings.Join(record.Reasons, "; ")))
		details++
		if details == detailLimit {
			break
		}
	}
	return lines
}

func renderDebugDecisionLedger(enabled bool, ledger resolve.DecisionLedger, detailLimit int, focusPackages ...string) []string {
	if !enabled {
		return nil
	}
	return renderDecisionLedger(ledger, detailLimit, focusPackages...)
}

func renderExplanationLedger(ledger resolve.DecisionLedger) []string {
	lines := renderDecisionLedger(ledger, 0)
	for _, record := range ledger.Records {
		reasons := strings.Join(record.Reasons, "; ")
		if reasons == "" {
			reasons = "no resolver reason recorded"
		}
		line := fmt.Sprintf("  %s %s:%s::%s — %s", record.Outcome, record.CPV, record.Slot, record.Repository, reasons)
		if len(record.Requirements) != 0 {
			line += " [requires: " + strings.Join(record.Requirements, ", ") + "]"
		}
		lines = append(lines, line)
	}
	return lines
}

func warningBlockers(diagnostics []resolve.WarningDiagnostic) []string {
	var blockers []string
	for _, detail := range diagnostics {
		if detail.Blocker != "" {
			blockers = append(blockers, detail.Blocker)
		}
	}
	sort.Strings(blockers)
	return blockers
}

func decisionMatchesAnyPackage(record resolve.CandidateDecision, packages []string) bool {
	parsed, err := atom.Parse(record.CPV)
	if err != nil {
		return false
	}
	for _, cp := range packages {
		if parsed.CP() == cp {
			return true
		}
	}
	return false
}

func markRecoverySetOutcome(path string, operationErr error) error {
	if operationErr != nil {
		return recoveryset.MarkStatus(path, recoveryset.StatusFailed, operationErr.Error())
	}
	return recoveryset.MarkStatus(path, recoveryset.StatusPendingVerification, "")
}

func formatInstallProgress(index, total int, action resolve.PkgAction, current, stageTotal int) string {
	return fmt.Sprintf(
		">>> Installing package contents: %d/%d entries (%.0f%%) (%d of %d) %s",
		current,
		stageTotal,
		100*float64(current)/float64(stageTotal),
		index,
		total,
		colorActionAtom(action),
	)
}

func targetsNeedCompleteGraph(targets []string) bool {
	for _, target := range targets {
		if target == "@world" || target == "@system" {
			return true
		}
	}
	return false
}

func currentLoadAverages() string {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return ""
	}
	return strings.Join(fields[:3], ", ")
}

func actionIsDowngrade(action resolve.PkgAction) bool {
	if action.InstalledVersion == "" || action.Atom == nil || action.Atom.Version == nil {
		return false
	}
	installed, err := atom.ParseVersion(action.InstalledVersion)
	return err == nil && action.Atom.Version.Compare(installed) < 0
}

func portageActionHeader(action resolve.PkgAction, fetchOnly bool) string {
	if fetchOnly {
		return "[" + color.Green("fetch") + "]"
	}
	kind := "ebuild"
	if action.MergeType == "binary" {
		kind = "binary"
	}
	coloredKind := color.PortageDarkGreen(kind)
	if kind == "binary" {
		coloredKind = color.PortagePurple(kind)
	}
	attributes := []string{" ", " ", " ", " ", " ", " ", " "}
	if action.Interactive() {
		attributes[0] = color.PortageYellow("I")
	}
	switch action.Action {
	case "install":
		attributes[1] = color.PortageGreen("N")
		if action.NewSlot {
			attributes[2] = color.PortageGreen("S")
		}
	case "reinstall":
		attributes[2] = color.PortageYellow("R")
	case "update":
		if actionIsDowngrade(action) {
			attributes[5] = color.PortageBlue("D")
		} else {
			attributes[4] = color.PortageTurquoise("U")
		}
	}
	return fmt.Sprintf("[%s %s]", coloredKind, strings.Join(attributes, ""))
}

func portagePreviousIdentity(action resolve.PkgAction) string {
	if action.InstalledVersion == "" {
		return ""
	}
	identity := action.InstalledVersion
	if action.InstalledSlot != "" {
		identity += ":" + action.InstalledSlot
		if action.InstalledSubslot != "" && action.InstalledSubslot != action.InstalledSlot {
			identity += "/" + action.InstalledSubslot
		}
	}
	if action.InstalledRepository != "" {
		identity += "::" + action.InstalledRepository
	}
	if action.AlsoReplacesSlot != "" && action.Atom != nil && action.Atom.Version != nil {
		identity += " " + action.Atom.Version.Raw + ":" + action.AlsoReplacesSlot
	}
	return identity
}

func portageUseDisplay(action resolve.PkgAction) string {
	type useBucket struct{ enabled, disabled, removed []string }
	currentIUse := make(map[string]bool)
	for _, raw := range strings.Fields(action.IUse) {
		flag := strings.TrimLeft(raw, "+-")
		if flag != "" {
			currentIUse[flag] = true
		}
	}
	all := make(map[string]bool, len(currentIUse)+len(action.InstalledIUseFlags))
	for flag := range currentIUse {
		all[flag] = true
	}
	for flag := range action.InstalledIUseFlags {
		all[flag] = true
	}
	flags := make([]string, 0, len(all))
	for flag := range all {
		flags = append(flags, flag)
	}
	sort.Strings(flags)
	hidden := make(map[string]bool, len(action.UseExpandHidden))
	for _, name := range action.UseExpandHidden {
		hidden[strings.ToLower(name)] = true
	}
	expandGroups := append([]string(nil), action.UseExpand...)
	expandGroups = append(expandGroups, action.UseExpandImplicit...)
	buckets := map[string]*useBucket{"USE": {}}
	groupFlag := func(flag string) (string, string) {
		for _, name := range expandGroups {
			prefix := strings.ToLower(name) + "_"
			if strings.HasPrefix(flag, prefix) {
				return name, strings.TrimPrefix(flag, prefix)
			}
		}
		return "USE", flag
	}
	for _, flag := range flags {
		group, displayFlag := groupFlag(flag)
		if hidden[strings.ToLower(group)] {
			continue
		}
		bucket := buckets[group]
		if bucket == nil {
			bucket = &useBucket{}
			buckets[group] = bucket
		}
		currentDomain := currentIUse[flag]
		oldDomain := action.InstalledIUseFlags[flag]
		current := action.UseFlags[flag]
		old := action.InstalledUseFlags[flag]
		forced := action.ForcedUseFlags[flag] || action.MaskedUseFlags[flag]
		if !currentDomain {
			marker := color.PortageYellow("-"+displayFlag) + "%"
			if old {
				marker += "*"
			}
			bucket.removed = append(bucket.removed, "("+marker+")")
			continue
		}
		var marker string
		if current {
			switch {
			case action.InstalledVersion == "" || oldDomain && old:
				marker = color.PortageRed(displayFlag)
			case !oldDomain:
				marker = color.PortageYellow(displayFlag) + "%*"
			default:
				marker = color.PortageGreen(displayFlag) + "*"
			}
		} else {
			switch {
			case action.InstalledVersion == "" || oldDomain && !old:
				marker = color.PortageBlue("-" + displayFlag)
			case !oldDomain:
				marker = color.PortageYellow("-" + displayFlag)
				if !forced {
					marker += "%"
				}
			default:
				marker = color.PortageGreen("-"+displayFlag) + "*"
			}
		}
		if forced {
			marker = "(" + marker + ")"
		}
		if current {
			bucket.enabled = append(bucket.enabled, marker)
		} else {
			bucket.disabled = append(bucket.disabled, marker)
		}
	}
	groups := make([]string, 0, len(buckets))
	for name := range buckets {
		if name != "USE" {
			groups = append(groups, name)
		}
	}
	sort.Strings(groups)
	groups = append([]string{"USE"}, groups...)
	var displays []string
	for _, name := range groups {
		bucket := buckets[name]
		values := append(append(append([]string(nil), bucket.enabled...), bucket.disabled...), bucket.removed...)
		if len(values) != 0 {
			displays = append(displays, name+`="`+strings.Join(values, " ")+`"`)
		}
	}
	return strings.Join(displays, " ")
}

func portageUseDisplayForVerbosity(action resolve.PkgAction, verbose bool) string {
	if !verbose {
		return ""
	}
	return portageUseDisplay(action)
}

func printExecutionInterrupted(w io.Writer, checkpoint string) {
	fmt.Fprintln(w, "arise: interrupted by user")
	_, err := os.Stat(checkpoint)
	switch {
	case checkpoint == "" || errors.Is(err, os.ErrNotExist):
		fmt.Fprintln(w, "  No checkpoint was found for this operation. Rerun the original command with --pretend to review the remaining plan.")
	case err != nil:
		fmt.Fprintf(w, "  Could not inspect the resume checkpoint: %v\n", err)
	default:
		fmt.Fprintf(w, "  A checkpoint exists at %q. Inspect it with 'arise --resume --preflight-only' using that --resume-file.\n", checkpoint)
	}
}

func printResumeLoadError(w io.Writer, path string, err error) {
	fmt.Fprintf(w, "arise: could not resume from %q: %v\n", path, err)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(w, "  Use --resume-file if the earlier transaction reported a different checkpoint. Otherwise rerun the original command with --pretend to review a fresh plan.")
		return
	}
	fmt.Fprintln(w, "  Inspect this checkpoint with 'arise maintain resume --check' using the same --resume-file before continuing.")
}

func warningsForDisplay(warnings []string, verbose bool) []string {
	visible := make([]string, 0, len(warnings))
	seen := make(map[string]bool, len(warnings))
	for _, warning := range warnings {
		if strings.HasPrefix(warning, "circular dependency: ") {
			continue
		}
		if seen[warning] {
			continue
		}
		seen[warning] = true
		visible = append(visible, warning)
	}
	return visible
}

func warningDiagnostics(details []resolve.WarningDiagnostic, summary string) []resolve.WarningDiagnostic {
	var result []resolve.WarningDiagnostic
	for _, detail := range details {
		if detail.Summary == summary {
			result = append(result, detail)
		}
	}
	return result
}

func printExecutionError(w io.Writer, err error) {
	printExecutionErrorWithOptions(w, err, false)
}

func executionErrorDetails(err error, technical bool) ([]string, string) {
	const maxDetails = 10
	details := make([]string, 0, maxDetails)
	durableLog := ""
	for err != nil {
		message := err.Error()
		cause := errors.Unwrap(err)
		if cause != nil {
			if before, after, ok := strings.Cut(message, cause.Error()); ok {
				before = strings.TrimRight(before, ":; ")
				after = strings.TrimLeft(after, ":; ")
				message = before
				if before != "" && after != "" {
					message += ": "
				}
				message += after
			}
			if !technical {
				message = strings.TrimPrefix(strings.TrimPrefix(message, "executor: "), "rebuild: ")
			}
		}
		if start := strings.LastIndex(message, "(durable log: "); start >= 0 {
			if end := strings.Index(message[start:], ")"); end >= 0 {
				durableLog = strings.TrimSpace(message[start+len("(durable log:") : start+end])
				message = message[:start] + message[start+end+1:]
			}
		}
		message = strings.Trim(message, ":; \t\r\n")
		lines := strings.Split(message, "\n")
		selected := executionDiagnosticLines(lines)
		for _, rawLine := range selected {
			line := strings.TrimSpace(rawLine)
			if line == "" || len(details) >= maxDetails {
				continue
			}
			details = append(details, line)
		}
		err = cause
	}
	return details, durableLog
}

func executionStorageHint(err error) string {
	for current := err; current != nil; current = errors.Unwrap(current) {
		message := strings.ToLower(current.Error())
		if strings.Contains(message, "no space left on device") || strings.Contains(message, "disk quota exceeded") {
			return "Temporary build storage is full. Free space in PORTAGE_TMPDIR (normally /var/tmp/arise), then retry."
		}
	}
	return ""
}

func executionDiagnosticLines(lines []string) []string {
	if len(lines) <= 4 {
		return lines
	}
	signals := []string{
		"error:", " error ", "failed", "failure", "cannot ", "can't ",
		"permission denied", "undefined reference", "no rule to make target",
		"not found", "no such file", "no space left on device",
		"disk quota exceeded", "fatal:", "segmentation fault",
	}
	selected := make(map[int]bool)
	for index, line := range lines {
		lower := " " + strings.ToLower(line) + " "
		for _, signal := range signals {
			if !strings.Contains(lower, signal) {
				continue
			}
			for contextIndex := max(0, index-1); contextIndex <= min(len(lines)-1, index+1); contextIndex++ {
				selected[contextIndex] = true
			}
			break
		}
	}
	if len(selected) == 0 {
		return append([]string{lines[0]}, lines[len(lines)-3:]...)
	}
	result := make([]string, 0, min(6, len(selected)))
	for index, line := range lines {
		if selected[index] {
			result = append(result, line)
			if len(result) == 6 {
				break
			}
		}
	}
	return result
}

func executionActionLabel(action resolve.PkgAction) string {
	if action.Atom == nil {
		return "<nil>"
	}
	label := action.Atom.CP()
	if action.Atom.Version != nil && action.Atom.Version.Raw != "" {
		label += "-" + action.Atom.Version.Raw
	}
	if action.Repository != "" {
		label += "::" + action.Repository
	}
	return label
}

func planHeading(result *resolve.ResolveResult, fetchOnly bool) string {
	conflicts := reportCount(len(result.Conflicts), "conflict")
	if fetchOnly {
		word := "packages"
		if len(result.Install) == 1 {
			word = "package"
		}
		return fmt.Sprintf("Fetch plan (%d %s, %s, backtrack %d):",
			len(result.Install), word, conflicts, result.BacktrackLevel)
	}
	return fmt.Sprintf("Proposed actions (%d install, %d uninstall, %s, backtrack %d):",
		len(result.Install), len(result.Uninstall), conflicts, result.BacktrackLevel)
}

func displayedActionLabel(action string, fetchOnly bool) string {
	if fetchOnly {
		return "[fetch]"
	}
	return actionLabel(action)
}

func planExecutionVerificationError(result *resolve.ResolveResult) error {
	if result == nil {
		return fmt.Errorf("arise: refusing execution: no resolved plan")
	}
	if !result.Verified {
		status := result.Verification
		if status == "" {
			status = resolve.VerificationIncomplete
		}
		return fmt.Errorf("arise: refusing execution: plan did not pass whole-state verification (%s)", status)
	}
	return nil
}

func fetchPlanActions(ctx context.Context, actions []resolve.PkgAction, cfg *rebuild.RebuildConfig, jobs int) error {
	if cfg == nil || cfg.Fetcher == nil {
		return fmt.Errorf("fetch-only: nil fetcher")
	}
	jobs = normalizedFetchJobs(jobs, len(actions))
	errs := make([]error, len(actions))
	indices := make(chan int)
	var workers sync.WaitGroup
	for worker := 0; worker < jobs; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range indices {
				errs[index] = fetchPlanAction(ctx, actions[index], cfg)
			}
		}()
	}
	for index := range actions {
		select {
		case <-ctx.Done():
			close(indices)
			workers.Wait()
			return ctx.Err()
		case indices <- index:
		}
	}
	close(indices)
	workers.Wait()
	// Run one diagnostic phase per restricted package in plan order,
	// after all permitted files have been fetched.
	for i, err := range errs {
		var manual *fetch.ManualFetchRequiredError
		if cfg.PhaseProtocol && errors.As(err, &manual) && ctx.Err() == nil {
			if phaseErr := executor.PackageNofetch(ctx, actions[i], *cfg); phaseErr != nil {
				errs[i] = errors.Join(err, fmt.Errorf("%s pkg_nofetch: %w", executionActionLabel(actions[i]), phaseErr))
			}
		}
	}
	return errors.Join(errs...)
}

func normalizedFetchJobs(jobs, actions int) int {
	if jobs < 1 {
		jobs = 1
	}
	if actions > 0 && jobs > actions {
		return actions
	}
	return jobs
}

func fetchPlanAction(ctx context.Context, action resolve.PkgAction, cfg *rebuild.RebuildConfig) error {
	if action.Atom == nil || action.RepositoryPath == "" {
		return fmt.Errorf("fetch-only: source action lacks package or repository identity")
	}
	if action.MergeType == "binary" {
		return fmt.Errorf("fetch-only: binary acquisition for %s is not implemented", action.Atom)
	}
	if strings.TrimSpace(action.SrcURI) == "" {
		return nil
	}
	manifest := filepath.Join(action.RepositoryPath, action.Atom.Category, action.Atom.Package, "Manifest")
	mirrorGroups, err := fetch.RepositoryMirrors(action.RepositoryPath, action.Repository, cfg.Repositories)
	if err != nil {
		return fmt.Errorf("%s: %w", action.Atom, err)
	}
	config := fetch.FetchConfig{EAPI: action.EAPI, DistfilesDir: cfg.DistfilesDir, GentooMirrors: cfg.GentooMirrors, MirrorGroups: mirrorGroups, Progress: cfg.FetchProgress}
	use := rebuild.UseFlagsWithArch(action.UseFlags, cfg.Arch)
	restrict, err := depstring.EvaluatePolicyExpression(action.Restrict, use)
	if err != nil {
		return fmt.Errorf("%s: evaluate RESTRICT for fetch: %w", action.Atom, err)
	}
	config.ApplyRestrictions(restrict)
	if _, err := cfg.Fetcher.AcquireManifest(ctx, manifest, action.SrcURI, use, config); err != nil {
		return &executor.ActionError{Package: executionActionLabel(action), Err: err}
	}
	return nil
}

func sortedUseFlags(flags map[string]bool) ([]string, []string) {
	var enabled, disabled []string
	for flag, value := range flags {
		if value {
			enabled = append(enabled, "+"+flag)
		} else {
			disabled = append(disabled, "-"+flag)
		}
	}
	sort.Strings(enabled)
	sort.Strings(disabled)
	return enabled, disabled
}

func planActionDownloadSizes(actions []resolve.PkgAction, distdir string, verbose bool, binarySizes map[string]int64) map[string]int64 {
	var sizer distfiles.DownloadSizer
	sizes := make(map[string]int64, len(actions))
	for _, action := range actions {
		if action.Atom == nil {
			continue
		}
		if action.MergeType == "binary" {
			if size, known := binarySizes[action.BinaryPath]; action.RemoteBinary && known {
				sizes[resolve.ActionIdentity(action)] = size
			}
			continue
		}
		size, err := sizer.EstimateSize(action.RepositoryPath, action.Atom.Category, action.Atom.Package, action.SrcURI, distdir, action.UseFlags)
		if err != nil {
			if verbose {
				fmt.Fprintf(os.Stderr, "totals: %s: %v\n", action.Atom.CP(), err)
			}
			continue
		}
		sizes[resolve.ActionIdentity(action)] = size
	}
	return sizes
}

func printActionTotals(actions []resolve.PkgAction, downloadSizes map[string]int64, fetchOnly bool) {
	counts := make(map[string]int)
	repairs := 0
	var downloadBytes int64
	for _, action := range actions {
		kind := action.Action
		switch {
		case kind == "update" && actionIsDowngrade(action):
			kind = "downgrade"
		case kind == "install" && action.NewSlot:
			kind = "slot"
		case hasIncompatibleBuildMarker(action):
			repairs++
		}
		counts[kind]++
		if !fetchOnly && action.Interactive() {
			counts["interactive"]++
		}
		downloadBytes += downloadSizes[resolve.ActionIdentity(action)]
	}
	packageWord := "packages"
	if len(actions) == 1 {
		packageWord = "package"
	}
	var details []string
	for _, entry := range []struct{ action, singular, plural string }{
		{"install", "new", "new"},
		{"update", "upgrade", "upgrades"},
		{"downgrade", "downgrade", "downgrades"},
		{"slot", "in a new slot", "in new slots"},
		{"reinstall", "reinstall", "reinstalls"},
		{"interactive", "interactive", "interactive"},
	} {
		if count := counts[entry.action]; count > 0 {
			label := entry.plural
			if count == 1 {
				label = entry.singular
			}
			details = append(details, fmt.Sprintf("%d %s", count, label))
		}
	}
	fmt.Printf("Total: %d %s", len(actions), packageWord)
	if fetchOnly {
		fmt.Print(" to fetch")
	} else if len(details) > 0 {
		fmt.Printf(" (%s)", strings.Join(details, ", "))
	}
	fmt.Printf(", Size of downloads: %s KiB\n", formatInteger((downloadBytes+1023)/1024))
	if !fetchOnly && repairs > 0 {
		if counts["reinstall"] == 1 {
			fmt.Print("This reinstall replaces a package built by an incompatible Arise worker.")
		} else {
			fmt.Printf("%d of %d reinstalls replace packages built by incompatible Arise workers.", repairs, counts["reinstall"])
		}
		fmt.Println(" Older workers could skip patches or install steps.")
	}
}

func formatInteger(value int64) string {
	raw := strconv.FormatInt(value, 10)
	for index := len(raw) - 3; index > 0; index -= 3 {
		raw = raw[:index] + "," + raw[index:]
	}
	return raw
}

func printSuccessfulExecution(writer io.Writer, cfg resolve.ResolveConfig, rebuildCfg *rebuild.RebuildConfig, repoDir string) {
	if cfg.Quiet {
		return
	}
	if cfg.BuildPkgOnly {
		fmt.Fprintln(writer, "All binary packages built successfully.")
		return
	}
	printPostTransactionSummary(writer, rebuildCfg.RootDir, rebuildCfg.VdbDir, repoDir, rebuildCfg.PortageConfig)
	fmt.Fprintln(writer, "All package transactions committed successfully.")
}

func hasIncompatibleBuildMarker(action resolve.PkgAction) bool {
	abi := action.InstalledPhaseEnvABI
	return action.Action == "reinstall" && abi != "" && !portage.PhaseEnvironmentABICompatible(abi)
}

// Preserve the original target reason for selection and world bookkeeping.
func displayedActionReason(action resolve.PkgAction) string {
	if !hasIncompatibleBuildMarker(action) {
		return action.Reason
	}
	detail := fmt.Sprintf("Arise phase environment ABI %q differs from %s", action.InstalledPhaseEnvABI, portage.PhaseEnvironmentABI)
	if action.Reason == "" {
		return detail
	}
	return action.Reason + " (" + detail + ")"
}
