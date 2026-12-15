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
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

func verifyBinaryHooks(info *binpkg.BinPkgInfo, metadata map[string]string, environment []byte, cfg *RebuildConfig) error {
	if !cfg.BinaryPackageRequireSignature || !filepath.IsAbs(cfg.BinaryPackageTrustedKeyring) || !binpkg.IsGPKG(info.Path) || metadata["ARISE_PHASE_ENV_ABI"] != portage.PhaseEnvironmentABI || !cfg.PhaseProtocol {
		return fmt.Errorf("binary hooks require a trusted signed Arise GPKG and phase protocol")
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
	header, phases, err := phaseproto.ParseSavedEnvironmentHeader(environment)
	if err != nil || header == nil {
		return fmt.Errorf("missing or invalid complete binary hook environment")
	}
	declared := map[string]bool{}
	for _, name := range strings.Fields(info.DefinedPhases) {
		declared["pkg_"+strings.TrimPrefix(name, "pkg_")] = true
	}
	for _, name := range []string{"pkg_preinst", "pkg_postinst", "pkg_pretend", "pkg_setup", "pkg_prerm", "pkg_postrm"} {
		if declared[name] != phases[name] {
			return fmt.Errorf("binary phase %s differs from saved environment", name)
		}
	}
	return info.CheckLifecycle(true)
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
	for _, name := range []string{pf + ".ebuild", "environment.bz2", "repository", "USE", "SLOT", "DEFINED_PHASES"} {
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
	l, err := OpenInstalledLifecycle(dir, cfg)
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
	if l.HasPhase("pkg_preinst") {
		if err := l.Run(ctx, "pkg_preinst"); err != nil {
			return nil, err
		}
		if err := checkWorkDirSymlinks(image, l.workDir); err != nil {
			return nil, err
		}
		m.Environment, err = savedProtocolEnvironment(l.request)
		if err != nil {
			return nil, err
		}
	}
	if l.HasPhase("pkg_postinst") {
		m.AfterCommit = func() error {
			if err := l.Run(ctx, "pkg_postinst"); err != nil {
				return err
			}
			return errors.Join(saveInstalledProtocolEnvironment(m.VdbPath(), l.request), refreshLiveEnvironment(cfg))
		}
	}
	ready = true
	return l, nil
}
