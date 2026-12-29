package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/preserved"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/recoveryset"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func runUninstall(args []string, repoDir string) {
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: %v\n", err)
		os.Exit(1)
	}
	resolved, err := resolveUninstallTargets(*vdbDir, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: %v\n", err)
		os.Exit(1)
	}
	installed, issues, err := vdb.ScanWithIssues(commandContext, *vdbDir, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: read installed packages: %v\n", err)
		os.Exit(1)
	}
	if len(issues) != 0 {
		fmt.Fprintf(os.Stderr, "uninstall: incomplete installed database: %v. Run arise doctor vdb\n", issues[0])
		os.Exit(1)
	}
	portageConfig, configErr := portage.LoadEffectiveConfig(*portageConfigRoot)
	if configErr != nil {
		fmt.Fprintf(os.Stderr, "uninstall: load configuration: %v\n", configErr)
		os.Exit(1)
	}
	saved := make(map[string]*rebuild.SavedRemoval)
	resolveCfg := uninstallConfig(portageConfig)
	result, err := checkUninstall(installed, resolved, resolveCfg, saved)
	if err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: %v\n", err)
		os.Exit(1)
	}
	// Bind preview, confirmation, recovery and execution to the same order.
	vdbPaths := make([]string, len(result.Uninstall))
	for index, action := range result.Uninstall {
		resolved[index] = action.Atom.CPV()
		vdbPaths[index] = filepath.Join(*vdbDir, resolved[index])
	}
	stateSHA256, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, result.Uninstall)
	if err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: fingerprint state: %v\n", err)
		os.Exit(1)
	}
	planSHA256 := canonicalPlanSHA256(args, resolveCfg, result, stateSHA256)
	if *pretend {
		if *jsonOutput || *savePlan != "" {
			var encoded bytes.Buffer
			if err := writePlanJSON(&encoded, args, resolveCfg, result, nil, planTimings{StateSHA256: stateSHA256, Operation: "uninstall"}); err != nil {
				fmt.Fprintf(os.Stderr, "uninstall: encode plan: %v\n", err)
				os.Exit(1)
			}
			if *jsonOutput {
				_, _ = os.Stdout.Write(encoded.Bytes())
			}
			if *savePlan != "" {
				path, err := savePlanDocument(*savePlan, *planDir, encoded.Bytes())
				if err != nil {
					fmt.Fprintf(os.Stderr, "uninstall: save plan: %v\n", err)
					os.Exit(1)
				}
				fmt.Fprintf(os.Stderr, "Saved plan to %s\n", path)
			}
		}
		if !*jsonOutput {
			fmt.Printf("Proposed uninstall (%d packages):\n", len(vdbPaths))
			for _, path := range vdbPaths {
				fmt.Printf("  %s\n", path)
			}
			fmt.Printf("Plan SHA-256: %s\n", planSHA256)
		}
		return
	}
	if strings.TrimSpace(*approvePlanSHA256) != "" || strings.TrimSpace(*approvePlan) != "" {
		approvedDigest, err := approvedPlanDigest(*approvePlanSHA256, *approvePlan, *planDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "uninstall: refusing mutation: %v\n", err)
			os.Exit(1)
		}
		if err := validatePlanAuthorization(approvedDigest, planSHA256); err != nil {
			fmt.Fprintf(os.Stderr, "uninstall: refusing mutation: %v\n", err)
			os.Exit(1)
		}
	}
	if *ask && !confirmUninstall(os.Stdin, os.Stdout, resolved) {
		fmt.Println("Aborted.")
		return
	}
	lock, err := oplock.TryAcquireVDB(*vdbDir, commandBuildRoots().PhaseDependencies()...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: acquire operation VDB lock: %v\n", err)
		os.Exit(1)
	}
	defer lock.Release()
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: %v\n", err)
		os.Exit(1)
	}

	locked, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, result.Uninstall)
	if err != nil || locked != stateSHA256 {
		fmt.Fprintln(os.Stderr, "uninstall: package state or policy changed after approval")
		os.Exit(1)
	}
	if err := executeUninstall(repoDir, vdbPaths, saved, result, planSHA256, nil); err != nil {
		var committed *merge.PostCommitError
		if errors.As(err, &committed) {
			fmt.Fprintln(os.Stderr, err)
		} else {
			printCommandError(os.Stderr, "uninstall", err, *verbose)
		}
		os.Exit(1)
	}
}

