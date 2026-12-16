package planadapter

import (
	"strings"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

// InstalledState freezes freshly scanned VDB metadata for locked plan replay.
// Repository dependencies must never substitute for these installed bindings.
func InstalledState(packages []vdb.Package) []planvalidate.Package {
	state := make([]planvalidate.Package, 0, len(packages))
	for _, installed := range packages {
		use := make(map[string]bool, len(installed.Use))
		for _, flag := range installed.Use {
			use[flag] = true
		}
		var declared map[string]bool
		// An explicit empty IUSE_EFFECTIVE must not fall back to today's
		// profile or to the enabled flags on a legacy record.
		if installed.EffectiveIUse != nil {
			declared = effectiveDeclarations(nil, installed.EffectiveIUse)
		} else {
			declared = parseIUse(strings.Join(installed.IUse, " "))
		}
		state = append(state, planvalidate.Package{
			CPV: installed.CPV(), Slot: installed.Slot, Subslot: installed.Subslot,
			Repository: installed.Repository, Authority: planvalidate.AuthorityVDB,
			Use: use, IUse: declared, IUseEffectiveKnown: installed.EffectiveIUse != nil,
			NoRemovalHooks: installed.NoRemovalHooks, EAPI: installed.EAPI, RequiredUse: installed.RequiredUse,
			Dependencies: map[string]string{
				"DEPEND": installed.Depend, "RDEPEND": installed.RDepend,
				"BDEPEND": installed.BDepend, "IDEPEND": installed.IDepend,
				"PDEPEND": installed.PDepend,
			},
		})
	}
	return state
}

func effectiveDeclarations(explicit map[string]bool, flags []string) map[string]bool {
	if explicit == nil {
		explicit = make(map[string]bool, len(flags))
	}
	for _, flag := range flags {
		explicit[flag] = true
	}
	return explicit
}
