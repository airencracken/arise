package depstring

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/airencracken/gentooling"
)

var licenseName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9+_.-]*$`)

// ValidKeywordName checks a bare architecture name (PMS 3.1.8).
func ValidKeywordName(name string) bool {
	return gentooling.ValidKeywordName(name)
}

// ValidKeyword accepts a single ebuild KEYWORDS entry, including -*.
func ValidKeyword(keyword string) bool {
	return gentooling.ValidPackageKeyword(keyword)
}

// ValidLicenseName checks a single LICENSE token (PMS 3.1.7).
func ValidLicenseName(name string) bool { return licenseName.MatchString(name) }

// ValidateDeclarations checks ebuild tokens before any default or
// architecture prefixes are stripped (PMS 3.1 and 7.3).
func ValidateDeclarations(iuse, keywords string) error {
	for flag := range strings.FieldsSeq(iuse) {
		name := flag
		if flag[0] == '+' || flag[0] == '-' {
			name = flag[1:]
		}
		if !ValidUseName(name) {
			return fmt.Errorf("invalid IUSE declaration %.96q", flag)
		}
	}
	for keyword := range strings.FieldsSeq(keywords) {
		if !ValidKeyword(keyword) {
			return fmt.Errorf("invalid KEYWORDS entry %.96q", keyword)
		}
	}
	return nil
}

// ValidateMetadata checks the remaining PMS 8.2 specification fields.
// REQUIRED_USE and package atoms have their own grammars. License choices
// are validated here and evaluated separately by license policy.
func ValidateMetadata(domain map[string]bool, eapi, license, restrict, properties, srcURI, homepage string) error {
	if homepage != "" && (eapi == "7" || eapi == "8" || eapi == "9") {
		if err := gentooling.ValidateHomepage(homepage, eapi, domain); err != nil {
			return err
		}
	}
	for _, item := range [...]struct{ field, raw string }{
		{"LICENSE", license}, {"RESTRICT", restrict}, {"PROPERTIES", properties}, {"SRC_URI", srcURI},
	} {
		if item.raw == "" {
			continue
		}
		if err := walkMetadata(item.field, item.raw, eapi, domain, nil, nil); err != nil {
			return fmt.Errorf("%s: %w", item.field, err)
		}
	}
	return nil
}

// ParseLicenseFor validates every LICENSE alternative, even when inactive.
// A nil domain means that the effective flag declarations are unavailable.
func ParseLicenseFor(raw string, domain map[string]bool) (DepNode, error) {
	if err := walkMetadata("LICENSE", raw, "", domain, nil, nil); err != nil {
		return nil, err
	}
	return Parse(raw)
}

// EvaluatePolicyExpression resolves RESTRICT or PROPERTIES against the
// selected USE state for both plan display and phase execution.
func EvaluatePolicyExpression(raw string, use map[string]bool) ([]string, error) {
	node, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	var result []string
	var visit func(DepNode) error
	visit = func(current DepNode) error {
		switch value := current.(type) {
		case nil:
			return nil
		case *AtomDep:
			result = append(result, value.Atom)
			return nil
		case *AllOfGroup:
			for _, child := range value.Children {
				if err := visit(child); err != nil {
					return err
				}
			}
			return nil
		case *UseConditional:
			flag := strings.TrimPrefix(value.Flag, "!")
			enabled := use[flag]
			if strings.HasPrefix(value.Flag, "!") {
				enabled = !enabled
			}
			if enabled {
				for _, child := range value.Children {
					if err := visit(child); err != nil {
						return err
					}
				}
			}
			return nil
		default:
			return fmt.Errorf("unsupported policy group %T", current)
		}
	}
	if err := visit(node); err != nil {
		return nil, err
	}
	return result, nil
}

// VisitSources emits enabled URI and optional rename pairs in declaration
// order. A supplied EAPI also checks prefixes in inactive branches.
// The caller must discard any results if validation fails.
func VisitSources(raw, eapi string, use map[string]bool, visit func(uri, rename string) error) error {
	return walkMetadata("SRC_URI", raw, eapi, nil, use, visit)
}

// Whitespace separates elements. In particular, parentheses and question
// marks within a URL are data. Track each group's enabled state separately
// so a nested closing parenthesis cannot end its parent.
// VisitAllSources includes inactive branches when retaining offline sources.
func VisitAllSources(raw string, visit func(string, string) error) error {
	return walkBranches("SRC_URI", raw, "", nil, nil, visit, true)
}

func walkMetadata(field, raw, eapi string, domain, use map[string]bool, visit func(string, string) error) error {
	return walkBranches(field, raw, eapi, domain, use, visit, false)
}

func walkBranches(field, raw, eapi string, domain, use map[string]bool, visit func(string, string) error, all bool) error {
	sources := field == "SRC_URI"
	if !sources {
		if err := checkGroupSpacing(raw, false); err != nil {
			return err
		}
	}
	tokens := strings.Fields(raw)
	enabled := true
	var stack []bool
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		switch {
		case token == ")":
			if len(stack) == 0 || tokens[i-1] == "(" {
				return fmt.Errorf("unexpected or empty group at token %d", i+1)
			}
			enabled = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case token == "(":
			stack = append(stack, enabled)
		case token == "^^" || token == "??" || token == "||" && field != "LICENSE":
			return fmt.Errorf("unsupported group %q", token)
		case token == "||" || strings.HasSuffix(token, "?") && !strings.Contains(token, "://"):
			if i+1 == len(tokens) || tokens[i+1] != "(" {
				return fmt.Errorf("expected '(' after %.96q", token)
			}
			stack = append(stack, enabled)
			i++
			if token != "||" {
				flag, negated := strings.CutPrefix(strings.TrimSuffix(token, "?"), "!")
				if !ValidUseName(flag) {
					return fmt.Errorf("invalid condition %.96q", token)
				}
				if _, declared := domain[flag]; domain != nil && !declared {
					return fmt.Errorf("flag %.96q is not in IUSE_EFFECTIVE", flag)
				}
				enabled = enabled && use[flag] != negated
			}
		case token == "->":
			return fmt.Errorf("unexpected rename at token %d", i+1)
		case field == "LICENSE":
			if !ValidLicenseName(token) {
				return fmt.Errorf("invalid license name %.96q", token)
			}
			if visit != nil {
				if err := visit(token, ""); err != nil {
					return err
				}
			}
		case sources:
			if eapi != "" {
				if _, _, err := SourceLocation(token, eapi); err != nil {
					return err
				}
			}
			rename := ""
			if i+1 < len(tokens) && tokens[i+1] == "->" {
				if i+2 >= len(tokens) || !simpleRename(tokens[i+2]) {
					return fmt.Errorf("expected a simple filename after -> at token %d", i+2)
				}
				rename = tokens[i+2]
				i += 2
			}
			if (enabled || all) && visit != nil {
				if err := visit(token, rename); err != nil {
					return err
				}
			}
		}
	}
	if len(stack) != 0 {
		return fmt.Errorf("unterminated group")
	}
	return nil
}

func simpleRename(name string) bool {
	switch name {
	case ".", "..", "->", "(", ")", "||", "^^", "??":
		return false
	}
	return !strings.ContainsAny(name, "/\x00")
}

// SourceLocation separates a PMS 7.3.2 exception from the protocol. A
// plus sign in a local filename or URL path has no policy meaning.
func SourceLocation(raw, eapi string) (location, override string, err error) {
	if (!strings.HasPrefix(raw, "fetch+") && !strings.HasPrefix(raw, "mirror+")) || !strings.Contains(raw, "://") {
		return raw, "", nil
	}
	if eapi != "8" && eapi != "9" {
		return "", "", fmt.Errorf("selective source URI requires EAPI 8 or 9, got %q", eapi)
	}
	override, location, _ = strings.Cut(raw, "+")
	scheme, rest, _ := strings.Cut(location, "://")
	if rest == "" || (scheme != "https" && scheme != "http" && scheme != "mirror" && scheme != "ftp") {
		return "", "", fmt.Errorf("invalid selective source URI %.96q", raw)
	}
	return location, override, nil
}

// IUSEDefaults converts the profile-independent defaults encoded in IUSE into
// the state expected by the resolver. A leading '+' enables a flag by default;
// a leading '-' (or no prefix) leaves it disabled until USE/package.use
// overrides it.
func IUSEDefaults(iuse string) map[string]bool {
	flags := make(map[string]bool)
	for raw := range strings.FieldsSeq(iuse) {
		name := strings.TrimLeft(raw, "+-")
		if name == "" {
			continue
		}
		// Repeated unmarked flags declare membership without resetting
		// an earlier explicit default. The last explicit marker wins.
		if _, seen := flags[name]; !seen || name != raw {
			flags[name] = raw[0] == '+'
		}
	}
	return flags
}

// LicenseNames returns distinct file references in declaration order.
// PMS 7.3 requires a tree entry even for inactive or unselected terms.
func LicenseNames(raw string, domain map[string]bool) ([]string, error) {
	var names []string
	seen := make(map[string]bool)
	err := walkMetadata("LICENSE", raw, "", domain, nil, func(name, _ string) error {
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}
