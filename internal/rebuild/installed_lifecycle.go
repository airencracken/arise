package rebuild

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

// InstalledLifecycle prefers the saved environment. Only incomplete legacy
// records may need to load the stored recipe and current eclasses.
type InstalledLifecycle struct {
	record            string
	request           phaseproto.Request
	log               *phaseproto.PackageLog
	workDir           string
	cfg               *RebuildConfig
	phases            map[string]bool
	environmentPhases map[string]bool
	noRemovalHooks    bool
	prepareRecipe     func(phaseproto.Request) (phaseproto.Request, error)
}

func OpenInstalledLifecycle(vdbPath string, cfg *RebuildConfig) (*InstalledLifecycle, error) {
	return openLifecycle(vdbPath, cfg, false, nil)
}

// OpenRemovalLifecycle prepares only pkg_prerm and pkg_postrm. A complete
// function list can prove that neither needs to run, even on a broken VDB.
func OpenRemovalLifecycle(vdbPath string, cfg *RebuildConfig) (*InstalledLifecycle, error) {
	return openLifecycle(vdbPath, cfg, true, nil)
}

func openLifecycle(vdbPath string, cfg *RebuildConfig, removalOnly bool, snapshot []byte) (*InstalledLifecycle, error) {
	if cfg == nil || !filepath.IsAbs(vdbPath) || cfg.WorkDirBase == "" || cfg.PhaseLogDir == "" {
		return nil, fmt.Errorf("installed lifecycle: absolute VDB, work and log paths are required")
	}
	life, err := prepareInstalledLifecycle(vdbPath, cfg, removalOnly, snapshot)
	if err != nil || life.workDir == "" {
		return life, err
	}
	life.log, err = phaseproto.NewPackageLog(phaseproto.PackageLogOptions{
		Root: cfg.PhaseLogDir, TempDir: life.request.TempDir, Category: life.request.Package.Category,
		PF: life.request.Package.PF, Split: cfg.SplitLogs, Invocation: phaseLogInvocation("installed", life.workDir),
	})
	if err != nil {
		_ = life.Close()
		return nil, fmt.Errorf("installed lifecycle: log: %w", err)
	}
	life.request.LogFile = life.log.Path()
	return life, nil
}

