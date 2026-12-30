package atom

// MatchesVersion evaluates the version part of a dependency or package
// identity. A bare CPV names a specific version, a bare CP accepts any.
func (a *Atom) MatchesVersion(candidate *Version) bool {
	if a.Version == nil {
		return a.Op == OpNone
	}
	if candidate == nil {
		return false
	}
	switch a.Op {
	case OpNone, OpEq:
		return candidate.Compare(a.Version) == 0
	case OpLess:
		return candidate.Compare(a.Version) < 0
	case OpLessEq:
		return candidate.Compare(a.Version) <= 0
	case OpGt:
		return candidate.Compare(a.Version) > 0
	case OpGtEq:
		return candidate.Compare(a.Version) >= 0
	case OpTilde:
		return TildeMatch(candidate, a.Version)
	case OpEqGlob:
		return GlobMatch(candidate, a.Version)
	default:
		return false
	}
}

// TildeMatch checks if version v satisfies the ~ operator constraint c.
// Gentoo's ~ operator ignores only the package revision: ~pkg-1.2 matches
// pkg-1.2 and pkg-1.2-rN, but it must not admit pkg-1.2.1.
func TildeMatch(v, c *Version) bool {
	if v == nil || c == nil {
		return false
	}
	return v.compareBase(c, false) == 0
}

// GlobMatch uses normal version comparison up to the specified component
// (PMS 8.3.1 and appendix C). A revision is the last possible component.
func GlobMatch(v, c *Version) bool {
	if v == nil || c == nil {
		return false
	}
	if c.Revision >= 0 {
		return v.Compare(c) == 0
	}
	return v.compareBase(c, true) == 0
}

func isASCIIDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

// UseDependenciesMatch checks USE constraints against the declared flag domain.
// Defaults apply only to absent flags. A nil caller has no enabled flags.
func UseDependenciesMatch(requirements []UseFlag, enabled, declared, caller map[string]bool) bool {
	for _, requirement := range requirements {
		required := requirement.Enabled
		constrained := true
		if requirement.Conditional {
			trigger := caller[requirement.Name]
			if requirement.Negated {
				trigger = !trigger
			}
			constrained = trigger
			required = !requirement.Negated
		} else if requirement.Equal {
			required = caller[requirement.Name]
			if requirement.Negated {
				required = !required
			}
		}
		if !constrained {
			continue
		}
		actual, exists := enabled[requirement.Name]
		if !declared[requirement.Name] {
			if requirement.Default == nil {
				return false
			}
			actual, exists = *requirement.Default, true
		}
		if !exists {
			actual = false
		}
		if actual != required {
			return false
		}
	}
	return true
}

// MatchesProvider tests the version, slot and origin of a candidate whose
// package name already matched. USE depends on the provider's flag state.
func (a *Atom) MatchesProvider(version *Version, slot, subslot, repository string) bool {
	return (a.Repo == "" || a.Repo == repository) &&
		(a.Slot == "" || a.Slot == slot) &&
		(a.Subslot == "" || a.Subslot == EffectiveSubslot(slot, subslot)) &&
		a.MatchesVersion(version)
}

// ResolveUseDependencies evaluates conditional and equality USE requirements
// against the parent package without changing the input atom.
func ResolveUseDependencies(input *Atom, parentUse map[string]bool) *Atom {
	if input == nil || len(input.UseFlags) == 0 {
		return input
	}
	resolved := *input
	resolved.UseFlags = make([]UseFlag, 0, len(input.UseFlags))
	for _, flag := range input.UseFlags {
		if flag.Conditional {
			parentEnabled := parentUse[flag.Name]
			applies := parentEnabled
			if flag.Negated {
				applies = !parentEnabled
			}
			if !applies {
				continue
			}
			flag.Enabled = !flag.Negated
			flag.Conditional, flag.Negated = false, false
		}
		if flag.Equal {
			flag.Enabled = parentUse[flag.Name]
			if flag.Negated {
				flag.Enabled = !flag.Enabled
			}
			flag.Equal, flag.Negated = false, false
		}
		resolved.UseFlags = append(resolved.UseFlags, flag)
	}
	return &resolved
}
