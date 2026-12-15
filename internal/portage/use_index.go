package portage

// UseIndex narrows the ordered policy rules for one immutable resolver
// configuration. Slot, version and repository matching still happens per CPV.
type UseIndex struct {
	normal, stable                            Config
	use, force, mask, stableForce, stableMask map[string][]PackageUseRule
}

func indexUseRules(rules []PackageUseRule) map[string][]PackageUseRule {
	groups := make(map[string][]PackageUseRule)
	for _, rule := range rules {
		if rule.Atom == "*/*" {
			// Keep the full list for mixed global/package rules so that a
			// wildcard between two specific overrides keeps its position.
			return nil
		}
		if parsed, ok := cachedGentoolingPolicyAtom(rule.Atom); ok {
			cp := parsed.Category + "/" + parsed.Package
			groups[cp] = append(groups[cp], rule)
		}
	}
	return groups
}

func (cfg *Config) NewUseIndex() *UseIndex {
	if cfg.profile != nil {
		// Loaded profiles already have ordered indexes for both variants.
		return &UseIndex{normal: *cfg, stable: *cfg, use: indexUseRules(cfg.PackageUseRules)}
	}
	idx := &UseIndex{
		normal: *cfg, stable: *cfg,
		use:         indexUseRules(cfg.PackageUseRules),
		force:       indexUseRules(cfg.PackageUseForceRules),
		mask:        indexUseRules(cfg.PackageUseMaskRules),
		stableForce: indexUseRules(cfg.PackageUseStableForceRules),
		stableMask:  indexUseRules(cfg.PackageUseStableMaskRules),
	}
	idx.stable.UseForce = applyOrderedChanges(cfg.UseForce, cfg.UseStableForce)
	idx.stable.UseMask = applyOrderedChanges(cfg.UseMask, cfg.UseStableMask)
	idx.stable.UseStableForce = nil
	idx.stable.UseStableMask = nil
	return idx
}

// Apply visits assignments in policy order without allocating a full global
// USE map for every candidate.
func (idx *UseIndex) Apply(cp, cpv, slot, repo string, stable bool, assign func(string, bool)) {
	cfg := idx.normal
	if stable {
		cfg = idx.stable
	}
	if idx.use != nil && len(cfg.PackageUseRules) != 0 {
		cfg.PackageUseRules = idx.use[cp]
		cfg.PackageUse = nil // An empty bucket must not activate legacy map fallback.
	}
	if idx.mask != nil {
		cfg.PackageUseMaskRules = idx.mask[cp]
	}
	if idx.force != nil {
		cfg.PackageUseForceRules = idx.force[cp]
	}
	if idx.stableMask != nil {
		cfg.PackageUseStableMaskRules = idx.stableMask[cp]
	}
	if idx.stableForce != nil {
		cfg.PackageUseStableForceRules = idx.stableForce[cp]
	}
	cfg.applyUseForStability(cp, cpv, slot, repo, stable, assign)
}
