package rebuild

import (
	"bytes"
	"context"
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

// InstalledLifecycle executes package hooks from the environment persisted in
// an installed VDB entry. It deliberately does not re-source current eclasses.
type InstalledLifecycle struct {
	record            string
	request           phaseproto.Request
	log               *phaseproto.PackageLog
	workDir           string
	cfg               *RebuildConfig
	phases            map[string]bool
	environmentPhases map[string]bool
	noRemovalHooks    bool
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
	if err != nil {
		return nil, err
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
	request, err = phaseproto.ApplyPackagePolicy(request, phaseproto.PackagePolicy{Use: installedUse, Configuration: cfg.PortageConfig, Repositories: repositories, Repository: repository,
		ConfigRoot: cfg.ConfigRoot, CPV: category + "/" + pf, Category: category, PN: a.Package, P: pf, PR: "r0", Slot: slot,
		WorkDir: request.WorkDir, BuildDir: request.BuildDir, EPrefix: cfg.EPrefix, RootDir: cfg.RootDir, SysrootDir: sysroot, BrootDir: phaseBroot(broot), TempDir: request.TempDir, HomeDir: request.HomeDir})
	if err != nil {
		return fail(fmt.Errorf("installed lifecycle: policy: %w", err))
	}
	request.ImplicitIUSE = effective
	request.HasVersion, err = preflightHasVersionQueries(environment, eb, repositories, repository, cfg.queryVDBs(eb.EAPI), cfg.HasVersion)
	if err != nil {
		return fail(fmt.Errorf("installed lifecycle: has_version queries: %w", err))
	}
	request.BestVersion = preflightBestVersions(cfg.queryVDBs(eb.EAPI))
	definedPhases := strings.Fields(readInstalledValue(vdbPath, "DEFINED_PHASES"))
	phases := make(map[string]bool, len(definedPhases))
	for _, name := range definedPhases {
		if phase := ebuild.PhaseFunction(name); phase != "" {
			phases[phase] = true
		}
	}
	// Old or synthetic VDB records may predate DEFINED_PHASES. Direct
	// definitions in the stored ebuild remain a safe compatibility fallback.
	if len(definedPhases) == 0 {
		for phase := range eb.RawPhases {
			phases[phase] = true
		}
	}
	if phaseproto.HasCompleteSavedEnvironment(snapshot) {
		// Complete snapshots are authoritative even when a build phase added
		// or deliberately removed hooks after the static metadata pass.
		phases = environmentPhases
	}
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
		environmentPhases: environmentPhases, noRemovalHooks: noRemovalHooks,
	}, nil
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
	if phase == "pkg_config" {
		if !l.HasPhase(phase) {
			return nil
		}
		if err := l.checkConfigDependencies(ctx); err != nil {
			return err
		}
	}
	request := l.requestForPhase(phase)
	request.ID = strings.NewReplacer("/", "-", ".", "-").Replace(request.Package.Category + "-" + request.Package.PF + "-" + phase)
	request.Phase = phase
	// PMS 9.1 and 9.1.2. Standalone configuration always starts from
	// the installed environment. Never save answers to a phase overlay.
	if phase == "pkg_config" {
		request.EnvironmentOverlay = ""
	}
	if phase != "pkg_pretend" && phase != "pkg_config" {
		request.SaveEnvironment = filepath.Join(l.workDir, "lifecycle.environment")
	}
	request = applyPortageLifecyclePolicy(request, phase)
	l.cfg.firePhaseStart(phase)
	events, err := runPhaseWorker(ctx, request, l.cfg, phaseproto.WorkerOptions{Isolation: phaseproto.IsolationPortage, DurableLog: l.log, Console: console})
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