// Replacement hooks share the install transaction's log. Standalone
// lifecycle commands open a dedicated log in OpenInstalledLifecycle.
func prepareInstalledLifecycle(vdbPath string, cfg *RebuildConfig, removalOnly bool, snapshot []byte) (*InstalledLifecycle, error) {
	if err := vdb.RequireKnownEAPI(vdbPath); err != nil {
		return nil, err
	}
	if removalOnly && snapshot == nil && IsHooklessBinary(vdbPath) {
		category, pf := filepath.Base(filepath.Dir(vdbPath)), filepath.Base(vdbPath)
		_, _, version, _ := atom.SplitCPV(category + "/" + pf)
		// Preserve the predecessor in REPLACING_VERSIONS even though
		// there is no worker, scratch directory, or phase log to open.
		life := &InstalledLifecycle{record: vdbPath, cfg: cfg, noRemovalHooks: true}
		life.request.Package = phaseproto.PackageIdentity{Category: category, PF: pf, PVR: version}
		return life, nil
	}
	storedEbuilds, err := filepath.Glob(filepath.Join(vdbPath, "*.ebuild"))
	if err != nil || len(storedEbuilds) != 1 {
		return nil, fmt.Errorf("installed lifecycle: expected one stored ebuild, found %d", len(storedEbuilds))
	}
	category := filepath.Base(filepath.Dir(vdbPath))
	pf := strings.TrimSuffix(filepath.Base(storedEbuilds[0]), ".ebuild")
	a, err := atom.Parse(category + "/" + pf)
	if err != nil || a.Version == nil {
		return nil, fmt.Errorf("installed lifecycle: package identity: %w", err)
	}
	source, err := os.ReadFile(storedEbuilds[0])
	if err != nil {
		return nil, fmt.Errorf("installed lifecycle: read stored ebuild: %w", err)
	}
	eb, err := ebuild.ParseSource(storedEbuilds[0], string(source))
	if err != nil {
		return nil, fmt.Errorf("installed lifecycle: stored ebuild: %w", err)
	}
	if err := ensureWorkDirectory(cfg.WorkDirBase); err != nil {
		return nil, fmt.Errorf("installed lifecycle: %w", err)
	}
	workPrefix := category + "-" + a.Package + "-remove-"
	workDir, err := os.MkdirTemp(cfg.WorkDirBase, workPrefix)
	if err != nil {
		return nil, fmt.Errorf("installed lifecycle: work directory: %w", err)
	}
	fail := func(cause error) (*InstalledLifecycle, error) {
		_ = os.RemoveAll(workDir)
		return nil, cause
	}
	for _, directory := range []string{filepath.Join(workDir, "work"), filepath.Join(workDir, "temp"), filepath.Join(workDir, "home")} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return fail(err)
		}
	}
	// Binary replacements supply the exact bytes checked under the phase
	// guard. Never reopen a mutable VDB path after verifying its hooks.
	environment := filepath.Join(workDir, "installed-environment")
	if snapshot != nil {
		if err := os.WriteFile(environment, snapshot, 0600); err != nil {
			return fail(fmt.Errorf("installed lifecycle: save verified environment: %w", err))
		}
	} else {
		environment, err = materializeInstalledEnvironment(vdbPath, workDir)
		if err != nil {
			return fail(fmt.Errorf("installed lifecycle: environment: %w", err))
		}
		snapshot, err = os.ReadFile(environment)
		if err != nil {
			return fail(fmt.Errorf("installed lifecycle: read environment: %w", err))
		}
	}
	header, environmentPhases, err := phaseproto.ParseSavedEnvironmentHeader(snapshot)
	if err != nil {
		return fail(fmt.Errorf("installed lifecycle: environment metadata: %w", err))
	}
	if header == nil {
		environmentPhases = legacyLifecycleFunctions(snapshot)
	}
	// Only a framed function table is authoritative. A legacy record with
	// empty DEFINED_PHASES may still have hooks in the stored ebuild.
	noRemovalHooks := removalOnly && header != nil && !environmentPhases["pkg_prerm"] && !environmentPhases["pkg_postrm"]
	var effective []string
	var use string
	if !noRemovalHooks {
		effective, err = vdb.ReadEffectiveIUSE(vdbPath)
		if err != nil {
			return fail(fmt.Errorf("installed effective IUSE: %w", err))
		}
		if effective == nil {
			effective = cfg.PortageConfig.ImplicitIUSE()
		}
		use, err = vdb.ReadLifecycleUse(vdbPath, effective)
		if err != nil {
			return fail(fmt.Errorf("installed lifecycle: %w", err))
		}
	}
	complete := phaseproto.HasCompleteSavedEnvironment(snapshot)
	phases := environmentPhases
	if !complete {
		phases = legacyPhaseTable(vdbPath, eb, environmentPhases)
	}
	saved := complete || len(environmentPhases) != 0
	repository := strings.TrimSpace(readInstalledValue(vdbPath, "repository"))
	if repository == "" {
		repository = "installed"
	}
	slot := strings.TrimSpace(readInstalledValue(vdbPath, "SLOT"))
	if slot == "" {
		slot = "0"
	}
	repositories := append([]portage.RepoEntry(nil), cfg.Repositories...)
	if len(repositories) == 0 {
		repositories = []portage.RepoEntry{{Name: repository, Location: cfg.RepoDir}}
	}
	sysroot, broot := cfg.dependencyRoots()
	request := phaseproto.Request{Protocol: phaseproto.Version, ID: "installed-lifecycle", Command: "run_phase", Phase: "pkg_prerm", EAPI: eb.EAPI, Ebuild: storedEbuilds[0], Environment: environment,
		Env: map[string]string{"USE": use}, WorkDir: filepath.Join(workDir, "work"), BuildDir: filepath.Join(workDir, "work"),
		EPrefix: cfg.EPrefix, RootDir: cfg.RootDir, SysrootDir: sysroot, BrootDir: phaseBroot(broot), TempDir: filepath.Join(workDir, "temp"), HomeDir: filepath.Join(workDir, "home")}
	// Removal hooks must see the recorded USE, including a deliberately
	// empty selection, even if the user has changed profiles since the build.
	installedUse := map[string]bool{}
	for _, flag := range strings.Fields(request.Env["USE"]) {
		installedUse[flag] = true
	}
	policy := phaseproto.PackagePolicy{SavedShell: saved, Use: installedUse, Configuration: cfg.PortageConfig, Repositories: repositories, Repository: repository,
		ConfigRoot: cfg.ConfigRoot, CPV: category + "/" + pf, Category: category, PN: a.Package, P: pf, PR: "r0", Slot: slot,
		WorkDir: request.WorkDir, BuildDir: request.BuildDir, EPrefix: cfg.EPrefix, RootDir: cfg.RootDir, SysrootDir: sysroot, BrootDir: phaseBroot(broot), TempDir: request.TempDir, HomeDir: request.HomeDir}
	request, err = phaseproto.ApplyPackagePolicy(request, policy)
	if err != nil {
		return fail(fmt.Errorf("installed lifecycle: policy: %w", err))
	}
	request.ImplicitIUSE = effective
	db := cfg.queryVDBs(eb.EAPI)
	if saved {
		request.HasVersion, err = preflightVersionFiles(request.Ebuild, eb, []string{environment}, eb.Inherit, nil, db, cfg.HasVersion)
	} else {
		request.HasVersion, err = preflightHasVersionQueries(request.Ebuild, eb, repositories, repository, db, cfg.HasVersion, environment)
	}
	if err != nil {
		return fail(fmt.Errorf("installed lifecycle: has_version queries: %w", err))
	}
	// A partial legacy snapshot can supply one function while another
	// still needs the stored recipe. Only that fallback needs eclasses.
	var prepareRecipe func(phaseproto.Request) (phaseproto.Request, error)
	if saved && !complete {
		prepareRecipe = legacyRecipeLoader(policy, eb, db)
		// Validate both removal hooks before touching installed files.
		if removalOnly {
			for _, phase := range []string{"pkg_prerm", "pkg_postrm"} {
				if phases[phase] && !environmentPhases[phase] {
					request, err = prepareRecipe(request)
					if err != nil {
						return fail(fmt.Errorf("installed lifecycle: stored removal recipe: %w", err))
					}
					prepareRecipe = nil
					break
				}
			}
		}
	}
	request.BestVersion = preflightBestVersions(db)
	if phases["pkg_postrm"] && !environmentPhases["pkg_postrm"] {
		// pkg_postrm runs after the VDB entry has gone away. Preserve the
		// exact recipe we inspected, even for a same-version replacement.
		request.Ebuild = filepath.Join(workDir, pf+".ebuild")
		if err := os.WriteFile(request.Ebuild, source, 0600); err != nil {
			return fail(fmt.Errorf("installed lifecycle: preserve removal ebuild: %w", err))
		}
	}
	return &InstalledLifecycle{
		record: vdbPath, request: request, workDir: workDir, cfg: cfg, phases: phases,
		environmentPhases: environmentPhases, noRemovalHooks: noRemovalHooks, prepareRecipe: prepareRecipe,
	}, nil
}