// Both callers hold the operation lock and have verified the complete order.
func executeUninstall(repoDir string, vdbPaths []string, saved map[string]*rebuild.SavedRemoval, result *resolve.ResolveResult, planSHA256 string, cleanup *cleanupCommit) error {
	// Check the whole batch before removing its first package. A legacy
	// postrm may depend on an eclass which has changed since installation.
	for index, path := range vdbPaths {
		if saved[path] != nil {
			continue // InspectSavedRemoval already verified the saved hook bodies.
		}
		cfg := buildRebuildConfig(repoDir, 0, nil, nil)
		cfg.AllowLiveRoot = true
		if err := rebuild.PreflightRemovalRecipe(commandContext, path, cfg); err != nil {
			return fmt.Errorf("no packages removed: %s: %v", result.Uninstall[index].Atom, err)
		}
	}
	recoverySetID, err := recoveryset.NewID()
	if err != nil {
		return fmt.Errorf("initialize recovery set: %v", err)
	}
	configurationFingerprint, err := binpkg.FingerprintConfiguration(*portageConfigRoot)
	if err != nil {
		return fmt.Errorf("fingerprint Portage configuration: %v", err)
	}
	repositoryFingerprint, err := binpkg.FingerprintRepositoryIdentity(repoDir)
	if err != nil {
		return fmt.Errorf("fingerprint repository identity: %v", err)
	}
	var undo *recoveryset.Cleanup
	if cleanup != nil {
		undo = &recoveryset.Cleanup{World: *worldFile, VDB: *vdbDir, Entries: cleanup.entries}
	}
	recoveryPath, err := publishUninstallRecoverySet(commandContext, vdbPaths, recoveryset.Request{
		Cleanup:           undo,
		RequireRestorable: cleanup != nil,
		Directory:         filepath.Join(*binpkgDir, ".arise-recovery"),
		SetID:             recoverySetID, OperationID: recoverySetID, PlanSHA256: planSHA256,
		RootDir:                  commandEnv("ROOT", "/"),
		ConfigurationFingerprint: configurationFingerprint,
		RepositoryFingerprint:    repositoryFingerprint,
	}, recoveryset.Publish)
	if err != nil {
		return fmt.Errorf("could not save rollback backups: %w", err)
	}
	fmt.Printf("Published complete pre-removal recovery set %s\n", recoveryPath)
	if cleanup != nil {
		if err := cleanup.recheck(); err != nil {
			return errors.Join(fmt.Errorf("no packages removed after backup: %w", err), markRecoverySetOutcome(recoveryPath, err))
		}
	}
	history := beginHistory("uninstall", len(vdbPaths))
	for index, path := range vdbPaths {
		if err := commandContext.Err(); err != nil {
			finishHistory(history, err)
			return errors.Join(fmt.Errorf("interrupted after %d committed removals: %w", index, err), markRecoverySetOutcome(recoveryPath, err))
		}
		cpv := result.Uninstall[index].Atom.CPV()
		history.Package(index+1, "uninstall", cpv, false)
		rebuildCfg := buildRebuildConfig(repoDir, 0, nil, nil)
		rebuildCfg.AllowLiveRoot = true
		var lifecycle *rebuild.InstalledLifecycle
		if plan := saved[path]; plan != nil {
			lifecycle, err = plan.Open(rebuildCfg)
		} else {
			lifecycle, err = rebuild.OpenRemovalLifecycle(path, rebuildCfg)
		}
		if err != nil {
			if statusErr := markRecoverySetOutcome(recoveryPath, err); statusErr != nil {
				fmt.Fprintf(os.Stderr, "uninstall: recovery set remains active: %v\n", statusErr)
			}
			finishHistory(history, err)
			return fmt.Errorf("prepare installed lifecycle for %s: %v", result.Uninstall[index].Atom, err)
		}
		closed := false
		var lifecycleErrors []error
		cfg := merge.UnmergeConfig{RootDir: commandEnv("ROOT", "/"), EPrefix: targetPrefix(), VDBDir: *vdbDir, PackagePath: path, JournalDir: *journalDir, AllowLiveRoot: true, VDBLockHeld: true,
			BeforeRemoval: func() error {
				if hookErr := lifecycle.Run(context.Background(), "pkg_prerm"); hookErr != nil {
					lifecycleErrors = append(lifecycleErrors, hookErr)
				}
				return nil
			},
			AfterRemoval: func() error {
				if hookErr := lifecycle.Run(context.Background(), "pkg_postrm"); hookErr != nil {
					lifecycleErrors = append(lifecycleErrors, hookErr)
				}
				return nil
			},
			AfterCommit: func() error {
				closeErr := lifecycle.Close()
				closed = true
				return errors.Join(append(lifecycleErrors, closeErr)...)
			},
		}
		if err := merge.UnmergeWithConfig(context.Background(), cfg); err != nil {
			if !closed {
				_ = lifecycle.Close()
				closed = true
			}
			var committed *merge.PostCommitError
			if errors.As(err, &committed) {
				history.Package(index+1, "uninstall", cpv, true)
				finishHistory(history, err)
				if statusErr := markRecoverySetOutcome(recoveryPath, committed); statusErr != nil {
					fmt.Fprintf(os.Stderr, "uninstall: recovery set remains active: %v\n", statusErr)
				}
				return fmt.Errorf("Removed %s with a committed package journal, but lifecycle finalization failed: %w", result.Uninstall[index].Atom, committed)
			}
			if statusErr := markRecoverySetOutcome(recoveryPath, err); statusErr != nil {
				fmt.Fprintf(os.Stderr, "uninstall: recovery set remains active: %v\n", statusErr)
			}
			finishHistory(history, err)
			return fmt.Errorf("after %d/%d committed removals: %v", index, len(vdbPaths), err)
		}
		history.Package(index+1, "uninstall", cpv, true)
		fmt.Printf("Removed %s with a committed package journal.\n", result.Uninstall[index].Atom)
	}
	if cleanup != nil {
		if err := cleanup.finish(); err != nil {
			finishHistory(history, err)
			return errors.Join(fmt.Errorf("packages removed, check world and recovery set %s: %w", recoveryPath, err), markRecoverySetOutcome(recoveryPath, err))
		}
	}
	if cleanup != nil {
		fmt.Printf("To preview undo, run arise --pretend recover undo-cleanup %q\n", recoveryPath)
	}
	finishHistory(history, nil)
	if err := markRecoverySetOutcome(recoveryPath, nil); err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: recovery set remains active pending explicit verification: %v\n", err)
	}
	return nil
}

