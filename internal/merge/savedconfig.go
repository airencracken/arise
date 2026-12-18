package merge

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// SavedConfigChange describes a versioned savedconfig payload, never an
// arbitrary edit to /etc/portage. A removal has no source in the image.
type SavedConfigChange struct {
	CP, CPV        string
	Target, Source string
	Mode           os.FileMode
	MD5            string
}

// Deliver changes only after the journal commits, before post-install hooks.
// The image is still available to fingerprint the exact expected bytes.
func (cfg *MergeConfig) trackSavedConfig() {
	notify, after := cfg.OnSavedConfig, cfg.AfterCommit
	var changes []SavedConfigChange
	cfg.OnSavedConfig = func(change SavedConfigChange) {
		changes = append(changes, change)
	}
	cfg.AfterCommit = func() error {
		for _, change := range changes {
			notify(change)
		}
		if after != nil {
			return after()
		}
		return nil
	}
}

func (cfg MergeConfig) savedConfig(target, source string, mode os.FileMode, digest string) {
	if cfg.OnSavedConfig == nil || !strings.Contains(target, "/savedconfig/") && !strings.HasSuffix(target, "/savedconfig") {
		return
	}
	base := filepath.Join(cfg.RootDir, cfg.EPrefix, "etc/portage/savedconfig")
	category := filepath.Join(base, cfg.Category)
	pf := cfg.Package + "-" + cfg.Version
	if source == "" {
		pf = filepath.Base(cfg.ReplacedVDBPath)
		if _, pn, version, err := atom.SplitCPV(cfg.Category + "/" + pf); err != nil || pn != cfg.Package || version == "" {
			return
		}
	}
	pkg := filepath.Join(category, pf)
	if target == pkg || strings.HasPrefix(target, pkg+"/") || mode.IsDir() && (target == base || target == category) {
		cp := cfg.Category + "/" + cfg.Package
		cfg.OnSavedConfig(SavedConfigChange{CP: cp, CPV: cp + "-" + cfg.Version, Target: target, Source: source, Mode: mode, MD5: digest})
	}
}