func legacyRecipeLoader(policy phaseproto.PackagePolicy, eb *ebuild.Ebuild, db queryVDBs) func(phaseproto.Request) (phaseproto.Request, error) {
	return func(r phaseproto.Request) (phaseproto.Request, error) {
		r, err := phaseproto.ApplySourcePaths(r, policy)
		if err != nil {
			return r, err
		}
		r.HasVersion, err = preflightHasVersionQueries(r.Ebuild, eb, policy.Repositories, policy.Repository, db, r.HasVersion)
		return r, err
	}
}

func legacyPhaseTable(vdbPath string, eb *ebuild.Ebuild, environmentPhases map[string]bool) map[string]bool {
	definedPhases := strings.Fields(readInstalledValue(vdbPath, "DEFINED_PHASES"))
	phases := make(map[string]bool, len(definedPhases))
	for _, name := range definedPhases {
		if phase := ebuild.PhaseFunction(name); phase != "" {
			phases[phase] = true
		}
	}
	// Old or synthetic VDB records may predate DEFINED_PHASES. Use
	// saved hooks as well as direct definitions in the stored recipe.
	if len(definedPhases) == 0 {
		for phase := range environmentPhases {
			phases[phase] = true
		}
		for phase := range eb.RawPhases {
			phases[phase] = true
		}
	}
	return phases
}

