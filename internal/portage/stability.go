package portage

import (
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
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

// Evaluate the declared keywords and the PMS "all stable keywords replaced
// by testing keywords" condition in the same pass. Unlike ACCEPT_KEYWORDS,
// an ebuild's -* describes only unlisted architectures (PMS 7.3.3).
func keywordStatus(keywords, arch string, accepted []string) (visible, stable bool) {
	if !depstring.ValidKeywordName(arch) {
		return false, false
	}
	anyStable := slices.Contains(accepted, "*")
	anyTesting := slices.Contains(accepted, "~*")
	visible = slices.Contains(accepted, "**")
	testingVisible := visible
	// A named negative removes earlier declarations of that architecture.
	// Walk backwards so a later explicit addition still wins.
	var removed map[string]bool
	for _, kw := range slices.Backward(strings.Fields(keywords)) {
		if kw == "-*" {
			continue
		}
		if !depstring.ValidKeyword(kw) {
			return false, false
		}
		if kw[0] == '-' {
			if removed == nil {
				removed = make(map[string]bool)
			}
			removed[kw[1:]] = true
			continue
		}
		if removed[kw] {
			continue
		}
		if kw[0] == '~' {
			testing := anyTesting || slices.Contains(accepted, kw)
			testingVisible = testingVisible || testing
			visible = visible || testing
		} else {
			testingVisible = testingVisible || anyTesting || slices.Contains(accepted, "~"+kw)
			visible = visible || anyStable || slices.Contains(accepted, kw)
		}
	}
	return visible, visible && !testingVisible
}
