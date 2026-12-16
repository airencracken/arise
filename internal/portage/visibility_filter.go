package portage

// VisibilityFilter narrows checks during a whole-repository scan. A wildcard
// or an unparsed atom must retain the normal full policy evaluation.
func (cfg *Config) VisibilityFilter(arch string) func(cp, cpv, slot, repo, keywords string) bool {
	status := cfg.VisibilityStatusFilter(arch)
	return func(cp, cpv, slot, repo, keywords string) bool {
		return status(cp, cpv, slot, repo, keywords).Accepted
	}
}

// VisibilityStatusFilter also returns stability for consumers of stable-only USE rules.
func (cfg *Config) VisibilityStatusFilter(arch string) func(cp, cpv, slot, repo, keywords string) KeywordStatus {
	if cfg == nil {
		return func(string, string, string, string, string) KeywordStatus { return KeywordStatus{Accepted: true} }
	}
	masked := map[string]bool{}
	fullMask := false
	add := func(raw string) {
		if cp, ok := policyRuleCP(raw); ok {
			masked[cp] = true
		} else {
			fullMask = true
		}
	}
	for _, rule := range cfg.PackageMaskRules {
		add(rule.Atom)
	}
	for _, raw := range cfg.PackageMask {
		add(raw)
	}
	rules := indexUseRules(cfg.PackageAcceptKeywordRules)
	return func(cp, cpv, slot, repo, keywords string) KeywordStatus {
		if (fullMask || masked[cp]) && cfg.PackageMaskStatus(cpv, slot, repo).Masked {
			return KeywordStatus{}
		}
		local := *cfg
		if rules != nil && len(cfg.PackageAcceptKeywordRules) > 0 {
			local.PackageAcceptKeywordRules = rules[cp]
			local.PackageAcceptKeywords = nil
		}
		return local.KeywordStatusFor(cpv, slot, repo, keywords, arch)
	}
}