// Each phase work directory ends in the suffix reserved by MkdirTemp.
func phaseLogInvocation(operation, workDir string) string {
	base := filepath.Base(workDir)
	return operation + "-" + base[strings.LastIndexByte(base, '-')+1:]
}

func (l *InstalledLifecycle) HasPhase(phase string) bool {
	return l != nil && l.phases[phase]
}

func (l *InstalledLifecycle) requestForPhase(phase string) phaseproto.Request {
	request := l.request
	if l.phases[phase] && !l.environmentPhases[phase] {
		// Early Arise VDB environments recorded variables but omitted function
		// bodies. Re-source the stored ebuild only for that legacy state; normal
		// installed lifecycle execution remains isolated from current eclasses.
		request.Environment = ""
	}
	return request
}

// PreflightRemovalRecipe is for approved operations only. Discovery can
// execute ebuild global scope, so never call it from a read-only preview.
func PreflightRemovalRecipe(ctx context.Context, path string, cfg *RebuildConfig) error {
	life, err := prepareInstalledLifecycle(path, cfg, true, nil)
	if err != nil {
		return err
	}
	return errors.Join(life.CheckRemovalRecipe(ctx), life.Close())
}

// CheckRemovalRecipe catches eclass drift before committing a removal.
// Discover functions without running the hooks. A missing legacy hook
// must not silently turn into a no-op default.
func (l *InstalledLifecycle) CheckRemovalRecipe(ctx context.Context) error {
	var missing []string
	for _, phase := range []string{"pkg_prerm", "pkg_postrm"} {
		if l.phases[phase] && !l.environmentPhases[phase] {
			missing = append(missing, phase)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	r := installedLifecycleDiscoveryRequest(l.requestForPhase(missing[0]))
	r.ID, r.Command, r.Phase = "legacy-removal-discovery", "discover_phases", ""
	events, err := runPhaseWorker(ctx, r, l.cfg, phaseproto.WorkerOptions{Isolation: phaseproto.IsolationPortage})
	if err != nil {
		return fmt.Errorf("cannot load stored removal recipe with current eclasses: %w", phaseExecutionError(r.Package.PF, "discover_phases", events, "", err))
	}
	found := make(map[string]bool)
	for _, event := range events {
		if event.Kind == "phase" {
			found[event.Message] = true
		}
	}
	for _, phase := range missing {
		if !found[phase] {
			return fmt.Errorf("stored removal recipe with current eclasses no longer defines %s", phase)
		}
	}
	return nil
}

func (l *InstalledLifecycle) skipRemovalPhase(phase string) bool {
	// An empty pkg_prerm would save a new overlay containing no functions.
	// The overlay would then displace the stored recipe needed for pkg_postrm.
	return l.noRemovalHooks || (phase == "pkg_prerm" && !l.phases[phase] && !l.environmentPhases[phase] &&
		l.phases["pkg_postrm"] && !l.environmentPhases["pkg_postrm"])
}

func (l *InstalledLifecycle) Run(ctx context.Context, phase string) error {
	return l.run(ctx, phase, nil)
}

// Configure connects the caller to the installed hook after preflight.
func (l *InstalledLifecycle) Configure(ctx context.Context, in, out, diagnostics *os.File) error {
	return l.run(ctx, "pkg_config", &phaseproto.ConfigConsole{Input: in, Output: out, Error: diagnostics})
}

func (l *InstalledLifecycle) run(ctx context.Context, phase string, console *phaseproto.ConfigConsole) error {
	if l.skipRemovalPhase(phase) {
		if phase != "pkg_prerm" && phase != "pkg_postrm" {
			return fmt.Errorf("installed lifecycle: unexpected removal phase %q", phase)
		}
		return nil
	}
	standalone := phase == "pkg_config" || phase == "pkg_info"
	if standalone && !l.HasPhase(phase) {
		return nil
	}
	if phase == "pkg_config" {
		if err := l.checkConfigDependencies(ctx); err != nil {
			return err
		}
	}
	request := l.requestForPhase(phase)
	if request.Environment == "" && l.prepareRecipe != nil {
		var err error
		request, err = l.prepareRecipe(request)
		if err != nil {
			return fmt.Errorf("installed lifecycle %s: stored recipe: %w", phase, err)
		}
	}
	request.ID = strings.NewReplacer("/", "-", ".", "-").Replace(request.Package.Category + "-" + request.Package.PF + "-" + phase)
	request.Phase = phase
	// PMS §9.1. Standalone hooks neither consume nor replace state
	// passed between phases of a removal or installation.
	if standalone {
		request.EnvironmentOverlay = ""
	} else if phase != "pkg_pretend" {
		request.SaveEnvironment = filepath.Join(l.workDir, "lifecycle.environment")
	}
	request = applyPortageLifecyclePolicy(request, phase)
	l.cfg.firePhaseStart(phase)
	events, err := runPhaseWorker(ctx, request, l.cfg, phaseproto.WorkerOptions{Isolation: phaseproto.IsolationPortage, DurableLog: l.log, Console: console})
	l.cfg.phaseNotices(events)
	l.cfg.firePhaseEnd(phase, err)
	if err != nil {
		var details []string
		for _, event := range events {
			if event.Kind == "log" && event.Message != "" {
				details = append(details, event.Message)
			}
		}
		return fmt.Errorf("installed lifecycle %s: %w%s", phase, err, lifecycleDetails(details))
	}
	if request.SaveEnvironment != "" {
		l.request.EnvironmentOverlay = request.SaveEnvironment
	}
	return nil
}

// The environment is already in memory. Walk its lines without copying
// the snapshot or imposing a separate limit on each declaration.
func legacyLifecycleFunctions(environment []byte) map[string]bool {
	functions := make(map[string]bool)
	for name := range lifecycleFunctionCounts(environment) {
		functions[name] = true
	}
	return functions
}

func lifecycleFunctionCounts(environment []byte) map[string]int {
	functions := make(map[string]int)
	for raw := range bytes.Lines(environment) {
		declaration := bytes.TrimSpace(raw)
		if !bytes.HasPrefix(declaration, []byte("pkg_")) && !bytes.HasPrefix(declaration, []byte("function pkg_")) {
			continue
		}
		line := string(declaration)
		for _, phase := range []string{"pkg_pretend", "pkg_setup", "pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm", "pkg_config", "pkg_info", "pkg_nofetch"} {
			if line == phase+" ()" || line == phase+"()" || line == "function "+phase+" ()" || line == "function "+phase+"()" {
				functions[phase]++
			}
		}
	}
	return functions
}

func lifecycleDetails(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.Join(lines, "\n")
}

func (l *InstalledLifecycle) Close() error {
	if l.workDir == "" {
		return nil
	}
	var logErr error
	if l.log != nil {
		logErr = l.log.Finalize(l.cfg.CompressLogs)
	}
	removeErr := os.RemoveAll(l.workDir)
	if logErr != nil {
		return logErr
	}
	return removeErr
}

func readInstalledValue(vdbPath, name string) string {
	data, _ := os.ReadFile(filepath.Join(vdbPath, name))
	return string(data)
}
