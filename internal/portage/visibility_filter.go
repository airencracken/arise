package portage

// VisibilityFilter narrows checks during a whole-repository scan. A wildcard
// or an unparsed atom must retain the normal full policy evaluation.
func (cfg *Config) VisibilityFilter(arch string) func(cp, cpv, slot, repo, keywords string) bool {
	if cfg == nil {
		return func(string, string, string, string, string) bool { return true }
	}
	masked := map[string]bool{}
	fullMask := false
	add := func(raw string) {
		if a, ok := cachedGentoolingPolicyAtom(raw); ok && raw != "*/*" {
			masked[a.Category+"/"+a.Package] = true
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
	for _, rule := range cfg.PackageAcceptKeywordRules {
		if _, ok := cachedGentoolingPolicyAtom(rule.Atom); !ok {
			rules = nil
			break
		}
	}
	return func(cp, cpv, slot, repo, keywords string) bool {
		if (fullMask || masked[cp]) && cfg.PackageMaskStatus(cpv, slot, repo).Masked {
			return false
		}
		local := *cfg
		if rules != nil && len(cfg.PackageAcceptKeywordRules) > 0 {
			local.PackageAcceptKeywordRules = rules[cp]
			local.PackageAcceptKeywords = nil
		}
		return local.KeywordAcceptedFor(cpv, slot, repo, keywords, arch)
	}
}
