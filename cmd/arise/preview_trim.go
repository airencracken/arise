package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/resolve"
)

func previewDowngrades(actions []resolve.PkgAction) []string {
	var out []string
	for _, a := range actions {
		if a.InstalledVersion == "" || a.Slot != a.InstalledSlot {
			continue
		}
		old, err := atom.ParseVersion(a.InstalledVersion)
		if err == nil && a.Atom.Version.Compare(old) < 0 {
			out = append(out, fmt.Sprintf("%s:%s %s -> %s", a.Atom.CP(), a.Slot, old.Raw, a.Atom.Version.Raw))
		}
	}
	slices.Sort(out)
	return out
}

func noNewDowngrades(changes, original []string) bool {
	for _, change := range changes {
		if !slices.Contains(original, change) {
			return false
		}
	}
	return true
}

// Dependency text is a cheap hint for which edits to try removing. Only a
// complete solve and independent validation can prove an edit unnecessary.
func (s previewSearch) collectFlexible(details []resolve.ConflictDetail, flexible map[string]bool) {
	for _, d := range details {
		for _, a := range d.Alternatives {
			// Try dropping a dependency's own edits with it. Shared
			// dependencies will be requested again if still needed.
			if a.Kind == "package-use" && (flexible[a.Requester] || variesByVersion(s.graph.Packages[a.Requester], a.Package)) {
				flexible[a.Package] = true
			}
		}
	}
}

func variesByVersion(node *resolve.PkgNode, cp string) bool {
	if node == nil || len(node.Versions) < 2 {
		return false
	}
	// The resolver prefers newer candidates. A missing edge only in
	// a newer recipe (often keyword masked) is a poor fallback hint.
	var newestWith, oldestWithout *atom.Version
	for _, v := range node.Versions {
		if v == nil || !v.Available || !v.DependencyMetadataKnown || v.Version == nil {
			continue
		}
		if mentionsDependency(v, cp) {
			if newestWith == nil || v.Version.Compare(newestWith) > 0 {
				newestWith = v.Version
			}
		} else if oldestWithout == nil || v.Version.Compare(oldestWithout) < 0 {
			oldestWithout = v.Version
		}
	}
	return newestWith != nil && oldestWithout != nil && oldestWithout.Compare(newestWith) < 0
}

func mentionsDependency(v *resolve.VersionInfo, cp string) bool {
	for _, deps := range []string{v.Depend, v.Rdepend, v.Bdepend, v.Pdepend, v.Idepend, v.DepStr} {
		if strings.Contains(deps, cp) {
			return true
		}
	}
	return false
}

// Try a group omission, restore still-required rules once, then check for
// orphaned transitive edits. The solve budget is independent of policy size.
func (s previewSearch) trim(ctx context.Context, lines []string, omit map[string]bool, best *resolve.ResolveResult) *resolve.ConflictAlternative {
	downgrades := previewDowngrades(best.Install)
	for pass := 0; pass < 3 && len(omit) > 0 && ctx.Err() == nil; pass++ {
		kept, cfg := s.without(lines, omit)
		if len(kept) == len(lines) {
			break
		}
		result, err := resolve.ResolveContext(ctx, s.graph, s.targets, cfg)
		if result == nil || result.Incomplete != nil || len(result.Uninstall) != 0 {
			break
		}
		if err != nil || !result.Verified || len(result.Conflicts) != 0 {
			if pass != 0 || !restoreRequired(omit, result.ConflictDetails) {
				break
			}
			continue
		}
		if len(result.Install) > len(best.Install) || !validPreviewPlan(ctx, s.graph, result, s.targets, cfg) {
			break
		}
		next := previewDowngrades(result.Install)
		if !noNewDowngrades(next, downgrades) {
			break
		}
		lines, best, downgrades = kept, result, next
		omit = orphanRules(lines, best.Install)
	}
	advice := previewAdvice(s.targets[0], len(best.Install), lines)
	advice.Downgrades = downgrades
	return advice
}

func (s previewSearch) without(lines []string, omit map[string]bool) ([]string, resolve.ResolveConfig) {
	cfg := s.cfg
	var kept []string
	for _, line := range lines {
		fields := strings.Fields(line)
		if !omit[fields[0]] {
			kept = append(kept, line)
			cfg.PortageConfig = configWithPackageUse(cfg.PortageConfig, fields[0], fields[1:])
		}
	}
	return kept, cfg
}

func restoreRequired(omit map[string]bool, details []resolve.ConflictDetail) bool {
	before := len(omit)
	for _, d := range details {
		if d.Kind == "use-change" {
			delete(omit, d.Package)
		}
	}
	return len(omit) < before
}

func orphanRules(lines []string, actions []resolve.PkgAction) map[string]bool {
	omit := map[string]bool{}
	for _, line := range lines {
		cp, _, _ := strings.Cut(line, " ")
		omit[cp] = true
	}
	for _, action := range actions {
		delete(omit, action.Atom.CP())
	}
	return omit
}
