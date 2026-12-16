package rebuild

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/gentooling"

	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

// PMS 8.1 requires both runtime classes at pkg_config. Check the selected
// record only. Broken dependencies of unrelated packages must not prevent
// configuration during recovery.
func (l *InstalledLifecycle) checkConfigDependencies(ctx context.Context) error {
	r := l.request
	cpv := r.Package.Category + "/" + r.Package.PF
	slot, _, _ := strings.Cut(r.Package.Slot, "/")
	owner := planvalidate.Package{CPV: cpv, Slot: slot, EAPI: r.EAPI, Use: make(map[string]bool)}
	for _, flag := range strings.Fields(r.Env["USE"]) {
		owner.Use[flag] = true
	}
	var state []planvalidate.Package
	var uncertain map[string]error
	for _, field := range []string{"RDEPEND", "PDEPEND"} {
		raw, err := vdb.ReadLifecycleDependency(l.record, field)
		if err != nil {
			return err
		}
		if raw == "" {
			continue
		}
		if state == nil {
			state, uncertain, err = configProviders(ctx, l.cfg.VdbDir)
			if err != nil {
				return err
			}
		}
		owner.Dependencies = map[string]string{field: raw}
		if findings := planvalidate.InstalledDependencies(owner, state, uncertain); len(findings) > 0 {
			v := findings[0]
			return fmt.Errorf("pkg_config for %s requires %s %q: %s. Check arise doctor deps", cpv, field, v.Requirement, v.Message)
		}
	}
	return nil
}

func configProviders(ctx context.Context, root string) ([]planvalidate.Package, map[string]error, error) {
	installed, issues, err := vdb.ScanWithIssues(ctx, root, false)
	if err != nil {
		return nil, nil, err
	}
	uncertain := make(map[string]error)
	invalid := make(map[string]bool)
	for _, issue := range issues {
		if issue.Code == gentooling.IssueInterruptedRecord || issue.Code == gentooling.IssueMalformedIdentity {
			continue
		}
		if issue.Package == nil {
			return nil, nil, issue
		}
		invalid[issue.Package.CPV()] = true
		uncertain[issue.Package.CP()] = issue
	}
	installed = slices.DeleteFunc(installed, func(pkg vdb.Package) bool { return invalid[pkg.CPV()] })
	return planadapter.InstalledState(installed), uncertain, nil
}
