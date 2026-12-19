package rebuild

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

func (cfg *RebuildConfig) trustedBinaryHooks(info *binpkg.BinPkgInfo) bool {
	return cfg.BinaryPackageRequireSignature && filepath.IsAbs(cfg.BinaryPackageTrustedKeyring) &&
		binpkg.IsGPKG(info.Path) && binpkg.BinaryExecutionABIError(info.PhaseEnvABI) == nil && cfg.PhaseProtocol
}

func verifyBinaryHooks(info *binpkg.BinPkgInfo, metadata map[string]string, environment []byte, cfg *RebuildConfig) error {
	if !cfg.trustedBinaryHooks(info) || metadata["ARISE_PHASE_ENV_ABI"] != info.PhaseEnvABI {
		return fmt.Errorf("binary hooks require a trusted signed GPKG and phase protocol")
	}
	if metadata["CATEGORY"] != info.Category || metadata["PF"] != info.Package+"-"+info.Version || metadata["DEFINED_PHASES"] != info.DefinedPhases {
		return fmt.Errorf("binary hook identity mismatch")
	}
	for _, name := range []string{metadata["PF"] + ".ebuild", "repository"} {
		if strings.TrimSpace(metadata[name]) == "" {
			return fmt.Errorf("binary lifecycle requires %s", name)
		}
	}
	if strings.TrimSpace(metadata["repository"]) != info.Repository || metadata["EAPI"] != info.EAPI {
		return fmt.Errorf("binary hook repository or EAPI mismatch")
	}
	if ebuild.HeaderEAPI(metadata[metadata["PF"]+".ebuild"]) != info.EAPI {
		return fmt.Errorf("stored ebuild EAPI differs from binary metadata")
	}
	if info.PhaseEnvABI == "" {
		if _, ok := metadata["ARISE_PHASE_ENV_ABI"]; ok {
			return fmt.Errorf("empty binary phase ABI")
		}
		return verifyPortageHooks(metadata, environment)
	}
	header, phases, err := phaseproto.ParseSavedEnvironmentHeader(environment)
	if err != nil || header == nil {
		return fmt.Errorf("missing or invalid complete binary hook environment")
	}
	return verifyBinaryPhaseTable(info.DefinedPhases, phases)
}

var binaryHookNames = []string{"pkg_pretend", "pkg_setup", "pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm"}

func (l *InstalledLifecycle) requireBinaryHooks() {
	for _, name := range binaryHookNames {
		if l.HasPhase(name) {
			l.request.RequiredHooks = append(l.request.RequiredHooks, name)
		}
	}
}

func verifyBinaryPhaseTable(names string, phases map[string]bool) error {
	declared := map[string]bool{}
	for _, name := range strings.Fields(names) {
		declared["pkg_"+strings.TrimPrefix(name, "pkg_")] = true
	}
	for _, name := range binaryHookNames {
		if declared[name] != phases[name] {
			return fmt.Errorf("binary phase %s differs from saved environment", name)
		}
	}
	return nil
}

