package depstring

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var useName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_@-]*$`)

// ValidUseName checks a flag name without a declaration default or negation.
func ValidUseName(name string) bool { return useName.MatchString(name) }

// ParseRequiredUse checks syntax independently of the selected USE settings.
// The ordinary dependency parser also accepts package atoms and shell text
// as leaves, which are never valid USE flag names.
func ParseRequiredUse(raw string) (DepNode, error) {
	return ParseRequiredUseFor(raw, nil)
}

// ParseRequiredUseFor checks all references, including inactive branches.
// A nil domain requests only syntax validation, as for a raw cache record.
func ParseRequiredUseFor(raw string, domain map[string]bool) (DepNode, error) {
	if err := checkGroupSpacing(raw, false); err != nil {
		return nil, err
	}
	node, err := Parse(raw)
	if err != nil || node == nil {
		return node, err
	}
	return node, checkUseSyntax(node, domain)
}

func checkUseSyntax(node DepNode, domain map[string]bool) error {
	var children []DepNode
	var name string
	switch n := node.(type) {
	case *AtomDep:
		name = n.Atom
	case *Block:
		name = n.Atom
	case *UseConditional:
		name = strings.TrimPrefix(n.Flag, "!")
		if name == "" {
			return fmt.Errorf("empty conditional flag")
		}
		children = n.Children
	case *AllOfGroup:
		children = n.Children
	case *AnyOfGroup:
		children = n.Children
	case *XorOfGroup:
		children = n.Children
	case *AtMostOneOfGroup:
		children = n.Children
	default:
		return fmt.Errorf("invalid REQUIRED_USE node %.96q", node.String())
	}
	_, conditional := node.(*UseConditional)
	if len(children) == 0 && (name == "" || conditional) {
		return fmt.Errorf("empty REQUIRED_USE group")
	}
	if name != "" && !ValidUseName(name) {
		return fmt.Errorf("invalid USE flag %.96q", name)
	}
	if name != "" && domain != nil {
		if _, declared := domain[name]; !declared {
			return fmt.Errorf("flag %.96q is not in IUSE_EFFECTIVE", name)
		}
	}
	for _, child := range children {
		if err := checkUseSyntax(child, domain); err != nil {
			return err
		}
	}
	return nil
}

// MetadataProblem checks a VDB dependency or REQUIRED_USE field as data.
func MetadataProblem(key, raw, eapi string) string {
	if key == "REQUIRED_USE" {
		if _, err := ParseRequiredUse(raw); err != nil {
			return fmt.Sprintf("invalid REQUIRED_USE: %.200s", err)
		}
		return ""
	}
	return dependencyProblem(raw, eapi, key == "PDEPEND")
}

// InactiveChoice reports whether PMS 8.2.3–5 excludes this immediate child.
// An enabled conditional counts as one choice even if it has multiple leaves.
func InactiveChoice(node DepNode, use map[string]bool) bool {
	c, ok := node.(*UseConditional)
	if !ok {
		return false
	}
	flag, negated := strings.CutPrefix(c.Flag, "!")
	return use[flag] == negated
}

// RequiredUseSatisfied avoids formatting errors while searching for flag changes.
func RequiredUseSatisfied(node DepNode, use map[string]bool) bool {
	failed, _ := requiredUseFailure(node, use)
	return failed == nil
}

// CheckRequiredUse explains the first failed constraint in a parsed REQUIRED_USE.
func CheckRequiredUse(node DepNode, use map[string]bool) error {
	failed, count := requiredUseFailure(node, use)
	switch n := failed.(type) {
	case nil:
		return nil
	case *AtomDep:
		return fmt.Errorf("this package requires the USE flag %q to be enabled", n.Atom)
	case *Block:
		return fmt.Errorf("this package requires the USE flag %q to be disabled", n.Atom)
	case *AnyOfGroup:
		return fmt.Errorf("at least one alternative USE requirement must be satisfied")
	case *XorOfGroup:
		return fmt.Errorf("exactly one alternative USE requirement must be satisfied, but %d were found", count)
	case *AtMostOneOfGroup:
		return fmt.Errorf("at most one alternative USE requirement may be satisfied, but %d were found", count)
	default:
		return fmt.Errorf("invalid REQUIRED_USE node %T", n)
	}
}

func requiredUseFailure(node DepNode, use map[string]bool) (DepNode, int) {
	var all []DepNode
	switch n := node.(type) {
	case *AtomDep:
		if !use[n.Atom] {
			return n, 0
		}
	case *Block:
		if use[n.Atom] {
			return n, 0
		}
	case *AllOfGroup:
		all = n.Children
	case *UseConditional:
		if !InactiveChoice(n, use) {
			all = n.Children
		}
	case *AnyOfGroup:
		if matchingChoices(n.Children, use, true) == 0 {
			return n, 0
		}
	case *XorOfGroup:
		if count := matchingChoices(n.Children, use, false); count != 1 {
			return n, count
		}
	case *AtMostOneOfGroup:
		if count := matchingChoices(n.Children, use, false); count > 1 {
			return n, count
		}
	default:
		return node, 0
	}
	for _, child := range all {
		if failed, count := requiredUseFailure(child, use); failed != nil {
			return failed, count
		}
	}
	return nil, 0
}

func matchingChoices(children []DepNode, use map[string]bool, firstOnly bool) int {
	count := 0
	for _, child := range children {
		if !InactiveChoice(child, use) && RequiredUseSatisfied(child, use) {
			count++
			if firstOnly {
				break
			}
		}
	}
	return count
}

// ErrRequiredUse identifies a rejected selection before phase execution.
var ErrRequiredUse = errors.New("REQUIRED_USE")

// CheckPackageRequiredUse checks a concrete USE selection, not the defaults
// suggested by IUSE. Disabled and implicit flags still belong to the domain.
func CheckPackageRequiredUse(raw, iuse string, implicit []string, selected string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := ValidateDeclarations(iuse, ""); err != nil {
		return fmt.Errorf("%w: %w", ErrRequiredUse, err)
	}
	flags := make(map[string]bool)
	for name := range strings.FieldsSeq(iuse) {
		flags[strings.TrimLeft(name, "+-")] = false
	}
	for _, name := range implicit {
		flags[name] = false
	}
	for name := range strings.FieldsSeq(selected) {
		if _, declared := flags[name]; declared {
			flags[name] = true
		}
	}
	node, err := ParseRequiredUseFor(raw, flags)
	if err != nil {
		return fmt.Errorf("invalid %w: %w", ErrRequiredUse, err)
	}
	if err := CheckRequiredUse(node, flags); err != nil {
		return fmt.Errorf("%w: %w", ErrRequiredUse, err)
	}
	return nil
}

// CheckBuiltRequiredUse uses the flags captured with the image. Never
// substitute the current profile for a missing record of the build.
func CheckBuiltRequiredUse(metadata map[string]string) error {
	if strings.TrimSpace(metadata["REQUIRED_USE"]) == "" {
		return nil
	}
	use, recorded := metadata["USE"]
	if !recorded {
		return fmt.Errorf("missing USE, cannot verify %w", ErrRequiredUse)
	}
	return CheckPackageRequiredUse(metadata["REQUIRED_USE"], metadata["IUSE"], strings.Fields(metadata["IUSE_EFFECTIVE"]), use)
}
