package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/dispatchconf"
	"github.com/airencracken/arise/internal/env"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/world"
	"golang.org/x/term"
)

func runDispatchConf(args []string) int {
	for _, arg := range args {
		switch arg {
		case "-h", "--help":
			writeCommandHelp(os.Stdout, "dispatch-conf")
			return 0
		case "--version":
			return printVersion()
		}
	}
	editors := flag.NewFlagSet("dispatch-conf", flag.ContinueOnError)
	editors.String("editor", "", "foreground editor for e")
	editors.String("merge-tool", "", "visual merge tool for v")
	editors.Usage = func() { writeCommandHelp(os.Stderr, "dispatch-conf") }
	if len(args) > 0 && args[0] != "--history" && args[0] != "--restore" {
		if err := editors.Parse(args); err != nil {
			return 2
		}
		args = editors.Args()
	}
	var mode, name string
	slot := 0
	if len(args) > 0 && strings.HasPrefix(args[0], "-") {
		mode = args[0]
		if !(mode == "--history" && len(args) == 2 || mode == "--restore" && (len(args) == 2 || len(args) == 3)) {
			writeCommandHelp(os.Stderr, "dispatch-conf")
			return 2
		}
		name = args[1]
		if len(args) == 3 {
			n, err := strconv.Atoi(args[2])
			if err != nil || n < 0 || n > 9 {
				fmt.Fprintln(os.Stderr, "dispatch-conf: expected a version number from 0 to 9")
				return 2
			}
			slot = n
		}
		args = nil
	}
	if *jsonOutput && mode != "--history" && !*pretend {
		fmt.Fprintln(os.Stderr, "dispatch-conf: --json requires --pretend or --history")
		return 2
	}
	root := commandEnv("EROOT", commandEnv("ROOT", "/"))
	opts := dispatchconf.DefaultOptions()
	opts.Root = root
	opts.HookDir = filepath.Join(root, "etc", "portage", "conf-update.d")
	opts.ClearScreen = os.Getenv("TERM") != "dumb" && term.IsTerminal(int(os.Stdout.Fd()))
	opts.Color = color.UseColor

	cfg, err := portage.LoadEffectiveConfigWithEnvironment(*portageConfigRoot, os.Environ())
	if err != nil {
		fmt.Fprintf(os.Stderr, "dispatch-conf: load Portage configuration: %v\n", err)
		return 1
	}
	if len(args) != 0 {
		opts.Protect = args
	} else {
		opts.Protect = strings.Fields(cfg.MakeConf["CONFIG_PROTECT"])
	}
	opts.Mask = strings.Fields(cfg.MakeConf["CONFIG_PROTECT_MASK"])
	if len(opts.Protect) == 0 {
		fmt.Fprintln(os.Stderr, "dispatch-conf: CONFIG_PROTECT is empty")
		return 1
	}

	dispatchConfig := filepath.Join(root, "etc", "dispatch-conf.conf")
	opts, err = dispatchconf.LoadConfig(dispatchConfig, commandEnv("EPREFIX", ""), opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dispatch-conf: %v\n", err)
		return 1
	}
	opts.ArchiveDir = filepath.Join(root, strings.TrimPrefix(opts.ArchiveDir, "/"))
	if mode != "" {
		if *jsonOutput {
			if mode == "--history" {
				versions, historyErr := dispatchconf.Versions(opts, name)
				if historyErr == nil {
					return emitResults("dispatch-conf", "history", versions, 0)
				}
				err = historyErr
			} else {
				changed, restoreErr := dispatchconf.RestoreChanged(opts, name, slot)
				if restoreErr == nil {
					return emitResults("dispatch-conf", "restore", []resultFields{{"path": name, "slot": slot, "changed": changed}}, 0)
				}
				err = restoreErr
			}
		} else if mode == "--history" {
			err = dispatchconf.History(opts, name)
		} else {
			err = dispatchconf.Restore(commandContext, opts, name, slot, *pretend)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "dispatch-conf: %v\n", err)
			return 1
		}
		return 0
	}
	if *pretend {
		candidates, err := dispatchconf.Discover(opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dispatch-conf: %v\n", err)
			return 1
		}
		if *jsonOutput {
			return emitResults("dispatch-conf", "pending", candidates, 0)
		}
		fmt.Printf("Would review %d configuration updates.\n", len(candidates))
		for _, candidate := range candidates {
			fmt.Println(candidate.New)
		}
		return 0
	}
	if err := dispatchEditors(&opts, editors); err != nil {
		fmt.Fprintf(os.Stderr, "dispatch-conf: %v\n", err)
		return 2
	}
	result, err := dispatchconf.Run(commandContext, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dispatch-conf: %v\n", err)
		return 1
	}
	if result.Discovered == 0 {
		fmt.Println("No pending config file updates.")
	}
	return 0
}