// Materialize only the signed metadata required by the installed-phase
// worker. The stored ebuild supplies package identity. The complete saved
// environment supplies the hooks, without sourcing repository eclasses.
func prepareBinaryHooks(ctx context.Context, cfg *RebuildConfig, info *binpkg.BinPkgInfo, image string, files map[string][]byte, m *merge.MergeConfig) (*InstalledLifecycle, error) {
	base, err := os.MkdirTemp(cfg.WorkDirBase, "hooks-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(base)
	pf := info.Package + "-" + info.Version
	dir := filepath.Join(base, info.Category, pf)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	for _, name := range []string{pf + ".ebuild", "EAPI", "repository", "USE", "SLOT", "DEFINED_PHASES"} {
		if len(files[name]) == 0 && name != "USE" {
			return nil, fmt.Errorf("binary lifecycle requires %s", name)
		}
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0600); err != nil {
			return nil, err
		}
	}
	// Older packages omit the domain. Preserve an explicitly empty one.
	if domain, ok := files["IUSE_EFFECTIVE"]; ok {
		if err := os.WriteFile(filepath.Join(dir, "IUSE_EFFECTIVE"), domain, 0600); err != nil {
			return nil, err
		}
	}
	l, err := openLifecycle(dir, cfg, false, m.Environment)
	if err != nil {
		return nil, err
	}
	if l.request.EAPI != info.EAPI {
		l.Close()
		return nil, fmt.Errorf("stored ebuild EAPI differs from binary metadata")
	}
	ready := false
	defer func() {
		if !ready {
			l.Close()
		}
	}()
	// Keep the ebuild file available inside the worker after the temporary VDB is gone.
	l.request.Ebuild = filepath.Join(l.workDir, pf+".ebuild")
	if err := os.WriteFile(l.request.Ebuild, files[pf+".ebuild"], 0600); err != nil {
		return nil, err
	}
	l.request.ImageDir = image
	l.request.Env["MERGE_TYPE"] = "binary"
	l.request.Env["REPLACING_VERSIONS"] = ""
	if m.ReplacedVDBPath != "" {
		old, err := atom.Parse(info.Category + "/" + filepath.Base(m.ReplacedVDBPath))
		if err != nil || old.Version == nil || old.Package != info.Package {
			return nil, fmt.Errorf("invalid replaced binary package identity %q", m.ReplacedVDBPath)
		}
		l.request.Env["REPLACING_VERSIONS"] = old.Version.Raw
		if m.SameCPV != nil {
			l.request.Env["REPLACING_VERSIONS"] = info.Version + " " + old.Version.Raw
		}
	}
	if info.PhaseEnvABI == "" {
		if err := l.importPortageHooks(ctx, info.DefinedPhases); err != nil {
			return nil, err
		}
		if err := checkWorkDirSymlinks(image, l.workDir); err != nil {
			return nil, err
		}
		m.VDBMetadata["ARISE_PHASE_ENV_ABI"] = portage.PhaseEnvironmentABI
	}
	l.requireBinaryHooks()
	// PMS 9.2. Binary installs omit the source phases. A declared setup
	// can change the environment even when there is no pre-install hook.
	for _, phase := range []string{"pkg_pretend", "pkg_setup", "pkg_preinst"} {
		if !l.HasPhase(phase) {
			continue
		}
		if err := l.Run(ctx, phase); err != nil {
			return nil, err
		}
		if err := checkWorkDirSymlinks(image, l.workDir); err != nil {
			return nil, err
		}
	}
	if l.request.EnvironmentOverlay != "" {
		m.Environment, err = savedProtocolEnvironment(l.request)
		if err != nil {
			return nil, err
		}
	}
	if l.HasPhase("pkg_postinst") {
		m.AfterCommit = func() error {
			if err := l.Run(cfg.binaryCommitContext(ctx), "pkg_postinst"); err != nil {
				return err
			}
			return errors.Join(saveInstalledProtocolEnvironment(m.VdbPath(), l.request), refreshLiveEnvironment(cfg))
		}
	}
	ready = true
	return l, nil
}

func (cfg *RebuildConfig) binaryCommitContext(ctx context.Context) context.Context {
	if cfg.PostCommitContext != nil {
		return cfg.PostCommitContext
	}
	return ctx
}

// Prepare both predecessors before running any incoming hook. Only complete
// installed snapshots can supply removal functions on the binary path.
func (cfg *RebuildConfig) binaryRemovalHooks(ctx context.Context, old binaryPredecessor, version string, target *merge.SlotReplacement) (*InstalledLifecycle, error) {
	if old.snapshot == nil {
		return nil, nil
	}
	l, err := openLifecycle(old.path, cfg, true, old.snapshot)
	if err != nil {
		return nil, err
	}
	if l.request.Package.PF != filepath.Base(old.path) || l.request.EAPI != old.eapi {
		return nil, errors.Join(fmt.Errorf("installed binary removal identity or environment changed for %s", old.path), l.Close())
	}
	// The hook belongs to the departing package, but MERGE_TYPE
	// describes the incoming install, even for the second predecessor.
	l.request.Env["MERGE_TYPE"] = "binary"
	l.request.Env["REPLACED_BY_VERSION"] = version
	if old.portagePhases != "" {
		if err := l.importPortageHooks(ctx, old.portagePhases); err != nil {
			return nil, errors.Join(err, l.Close())
		}
	}
	l.requireBinaryHooks()
	if l.HasPhase("pkg_prerm") {
		target.BeforeRemoval = func() error { return l.Run(ctx, "pkg_prerm") }
	}
	if l.HasPhase("pkg_postrm") {
		target.AfterRemoval = func() error { return l.Run(cfg.binaryCommitContext(ctx), "pkg_postrm") }
	}
	return l, nil
}
