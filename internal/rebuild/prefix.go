package rebuild

import (
	"fmt"
	"path/filepath"

	"github.com/airencracken/arise/internal/eprefix"
)

func (cfg *RebuildConfig) validatePrefix() error {
	prefix, err := eprefix.Normalize(cfg.EPrefix)
	if err != nil || prefix == "" {
		return err
	}
	if !cfg.PhaseProtocol {
		return fmt.Errorf("rebuild: EPREFIX requires the phase protocol")
	}
	if !filepath.IsAbs(cfg.RootDir) || filepath.Clean(cfg.RootDir) == "/" && !cfg.BuildOnly {
		return fmt.Errorf("rebuild: live Prefix merges are not supported")
	}
	return eprefix.CheckDatabase(cfg.RootDir, prefix, cfg.VdbDir)
}
