package atom

import "strings"

// TildeMatch checks if version v satisfies the ~ operator constraint c.
// Gentoo's ~ operator ignores only the package revision: ~pkg-1.2 matches
// pkg-1.2 and pkg-1.2-rN, but it must not admit pkg-1.2.1.
func TildeMatch(v, c *Version) bool {
	if v == nil || c == nil {
		return false
	}
	vBase := *v
	cBase := *c
	vBase.Revision = -1
	cBase.Revision = -1
	return vBase.Compare(&cBase) == 0
}

// GlobMatch implements Portage's =* normalized literal-prefix rule. Matching
// stops on a version-part boundary, so 1* matches 1.0 but not 10, and textual
// component distinctions such as 1.2 versus 1.02 remain significant.
func GlobMatch(v, c *Version) bool {
	if v == nil || c == nil {
		return false
	}
	candidate := normalizeGlobVersion(v.Raw)
	prefix := strings.TrimSuffix(normalizeGlobVersion(c.Raw), "*")
	if prefix == "" || !strings.HasPrefix(candidate, prefix) {
		return false
	}
	if len(candidate) == len(prefix) {
		return true
	}
	next := candidate[len(prefix)]
	last := prefix[len(prefix)-1]
	return next == '.' || next == '_' || next == '-' || isASCIIDigit(last) != isASCIIDigit(next)
}

func normalizeGlobVersion(raw string) string {
	star := strings.HasSuffix(raw, "*")
	base := strings.TrimSuffix(raw, "*")
	i := 0
	for i < len(base) && base[i] == '0' {
		i++
	}
	base = base[i:]
	if base == "" || !isASCIIDigit(base[0]) {
		base = "0" + base
	}
	if star {
		base += "*"
	}
	return base
}

func isASCIIDigit(value byte) bool {
	return value >= '0' && value <= '9'
}