func runEnvUpdate() {
	root := commandEnv("ROOT", "/")
	if *pretend {
		if *jsonOutput {
			mustEmitResults("env-update", "preview", []resultFields{{"root": root}})
			return
		}
		fmt.Printf("Would regenerate environment under %s.\n", root)
		return
	}
	if _, err := env.UpdateRoot(root, "", false); err != nil {
		fmt.Fprintf(os.Stderr, "env-update: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("env-update: regenerated environment under %s.\n", root)
}

func runLdConfig() {
	root := commandEnv("ROOT", "/")
	if *pretend {
		if *jsonOutput {
			mustEmitResults("ldconfig", "preview", []resultFields{{"root": root}})
			return
		}
		fmt.Printf("Would regenerate linker cache under %s.\n", root)
		return
	}
	fmt.Println("Running ldconfig...")
	if err := env.RunLdConfig(root); err != nil {
		fmt.Fprintf(os.Stderr, "ldconfig: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("ldconfig complete.")
}

func findInstalledConfigTarget(vdbDir string, requested *atom.Atom) (string, error) {
	if requested == nil || requested.Category == "" || requested.Package == "" {
		return "", fmt.Errorf("a complete category/package atom is required")
	}
	query := requested.String()
	if requested.Version != nil && requested.Op == atom.OpNone {
		query = "=" + query
	}
	matches, err := installedquery.Matches(vdbDir, query, nil)
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no installed package matches %s", query)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("%s matches multiple installed packages: %s", query, strings.Join(matches, ", "))
	}
	target := filepath.Join(vdbDir, matches[0])
	info, err := os.Lstat(filepath.Join(target, "CONTENTS"))
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("incomplete installed record for %s: expected regular CONTENTS file", matches[0])
	}
	return target, nil
}

func runConfig(args []string, repoDir string) {
	if len(args) != 1 {
		fmt.Fprintf(os.Stderr, "config: require exactly one package atom\n")
		os.Exit(1)
	}

	a, err := atom.Parse(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: parsing atom %q: %v\n", args[0], err)
		os.Exit(1)
	}

	if !*pretend {
		lock, err := oplock.TryAcquireVDB(*vdbDir, commandBuildRoots().PhaseDependencies()...)
		if err != nil {
			fmt.Fprintf(os.Stderr, "config: acquire operation VDB lock: %v\n", err)
			os.Exit(1)
		}
		defer lock.Release()
	}
	vdbPath, err := findInstalledConfigTarget(*vdbDir, a)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}
	if prefix := targetPrefix(); prefix != "" {
		if err := validatePrefixConfigRecord(prefix, vdbPath); err != nil {
			fmt.Fprintf(os.Stderr, "config: %v\n", err)
			os.Exit(1)
		}
	}
	if *pretend {
		if *jsonOutput {
			mustEmitResults("config", "preview", []resultFields{{"vdb_path": vdbPath}})
			return
		}
		fmt.Printf("Would run pkg_config for %s.\n", vdbPath)
		return
	}
	policy, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: load Portage policy: %v\n", err)
		os.Exit(1)
	}
	cfg := buildRebuildConfigWithPolicy(repoDir, 0, nil, nil, policy)
	cfg.AllowLiveRoot = commandEnv("ROOT", "/") == "/"
	lifecycle, err := rebuild.OpenInstalledLifecycle(vdbPath, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: prepare installed lifecycle: %v\n", err)
		os.Exit(1)
	}
	closed := false
	defer func() {
		if !closed {
			_ = lifecycle.Close()
		}
	}()
	fmt.Printf("pkg_config for %s\n", a.String())
	if !lifecycle.HasPhase("pkg_config") {
		fmt.Printf("No pkg_config phase defined for %s\n", a.String())
		return
	}
	runErr := lifecycle.Configure(commandContext, os.Stdin, os.Stdout, os.Stderr)
	closeErr := lifecycle.Close()
	closed = true
	if err := errors.Join(runErr, closeErr); err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("pkg_config complete for %s\n", a.String())
}

