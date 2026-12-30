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
	group, err := reduceDependency(node, use)
	return group.render(false), err
}

// Delay wrapping a group until the parent knows how many children
// survived USE reduction. A single remaining child inherits no grouping.
type reducedGroup struct {
	body     string
	choice   bool
	multiple bool
}

func (g reducedGroup) render(parentChoice bool) string {
	if g.multiple && g.choice != parentChoice {
		if g.choice {
			return "|| ( " + g.body + " )"
		}
		return "( " + g.body + " )"
	}
	return g.body
}

func reduceDependency(node DepNode, use map[string]bool) (reducedGroup, error) {
	if node == nil || InactiveChoice(node, use) {
		return reducedGroup{}, nil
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
			return reducedGroup{body: raw}, nil
		}
		body := strings.TrimLeft(raw, "!")
		a, err := atom.ParsePackageAtom(body)
		if err != nil {
			return reducedGroup{}, err
		}
		// Ignore a recorded := provider but preserve literal slots and blockers.
		if a.SlotOp == atom.SlotOpEq && a.Slot != "" {
			a.Slot, a.Subslot = "", ""
		}
		return reducedGroup{body: strings.TrimSuffix(raw, body) + atom.ResolveUseDependencies(a, use).String()}, nil
	}
	var first reducedGroup
	var parts []string
	for _, child := range children {
		part, err := reduceDependency(child, use)
		if err != nil {
			return reducedGroup{}, err
		}
		if part.body == "" {
			continue
		}
		if first.body == "" {
			first = part
			continue
		}
		if len(parts) == 0 {
			parts = append(parts, first.render(choice))
		}
		parts = append(parts, part.render(choice))
	}
	if len(parts) == 0 {
		return first, nil
	}
	return reducedGroup{body: strings.Join(parts, " "), choice: choice, multiple: true}, nil
}
