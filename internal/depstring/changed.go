package depstring

import (
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// Changed compares one dependency class under the installed USE state.
func Changed(installed, recipe string, use map[string]bool) (bool, error) {
	if installed == recipe {
		return false, nil
	}
	old, err := ReducedDependency(installed, use)
	if err != nil {
		return false, err
	}
	current, err := ReducedDependency(recipe, use)
	if err != nil {
		return false, err
	}
	return old != current, nil
}

// ReducedDependency evaluates USE conditions and normalizes recorded bindings.
func ReducedDependency(raw string, use map[string]bool) (string, error) {
	node, err := Parse(raw)
	if err != nil {
		return "", err
	}
	return reducedDependency(node, use, false)
}

// Evaluate both sides with installed USE. A := binding records the provider
// at build time. Ignore that binding but retain literal slot restrictions,
// blockers, alternative order, and conjunctions within alternatives.
func reducedDependency(node DepNode, use map[string]bool, inChoice bool) (string, error) {
	if node == nil || InactiveChoice(node, use) {
		return "", nil
	}
	var children []DepNode
	choice := false
	switch n := node.(type) {
	case *UseConditional:
		children = n.Children
	case *AllOfGroup:
		children = n.Children
	case *AnyOfGroup:
		children = n.Children
		choice = true
	default:
		raw := node.String()
		if !strings.ContainsAny(raw, ":[") {
			return raw, nil
		}
		body := strings.TrimLeft(raw, "!")
		a, err := atom.ParsePackageAtom(body)
		if err != nil {
			return "", err
		}
		if a.SlotOp == atom.SlotOpEq && a.Slot != "" {
			a.Slot, a.Subslot = "", ""
		}
		return strings.TrimSuffix(raw, body) + atom.ResolveUseDependencies(a, use).String(), nil
	}
	var parts []string
	for _, child := range children {
		part, err := reducedDependency(child, use, choice || (inChoice && len(children) == 1))
		if err != nil {
			return "", err
		}
		if part != "" {
			parts = append(parts, part)
		}
	}
	result := strings.Join(parts, " ")
	if len(parts) > 1 {
		if choice && inChoice {
			return result, nil
		}
		if choice {
			return "|| ( " + result + " )", nil
		}
		if inChoice {
			return "( " + result + " )", nil
		}
	}
	return result, nil
}