func runDeselect(atomStr string) {
	worldPath := *worldFile
	current, err := world.LoadWorld(worldPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "deselect: read world: %v\n", err)
		os.Exit(1)
	}
	if !current.Contains(atomStr) {
		if *jsonOutput {
			mustEmitResults("deselect", "unchanged", []resultFields{{"atom": atomStr, "selected": false}})
			return
		}
		fmt.Printf("%s: %s is not in the world set\n", color.Yellow("deselect"), atomStr)
		return
	}
	stateSHA256, err := worldStateSHA256(worldPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "deselect: fingerprint world: %v\n", err)
		os.Exit(1)
	}
	planSHA256 := worldMutationPlanSHA256("deselect", atomStr, stateSHA256)
	if *pretend {
		document := map[string]any{"schema": 1, "operation": "deselect", "atom": atomStr, "complete": true, "state_sha256": stateSHA256, "plan_sha256": planSHA256}
		if err := emitSavableMutationPlan("deselect", document); err != nil {
			fmt.Fprintf(os.Stderr, "deselect: %v\n", err)
			os.Exit(1)
		}
		if !*jsonOutput {
			fmt.Printf("Would remove %s from world set.\nPlan SHA-256: %s\n", atomStr, planSHA256)
		}
		return
	}
	if strings.TrimSpace(*approvePlanSHA256) != "" || strings.TrimSpace(*approvePlan) != "" {
		approvedDigest, err := approvedPlanDigest(*approvePlanSHA256, *approvePlan, *planDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "deselect: refusing mutation: %v\n", err)
			os.Exit(1)
		}
		if err := validatePlanAuthorization(approvedDigest, planSHA256); err != nil {
			fmt.Fprintf(os.Stderr, "deselect: refusing mutation: %v\n", err)
			os.Exit(1)
		}
	}
	found := false
	err = world.Update(worldPath, func(ws *world.WorldSet) error {
		lockedStateSHA256, err := worldStateSHA256(worldPath)
		if err != nil {
			return err
		}
		if lockedStateSHA256 != stateSHA256 {
			return fmt.Errorf("world changed after approval; generate a new plan")
		}
		if !ws.Contains(atomStr) {
			return nil
		}
		found = true
		ws.Deselect(atomStr)
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: updating world: %v\n", color.Red("deselect"), err)
		os.Exit(1)
	}
	if !found {
		fmt.Printf("%s: %s is not in the world set\n", color.Yellow("deselect"), atomStr)
		return
	}

	fmt.Printf("%s: removed %s from world set\n", color.Green("deselect"), color.Bold(atomStr))
}