// Resolve against installed state only. A package selects all matching
// versions; a short name must identify one category/package unambiguously.
func resolveUninstallTargets(vdbPath string, targets []string) ([]string, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("require at least one installed package name or atom")
	}
	var result []string
	seen := make(map[string]bool)
	for _, target := range targets {
		query := target
		short := !strings.Contains(strings.SplitN(target, ":", 2)[0], "/")
		if short {
			name := strings.TrimLeft(target, "<>=~")
			query = strings.TrimSuffix(target, name) + "arise/" + name
		}
		parsed, err := atom.Parse(query)
		if err != nil {
			return nil, fmt.Errorf("invalid package %q: %w", target, err)
		}
		if parsed.Version != nil && parsed.Op == atom.OpNone {
			parsed.Op = atom.OpEq
		}
		categories := []string{parsed.Category}
		if short {
			entries, err := os.ReadDir(vdbPath)
			if err != nil {
				return nil, fmt.Errorf("read installed packages: %w", err)
			}
			categories = nil
			for _, entry := range entries {
				if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
					categories = append(categories, entry.Name())
				}
			}
		}
		var matches, identities []string
		for _, category := range categories {
			parsed.Category = category
			found, err := installedquery.Matches(vdbPath, parsed.String(), nil)
			if err != nil {
				return nil, fmt.Errorf("match %q: %w", target, err)
			}
			if len(found) != 0 {
				identities = append(identities, parsed.CP())
				matches = append(matches, found...)
			}
		}
		if len(identities) > 1 {
			return nil, fmt.Errorf("ambiguous package %q; specify one of: %s", target, strings.Join(identities, ", "))
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("no installed package matches %q", target)
		}
		for _, cpv := range matches {
			if !seen[cpv] {
				result = append(result, cpv)
				seen[cpv] = true
			}
		}
	}
	return result, nil
}

