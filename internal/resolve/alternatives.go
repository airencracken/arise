package resolve

import (
	"fmt"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// Compile the validated syntax once. A conjunction can contain several
// independent choices. Keep them nested instead of enumerating the Cartesian
// product or letting a single leaf stand in for its entire conjunction.
func compileDependencies(root depstring.DepNode, cp, eapi string) ([]*DepAtom, error) {
	var collect func(depstring.DepNode, string, *[]*DepAtom) error
	collect = func(node depstring.DepNode, cond string, out *[]*DepAtom) error {
		var children []depstring.DepNode
		switch n := node.(type) {
		case nil:
			return nil
		case *depstring.AllOfGroup:
			children = n.Children
		case *depstring.UseConditional:
			if cond != "" {
				cond += ","
			}
			cond += n.Flag
			children = n.Children
		case *depstring.AnyOfGroup:
			group := &DepAtom{UseCond: cond}
			for _, child := range n.Children {
				var option []*DepAtom
				if err := collect(child, "", &option); err != nil {
					return err
				}
				if len(option) > 0 {
					switch child.(type) {
					case *depstring.UseConditional:
						option[0].conditionalOption = true
					case *depstring.AllOfGroup:
						option[0].allOfOption = true
					}
				}
				group.choices = append(group.choices, option)
			}
			*out = append(*out, group)
		default:
			raw := node.String()
			leaf := &DepAtom{UseCond: cond, Block: strings.HasPrefix(raw, "!"), StrongBlock: strings.HasPrefix(raw, "!!")}
			a, err := atom.Parse(strings.TrimLeft(raw, "!"))
			if err != nil {
				return err
			}
			if err := validateUseDependencyEAPI(a, eapi); err != nil {
				return fmt.Errorf("%s dependency %s: %w", cp, raw, err)
			}
			leaf.Atom = a
			*out = append(*out, leaf)
		}
		for _, child := range children {
			if err := collect(child, cond, out); err != nil {
				return err
			}
		}
		return nil
	}
	var deps []*DepAtom
	err := collect(root, "", &deps)
	return deps, err
}

// Only indexes and ordering need the flat leaf list. Planning and final
// verification must both use the original choice boundaries.
func appendChoiceLeaves(dst []*DepAtom, choices [][]*DepAtom, cond string) []*DepAtom {
	for _, option := range choices {
		for _, member := range option {
			if len(member.choices) > 0 {
				dst = appendChoiceLeaves(dst, member.choices, cond+","+member.UseCond)
			} else if cond != "" {
				leaf := *member
				leaf.UseCond = strings.Trim(cond+","+leaf.UseCond, ",")
				dst = append(dst, &leaf)
			} else {
				dst = append(dst, member)
			}
		}
	}
	return dst
}

// Flattened leaves carry the conjunction of their guards. PMS 8.2.3
// excludes only a disabled immediate conditional. An explicit conjunction
// or an enabled outer conditional can match without requiring any leaves.
func matchesWithoutActiveLeaves(option []*DepAtom, flags map[string]bool) bool {
	if len(option) == 0 || option[0] == nil {
		return false
	}
	if option[0].allOfOption {
		return true
	}
	if !option[0].conditionalOption {
		return false
	}
	guard, _, _ := strings.Cut(option[0].UseCond, ",")
	return conditionsEnabled(flags, guard)
}

func (o *DepAtom) choiceLabel() string {
	if len(o.choices) > 0 {
		return "|| ( " + choiceLabels(o.choices) + " )"
	}
	if o.StrongBlock {
		return "!!" + o.Atom.String()
	}
	if o.Block {
		return "!" + o.Atom.String()
	}
	return o.Atom.String()
}

func choiceLabels(options [][]*DepAtom) string {
	var labels []string
	for _, option := range options {
		var parts []string
		for _, o := range option {
			if o != nil {
				parts = append(parts, o.choiceLabel())
			}
		}
		labels = append(labels, "("+strings.Join(parts, " ")+")")
	}
	return strings.Join(labels, ", ")
}

func (r *resolver) finalChoiceSatisfied(choices [][]*DepAtom, flags, removed map[string]bool, edge *DepEdge) bool {
	return r.choiceSatisfiedBy(choices, flags, removed, edge, func(dep *atom.Atom) bool {
		return r.finalAtomSatisfiedInDomain(dep, removed, edge.Domain)
	})
}

func (r *resolver) choiceSatisfiedBy(choices [][]*DepAtom, flags, removed map[string]bool, edge *DepEdge, match func(*atom.Atom) bool) bool {
	active := false
	for _, option := range choices {
		enabled, matched := false, true
		for _, member := range option {
			if member.UseCond != "" && !conditionsEnabled(flags, member.UseCond) {
				continue
			}
			enabled = true
			if len(member.choices) > 0 {
				matched = r.choiceSatisfiedBy(member.choices, flags, removed, edge, match)
			} else if member.Block {
				matched = r.finalBlockSatisfied(resolveUseDependencies(member.Atom, flags), member.StrongBlock, edge, removed)
			} else {
				matched = match(resolveUseDependencies(member.Atom, flags))
			}
			if !matched {
				break
			}
		}
		if matched && (enabled || matchesWithoutActiveLeaves(option, flags)) {
			return true
		}
		active = active || enabled
	}
	return !active && !anyOfRequiresActiveOption(edge.EAPI)
}

// A weak block does not match the package declaring it (PMS 8.3.2).
// Do not exempt other slots or a copy in an independent dependency root.
func (r *resolver) weakBlockException(dep *atom.Atom, strong bool, edge *DepEdge) *VersionInfo {
	if strong || dep == nil || edge.owner == nil || edge.From == nil || edge.From.Atom == nil ||
		edge.From.Atom.CP() != dep.CP() || r.effectiveDomain(edge.Domain) != DomainROOT {
		return nil
	}
	return edge.owner
}

func sameBlockedVersion(vi, except *VersionInfo) bool {
	return except != nil && vi != nil && vi.Slot == except.Slot && vi.Version != nil && except.Version != nil && vi.Version.Compare(except.Version) == 0
}

func (r *resolver) finalBlockSatisfied(dep *atom.Atom, strong bool, edge *DepEdge, removed map[string]bool) bool {
	return !r.finalAtomExcept(dep, removed, edge.Domain, r.weakBlockException(dep, strong, edge))
}

func (r *resolver) blockerMatched(dep *DepAtom, edge *DepEdge) bool {
	var removed map[string]bool
	if len(r.toUninstall) > 0 {
		removed = make(map[string]bool, len(r.toUninstall))
		for _, action := range r.toUninstall {
			if action.Atom != nil {
				removed[actionVersionKey(action)] = true
			}
		}
	}
	return r.finalBlockSatisfied(dep.Atom, dep.StrongBlock, edge, removed)
}