// runSelect implements the state-only equivalent of emerge --noreplace for an
// already installed package: no build or merge occurs, and only world changes.
func runSelect(atomStr string) {
	a, err := atom.Parse(atomStr)
	if err != nil || a.Category == "" || a.Package == "" {
		fmt.Fprintf(os.Stderr, "select: invalid package atom %q\n", atomStr)
		os.Exit(1)
	}
	worldAtom := a.CP()
	installed, err := installedVDBForCP(*vdbDir, a.Category, a.Package)
	if err != nil || len(installed) == 0 {
		fmt.Fprintf(os.Stderr, "select: %s is not installed\n", worldAtom)
		os.Exit(1)
	}
	current, err := world.LoadWorld(*worldFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "select: read world: %v\n", err)
		os.Exit(1)
	}
	if current.Contains(worldAtom) {
		if *jsonOutput {
			mustEmitResults("select", "unchanged", []resultFields{{"atom": worldAtom, "selected": true}})
			return
		}
		fmt.Printf("select: %s is already in the world set\n", worldAtom)
		return
	}
	stateSHA256, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "select: fingerprint state: %v\n", err)
		os.Exit(1)
	}
	planSHA256 := worldMutationPlanSHA256("select", worldAtom, stateSHA256)
	if *pretend {
		document := map[string]any{"schema": 1, "operation": "select", "atom": worldAtom, "complete": true, "installed_vdb": installed, "state_sha256": stateSHA256, "plan_sha256": planSHA256}
		if err := emitSavableMutationPlan("select", document); err != nil {
			fmt.Fprintf(os.Stderr, "select: %v\n", err)
			os.Exit(1)
		}
		if !*jsonOutput {
			fmt.Printf("Would add %s to world without rebuilding it.\nPlan SHA-256: %s\n", worldAtom, planSHA256)
		}
		return
	}
	if strings.TrimSpace(*approvePlanSHA256) != "" || strings.TrimSpace(*approvePlan) != "" {
		approvedDigest, err := approvedPlanDigest(*approvePlanSHA256, *approvePlan, *planDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "select: refusing mutation: %v\n", err)
			os.Exit(1)
		}
		if err := validatePlanAuthorization(approvedDigest, planSHA256); err != nil {
			fmt.Fprintf(os.Stderr, "select: refusing mutation: %v\n", err)
			os.Exit(1)
		}
	}
	vdbLock, err := oplock.TryAcquireVDB(*vdbDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "select: acquire VDB lock: %v\n", err)
		os.Exit(1)
	}
	defer vdbLock.Release()
	err = world.Update(*worldFile, func(ws *world.WorldSet) error {
		lockedState, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
		if err != nil {
			return err
		}
		if lockedState != stateSHA256 {
			return fmt.Errorf("package/world state changed after approval; generate a new plan")
		}
		world.Add(ws, worldAtom)
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "select: update world: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("select: added %s to world without rebuilding it\n", worldAtom)
}

func emitSavableMutationPlan(command string, document any) error {
	if !*jsonOutput && strings.TrimSpace(*savePlan) == "" {
		return nil
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(document); err != nil {
		return fmt.Errorf("encode plan: %w", err)
	}
	if *jsonOutput {
		if _, err := os.Stdout.Write(encoded.Bytes()); err != nil {
			return fmt.Errorf("write plan: %w", err)
		}
	}
	if strings.TrimSpace(*savePlan) != "" {
		path, err := savePlanDocument(*savePlan, *planDir, encoded.Bytes())
		if err != nil {
			return fmt.Errorf("save plan: %w", err)
		}
		fmt.Fprintf(os.Stderr, "Saved %s plan to %s\n", command, path)
	}
	return nil
}

// installedVDBForCP returns only VDB entries whose parsed category/package is
// an exact match. A glob such as "bind-*" also matches "bind-tools-*", which
// is unsafe when deciding whether a package may be selected into world.
func installedVDBForCP(vdbDir, category, packageName string) ([]string, error) {
	categoryDir := filepath.Join(vdbDir, category)
	entries, err := os.ReadDir(categoryDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var matches []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		parsedCategory, parsedPackage, version, err := metadata.ParseCPV(category + "/" + entry.Name())
		if err != nil || version == "" || parsedCategory != category || parsedPackage != packageName {
			continue
		}
		matches = append(matches, filepath.Join(categoryDir, entry.Name()))
	}
	sort.Strings(matches)
	return matches, nil
}

func runInfo(packages []string) {
	fmt.Println(versionLine())
	fmt.Printf("Go version: %s\n", runtime.Version())
	fmt.Printf("OS: %s\n", runtime.GOOS)
	fmt.Printf("Arch: %s\n", runtime.GOARCH)
	fmt.Println()

	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "info: loading portage config: %v\n", err)
	}

	if cfg != nil {
		if cfg.CFLAGS != "" {
			fmt.Printf("CFLAGS: %s\n", cfg.CFLAGS)
		}
		if cfg.CXXFLAGS != "" {
			fmt.Printf("CXXFLAGS: %s\n", cfg.CXXFLAGS)
		}
		if cfg.MAKEOPTS != "" {
			fmt.Printf("MAKEOPTS: %s\n", cfg.MAKEOPTS)
		}
		if len(cfg.ACCEPT_KEYWORDS) > 0 {
			fmt.Printf("ACCEPT_KEYWORDS: %s\n", strings.Join(cfg.ACCEPT_KEYWORDS, " "))
		}
		if len(cfg.FEATURES) > 0 {
			fmt.Printf("FEATURES: %s\n", strings.Join(cfg.FEATURES, " "))
		}
		if val, ok := cfg.MakeConf["CHOST"]; ok && val != "" {
			fmt.Printf("CHOST: %s\n", val)
		}
		if len(cfg.USE) > 0 {
			displayUse := cfg.USE
			if len(displayUse) > 50 && !*verbose {
				displayUse = displayUse[:50]
				fmt.Printf("USE: %s ... (%d total)\n", strings.Join(displayUse, " "), len(cfg.USE))
			} else {
				fmt.Printf("USE: %s\n", strings.Join(displayUse, " "))
			}
		}
		if *verbose && len(cfg.ProfileParents) > 0 {
			fmt.Printf("Profile stack: %s\n", strings.Join(cfg.ProfileParents, " "))
		}
	}

	fmt.Println()

	profilePath := filepath.Join(*portageConfigRoot, "make.profile")
	if target, err := os.Readlink(profilePath); err == nil {
		fmt.Printf("Profile: %s\n", target)
	} else {
		fmt.Printf("Profile: %s (unable to read link: %v)\n", profilePath, err)
	}

	repository := *repoPath
	if info, err := os.Stat(repository); err == nil {
		fmt.Printf("Repository: %s (present, last modified: %s)\n", repository, info.ModTime().Format("Mon Jan 2 15:04:05 MST 2006"))
	} else {
		fmt.Printf("Repository: %s (not present)\n", repository)
	}
	printInfoPackages(os.Stdout, packages)
}
