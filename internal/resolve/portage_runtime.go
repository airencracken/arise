package resolve

import (
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/depstring"
)

// Portage records the dependencies of the built image. Accept only a
// recognizable reduction of the selected recipe. The actual bound atoms,
// including the libc floor, are then planned and verified as binary deps.
func matchesPortageRuntime(info *binpkg.BinPkgInfo, eapi string, source binpkg.RuntimeDependencies, selected, builtUse map[string]bool) bool {
	if info.EAPI != eapi {
		return false
	}
	built := info.RuntimeDeps
	return matchesBuiltField(source.RDepend, built.RDepend, eapi, selected, builtUse, DepTypeRuntime) &&
		matchesBuiltField(source.IDepend, built.IDepend, eapi, selected, builtUse, DepTypeInstall) &&
		matchesBuiltField(source.PDepend, built.PDepend, eapi, selected, builtUse, DepTypePost)
}

func matchesBuiltField(source, built, eapi string, selected, builtUse map[string]bool, kind DepType) bool {
	root, refs, err := depstring.ParseSourceDependencies(source, eapi, kind == DepTypePost)
	if err != nil {
		return false
	}
	// An implicit flag can control dependency branches without appearing
	// in the recipe's IUSE. Require agreement for those flags too.
	for _, flag := range refs {
		if selected[flag] != builtUse[flag] {
			return false
		}
	}
	if source == built {
		return true
	}
	if _, _, err := depstring.ParseDependencies(built, eapi, depstring.BinaryDependencies, kind == DepTypePost); err != nil {
		return false
	}
	c := runtimeComparison{flags: selected, remaining: strings.Fields(built)}
	if !c.consume(root) {
		return false
	}
	if len(c.remaining) == 0 {
		return true
	}
	return kind == DepTypeRuntime && len(c.remaining) == 1 && libcFloor(c.remaining[0])
}

func libcFloor(raw string) bool {
	a, err := atom.ParsePackageAtom(raw)
	if err != nil || a.Op != atom.OpGtEq || a.Version == nil {
		return false
	}
	return (a.CP() == "sys-libs/glibc" || a.CP() == "sys-libs/musl") && raw == ">="+a.CPV()
}

type runtimeComparison struct {
	flags     map[string]bool
	remaining []string
}

// Only flatten conjunctions. A change to an alternatives group or blocker
// needs a separate proof and must not be approximated by a list of leaves.
func (c *runtimeComparison) consume(node depstring.DepNode) bool {
	switch n := node.(type) {
	case *depstring.AllOfGroup:
		return c.consumeAll(n.Children)
	case *depstring.UseConditional:
		flag, negate := strings.CutPrefix(n.Flag, "!")
		return c.flags[flag] == negate || c.consumeAll(n.Children)
	case *depstring.AtomDep:
		return c.consumeAtom(n.Atom)
	}
	return false
}

func (c *runtimeComparison) consumeAll(children []depstring.DepNode) bool {
	for _, child := range children {
		if !c.consume(child) {
			return false
		}
	}
	return true
}

func (c *runtimeComparison) consumeAtom(raw string) bool {
	if len(c.remaining) == 0 {
		return false
	}
	built := c.remaining[0]
	c.remaining = c.remaining[1:]
	if raw == built {
		return true
	}
	a, err := atom.ParsePackageAtom(raw)
	if err != nil {
		return false
	}
	want := resolveUseDependencies(a, c.flags)
	if want.SlotOp == atom.SlotOpEq {
		if !bindRuntimeSlot(want, built) {
			return false
		}
	}
	return want.String() == built
}

func bindRuntimeSlot(want *atom.Atom, built string) bool {
	actual, err := atom.ParsePackageAtom(built)
	if err != nil || actual.Slot == "" || actual.Subslot == "" {
		return false
	}
	if want.Slot != "" && want.Slot != actual.Slot {
		return false
	}
	want.Slot, want.Subslot = actual.Slot, actual.Subslot
	return true
}
