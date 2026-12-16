package portage

import (
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/gentooling"
)

// KeywordStatus ties profile stability to the policy that admitted a version.
type KeywordStatus struct {
	Accepted bool
	Stable   bool
}

func (cfg *Config) KeywordStatusFor(cpv, slot, repo, keywords, arch string) KeywordStatus {
	if cfg == nil {
		return KeywordStatus{Accepted: true}
	}
	_, _, version, err := atom.SplitCPV(cpv)
	if err != nil || version == "" {
		return KeywordStatus{}
	}
	visible, stable := keywordStatus(keywords, arch, cfg.EffectiveAcceptedKeywordsFor(cpv, slot, repo, arch))
	return KeywordStatus{Accepted: visible, Stable: stable}
}

func (cfg *Config) StableKeywordFor(cpv, slot, repo, keywords, arch string) bool {
	return cfg.KeywordStatusFor(cpv, slot, repo, keywords, arch).Stable
}

func (cfg *Config) KeywordAcceptedFor(cpv, slot, repo, keywords, arch string) bool {
	return cfg.KeywordStatusFor(cpv, slot, repo, keywords, arch).Accepted
}

// KeywordAccepted evaluates the global policy without a package-specific rule.
func (cfg *Config) KeywordAccepted(keywords, arch string) bool {
	if cfg == nil {
		return true
	}
	visible, _ := keywordStatus(keywords, arch, applyOrderedChanges([]string{arch}, cfg.ACCEPT_KEYWORDS))
	return visible
}

func keywordStatus(keywords, arch string, accepted []string) (visible, stable bool) {
	if !gentooling.ValidKeywordName(arch) {
		return false, false
	}
	return gentooling.EvaluateKeywords(strings.Fields(keywords), accepted)
}
