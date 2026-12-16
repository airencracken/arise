package planvalidate

import (
	"strings"

	"github.com/airencracken/arise/internal/depstring"
	eapis "github.com/airencracken/arise/internal/eapi"
)

func validateActionPolicy(policy Policy, actions []Action, violations *[]Violation) {
	for _, action := range actions {
		if action.Kind != ActionInstall {
			continue
		}
		pkg := action.Package
		if pkg.EAPI != "" && !eapis.Lookup(pkg.EAPI).Known {
			*violations = append(*violations, violation("unsupported-eapi", pkg.CPV, pkg.EAPI, "", "install target has an unrecognized EAPI"))
			continue
		}
		if pkg.Masked {
			*violations = append(*violations, violation(
				"masked-package", pkg.CPV, "", "", "install target is masked by frozen policy",
			))
		}
		if len(policy.SupportedEAPIs) != 0 && !contains(policy.SupportedEAPIs, pkg.EAPI) {
			*violations = append(*violations, violation(
				"unsupported-eapi", pkg.CPV, pkg.EAPI, "", "install target EAPI is not supported by frozen policy",
			))
		}
		// An explicit reset can produce an empty allowlist. Only fixtures
		// without any keyword policy omit this check.
		var acceptedKeywords []string
		if pkg.Policy.BaseKeyword != "" {
			acceptedKeywords = []string{pkg.Policy.BaseKeyword}
		}
		hasPolicy := len(acceptedKeywords)+len(policy.AcceptedKeywords)+len(pkg.Policy.KeywordChanges) > 0
		acceptedKeywords = applyPolicyChanges(acceptedKeywords, policy.AcceptedKeywords)
		acceptedKeywords = applyPolicyChanges(acceptedKeywords, pkg.Policy.KeywordChanges)
		if hasPolicy && !keywordAccepted(pkg.Keywords, acceptedKeywords) {
			*violations = append(*violations, violation(
				"keyword-policy-violation", pkg.CPV, strings.Join(pkg.Keywords, " "), "",
				"install target has no keyword accepted by frozen policy",
			))
		}
		if pkg.License != "" {
			validateLicense(policy, pkg, violations)
		}
	}
}

// Check the whole expression before short-circuiting a choice. A missing
// policy allows every license leaf, but cannot satisfy an empty any-of.
func validateLicense(policy Policy, pkg Package, violations *[]Violation) {
	var domain map[string]bool
	if pkg.IUseEffectiveKnown && eapis.Lookup(pkg.EAPI).Executable {
		domain = pkg.IUse
		if domain == nil {
			domain = map[string]bool{}
		}
	}
	node, err := depstring.ParseLicenseFor(pkg.License, domain)
	if err != nil {
		*violations = append(*violations, violation(
			"invalid-license-expression", pkg.CPV, pkg.License, "", err.Error(),
		))
		return
	}
	// An explicit group that expands to nothing still restricts policy.
	changes := append(append([]string(nil), policy.AcceptedLicenses...), pkg.Policy.LicenseChanges...)
	accepted := acceptedLicenseSet(expandLicenseGroups(changes, policy.LicenseGroups))
	if len(changes) == 0 {
		accepted["\x00*"] = true
	}
	if !licenseNodeAccepted(node, pkg.Use, accepted) {
		*violations = append(*violations, violation(
			"license-policy-violation", pkg.CPV, pkg.License, "",
			"install target license is not accepted by frozen policy",
		))
	}
}

func applyPolicyChanges(initial, changes []string) []string {
	result := append([]string(nil), initial...)
	for _, change := range changes {
		switch {
		case change == "-*":
			result = result[:0]
		case strings.HasPrefix(change, "-"):
			remove := strings.TrimPrefix(change, "-")
			filtered := result[:0]
			for _, item := range result {
				if item != remove {
					filtered = append(filtered, item)
				}
			}
			result = filtered
		default:
			if !contains(result, change) {
				result = append(result, change)
			}
		}
	}
	return result
}

func expandLicenseGroups(changes []string, groups map[string][]string) []string {
	var result []string
	var expand func(string, map[string]bool)
	expand = func(change string, active map[string]bool) {
		negative := strings.HasPrefix(change, "-")
		name := strings.TrimPrefix(change, "-")
		group := strings.TrimPrefix(name, "@")
		members, ok := groups[group]
		if !ok || !strings.HasPrefix(name, "@") || active[group] {
			result = append(result, change)
			return
		}
		active[group] = true
		for _, member := range members {
			if negative && !strings.HasPrefix(member, "-") {
				member = "-" + member
			}
			expand(member, active)
		}
		delete(active, group)
	}
	for _, change := range changes {
		expand(change, make(map[string]bool))
	}
	return result
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func keywordAccepted(keywords, accepted []string) bool {
	allowed := make(map[string]bool)
	acceptAll := false
	acceptStable := false
	acceptUnstable := false
	for _, item := range accepted {
		switch item {
		case "**":
			acceptAll = true
		case "*":
			acceptStable = true
		case "~*":
			acceptUnstable = true
		default:
			allowed[item] = true
		}
	}
	// Ebuild -* describes unlisted architectures. Only named negatives
	// remove earlier declarations. Validate even when ** admits an empty list.
	declared := make(map[string]bool, len(keywords))
	for _, keyword := range keywords {
		if !depstring.ValidKeyword(keyword) {
			return false
		}
		if name, negative := strings.CutPrefix(keyword, "-"); negative {
			delete(declared, name)
		} else {
			declared[keyword] = true
		}
	}
	if acceptAll {
		return true
	}
	for keyword := range declared {
		testing := strings.HasPrefix(keyword, "~")
		if allowed[keyword] || testing && acceptUnstable || !testing && acceptStable {
			return true
		}
	}
	return false
}

func acceptedLicenseSet(changes []string) map[string]bool {
	accepted := make(map[string]bool)
	acceptAll := false
	for _, change := range changes {
		switch {
		case change == "*":
			acceptAll = true
		case change == "-*":
			acceptAll = false
			clear(accepted)
		case strings.HasPrefix(change, "-"):
			accepted[strings.TrimPrefix(change, "-")] = false
		default:
			accepted[change] = true
		}
	}
	accepted["\x00*"] = acceptAll
	return accepted
}

func licenseNodeAccepted(node depstring.DepNode, use map[string]bool, accepted map[string]bool) bool {
	switch item := node.(type) {
	case nil:
		return true
	case *depstring.AtomDep:
		if decision, ok := accepted[item.Atom]; ok {
			return decision
		}
		return accepted["\x00*"]
	case *depstring.AllOfGroup:
		for _, child := range item.Children {
			if !licenseNodeAccepted(child, use, accepted) {
				return false
			}
		}
		return true
	case *depstring.AnyOfGroup:
		for _, child := range item.Children {
			if !depstring.InactiveChoice(child, use) && licenseNodeAccepted(child, use, accepted) {
				return true
			}
		}
		return false
	case *depstring.UseConditional:
		if depstring.InactiveChoice(item, use) {
			return true
		}
		for _, child := range item.Children {
			if !licenseNodeAccepted(child, use, accepted) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