type recoverySetPublisher func(context.Context, recoveryset.Request) (string, error)

func publishUninstallRecoverySet(ctx context.Context, vdbPaths []string, request recoveryset.Request, publish recoverySetPublisher) (string, error) {
	if publish == nil {
		return "", fmt.Errorf("uninstall: recovery-set publisher is required")
	}
	request.Packages = make([]recoveryset.Package, 0, len(vdbPaths))
	for _, path := range vdbPaths {
		request.Packages = append(request.Packages, recoveryset.Package{VDBEntryPath: path})
	}
	return publish(ctx, request)
}

func validateUninstallVDB(vdbPath string) error {
	_, err := inspectUninstallVDB(vdbPath)
	return err
}

func inspectUninstallVDB(vdbPath string) (*rebuild.SavedRemoval, error) {
	for _, dir := range []string{filepath.Dir(vdbPath), vdbPath} {
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("invalid installed directory %q", dir)
		}
	}
	if rebuild.IsHooklessBinary(vdbPath) {
		return nil, nil
	}
	storedEbuilds, err := filepath.Glob(filepath.Join(vdbPath, "*.ebuild"))
	if err != nil || len(storedEbuilds) != 1 || filepath.Base(storedEbuilds[0]) != filepath.Base(vdbPath)+".ebuild" {
		return nil, fmt.Errorf("expected exactly one matching stored ebuild")
	}
	for _, name := range []string{"CONTENTS", filepath.Base(storedEbuilds[0]), "environment.bz2", "DEFINED_PHASES", "ARISE_PHASE_ENV_ABI"} {
		path := filepath.Join(vdbPath, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) && name != "CONTENTS" && path != storedEbuilds[0] {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("installed VDB entry: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("expected regular file %q", path)
		}
	}
	stored, err := os.ReadFile(storedEbuilds[0])
	if err != nil {
		return nil, err
	}
	source := string(stored)
	var custom []string
	for _, phase := range []string{"pkg_prerm", "pkg_postrm"} {
		if !removalHookDeclared(source, phase) {
			continue
		}
		if targetPrefix() == "" && (lifecycleNoopWithLiveRoot(source, phase) || knownGentooRemoval(vdbPath, source, phase) || legacyEmptyPostrm(vdbPath, source, phase)) {
			continue
		}
		custom = append(custom, phase)
	}
	if len(custom) == 0 && targetPrefix() == "" {
		return nil, nil
	}
	return rebuild.InspectSavedRemoval(vdbPath, source, custom, removalUpdates)
}

