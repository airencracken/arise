package depstring

import (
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
	node, err := Parse(raw)
	if err != nil || node == nil {
		return node, err
	}
	return node, checkUseSyntax(node)
}

func checkUseSyntax(node DepNode) error {
	var children []DepNode
	var name string
	switch n := node.(type) {
	case *AtomDep:
		name = n.Atom
	case *Block:
		name = n.Atom
	case *UseConditional:
		name = strings.TrimPrefix(n.Flag, "!")
		if !ValidUseName(name) {
			return fmt.Errorf("invalid conditional flag %.96q", n.Flag)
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
	if name != "" && !ValidUseName(name) {
		return fmt.Errorf("invalid USE flag %.96q", name)
	}
	for _, child := range children {
		if err := checkUseSyntax(child); err != nil {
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
	return DependencyProblem(raw, eapi)
}
