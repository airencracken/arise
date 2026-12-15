package rebuild

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/phaseproto"
)

func (cfg *RebuildConfig) validatePrefix() error {
	prefix, err := phaseproto.NormalizePrefix(cfg.EPrefix)
	if err != nil || prefix == "" {
		return err
	}
	if !cfg.PhaseProtocol {
		return fmt.Errorf("rebuild: EPREFIX requires the phase protocol")
	}
	if !filepath.IsAbs(cfg.RootDir) || filepath.Clean(cfg.RootDir) == "/" && !cfg.BuildOnly {
		return fmt.Errorf("rebuild: live Prefix merges are not supported")
	}
	if filepath.Clean(cfg.VdbDir) != filepath.Join(cfg.RootDir, prefix, "var/db/pkg") {
		return fmt.Errorf("rebuild: EPREFIX requires the VDB under ROOT plus EPREFIX")
	}
	return nil
}

// Check only the ancestors of ED. No sibling outside that tree can be part of
// a Prefix package. A symlink in that chain cannot designate the image root.
func checkPrefixImage(image, prefix string) error {
	prefix, err := phaseproto.NormalizePrefix(prefix)
	if err != nil || prefix == "" {
		return err
	}
	for _, component := range strings.Split(strings.TrimPrefix(prefix, "/"), "/") {
		entries, err := os.ReadDir(image)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return nil
		}
		if len(entries) != 1 || entries[0].Name() != component || !entries[0].IsDir() {
			return fmt.Errorf("rebuild: staged image contains files outside EPREFIX %q or a non-directory prefix", prefix)
		}
		image = filepath.Join(image, component)
	}
	return nil
}
