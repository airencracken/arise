package portage

import (
	"slices"
	"strings"
)

// StableKeywordFor implements PMS 5.2.11 and 5.2.12. A stable keyword
// must be necessary for acceptance, including across architectures.
func (cfg *Config) StableKeywordFor(cpv, slot, repo, keywords, arch string) bool {
	if cfg == nil {
		return false
	}
	accepted := cfg.EffectiveAcceptedKeywordsFor(cpv, slot, repo, arch)
	if slices.Contains(accepted, "**") || slices.Contains(accepted, "~*") {
		return false
	}
	values := strings.Fields(keywords)
	if strings.Contains(keywords, "-") {
		values = applyOrderedChanges(nil, values)
	}
	stable := false
	for _, keyword := range values {
		name := strings.TrimPrefix(keyword, "~")
		if slices.Contains(accepted, "~"+name) {
			return false
		}
		if name == keyword && (slices.Contains(accepted, name) || slices.Contains(accepted, "*")) {
			stable = true
		}
	}
	return stable
}