// A historical shell must match the package's own repository. Never fall
// back to the primary repository for an absent or ambiguous overlay.
func removalUpdates(name string) ([]portage.RepositoryUpdate, error) {
	repos, err := maintainMoveInstRepositories(*repoPath, *portageConfigRoot)
	if err != nil {
		return nil, err
	}
	var root string
	for _, repo := range repos {
		if repo.Name == name {
			if root != "" && filepath.Clean(root) != filepath.Clean(repo.Root) {
				return nil, fmt.Errorf("ambiguous move repository %q", name)
			}
			root = repo.Root
		}
	}
	if root == "" {
		return nil, fmt.Errorf("missing move repository %q", name)
	}
	return portage.ReadRepositoryUpdates(root)
}

func validateELFRemovalOrder(vdbDir string, cpvs []string) error {
	consumers, err := removalConsumers(vdbDir, cpvs)
	if err != nil {
		return err
	}
	return checkConsumerOrder(consumers, cpvs)
}

func removalConsumers(vdbDir string, cpvs []string) (map[string][]string, error) {
	result := make(map[string][]string, len(cpvs))
	for _, cpv := range cpvs {
		consumers, err := preserved.ReverseELFConsumers(vdbDir, cpv)
		if err != nil {
			return nil, fmt.Errorf("reverse ELF verification for %s: %w", cpv, err)
		}
		result[cpv] = consumers
	}
	return result, nil
}

func checkConsumerOrder(consumers map[string][]string, cpvs []string) error {
	positions := make(map[string]int, len(cpvs))
	for index, cpv := range cpvs {
		if _, duplicate := positions[cpv]; duplicate {
			return fmt.Errorf("duplicate package %s", cpv)
		}
		positions[cpv] = index
	}
	for providerIndex, cpv := range cpvs {
		for _, consumer := range consumers[cpv] {
			consumerIndex, included := positions[consumer]
			if !included {
				return fmt.Errorf("%s supplies shared libraries required by installed package %s outside the removal plan", cpv, consumer)
			}
			if consumerIndex >= providerIndex {
				return fmt.Errorf("unsafe order: consumer %s must precede provider %s", consumer, cpv)
			}
		}
	}
	return nil
}

func unsupportedRemovalMessage(command string) string {
	return fmt.Sprintf("arise: %s execution is experimental and unavailable; rerun with --pretend (live removal remains gated on the P6 journal and reverse-dependency safety)", command)
}

func uninstallConfig(config *portage.Config) resolve.ResolveConfig {
	return resolve.ResolveConfig{Strictness: resolve.Strictness(*strictnessMode), PortageConfig: config, Backtrack: *backtrackVal}
}

func checkUninstall(pkgs []vdb.Package, resolved []string, resolveCfg resolve.ResolveConfig, saved map[string]*rebuild.SavedRemoval) (*resolve.ResolveResult, error) {
	resolveGraph := uninstallGraph(pkgs)
	removals, err := prepareUninstallTargets(*vdbDir, resolved, resolveGraph, saved)
	if err != nil {
		return nil, err
	}
	baseline, baselineErr := resolve.VerifyTransaction(resolveGraph, nil, nil, resolveCfg)
	result, err := resolve.VerifyTransaction(resolveGraph, nil, removals, resolveCfg)
	if baselineErr == nil {
		removePreexistingUninstallConflicts(result, baseline)
	}
	if err != nil || result == nil || !result.Verified || len(result.Conflicts) != 0 {
		var conflicts []string
		if result != nil {
			conflicts = result.Conflicts
		}
		return nil, fmt.Errorf("whole-state verification failed: %v conflicts=%v", err, conflicts)
	}
	return result, nil
}

func uninstallGraph(pkgs []vdb.Package) *resolve.DepGraph {
	// Only installed versions can satisfy the dependencies left by a removal.
	// Preserve every slot and its recorded USE, dependencies, and phase state.
	installed := make(graph.ResolverNodes, len(pkgs))
	for _, pkg := range pkgs {
		cp := pkg.CP()
		node := installed[cp]
		if node == nil {
			node = &graph.PkgNode{}
			installed[cp] = node
		}
		node.InstalledVersions = append(node.InstalledVersions, pkg)
	}
	return installed.ToResolveGraph()
}
