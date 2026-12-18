package recoveryset

import (
	"context"
	"fmt"

	"slices"
	"strings"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

// RollbackPlan is advisory. No receipt or digest here authorizes a removal.
type RollbackPlan struct {
	Restore        *RestorePlan             `json:"restore"`
	Additions      []AdditionReview         `json:"additions"`
	AfterRestore   []planvalidate.Violation `json:"after_restore_findings"`
	AfterRemoval   []planvalidate.Violation `json:"after_removal_findings"`
	Blockers       []string                 `json:"blockers"`
	PreviewTargets []string                 `json:"uninstall_preview_targets,omitempty"`
}

func PlanRollback(ctx context.Context, request RestoreRequest) (*RollbackPlan, error) {
	if request.VDBDir == "" {
		return nil, fmt.Errorf("recovery set: rollback preview requires a VDB")
	}
	if err := checkRestoreJournal(request); err != nil {
		return nil, err
	}
	projection := restoration{replaced: map[string]bool{}}
	manifest, err := readVerified(request.SetPath, projection.add)
	if err != nil {
		return nil, err
	}
	restore, err := inspectRestore(request, manifest)
	if err != nil {
		return nil, err
	}
	installed, issues, err := vdb.ScanWithIssues(ctx, request.VDBDir, false)
	if err != nil {
		return nil, err
	}
	if len(issues) != 0 {
		return nil, fmt.Errorf("incomplete VDB at %q: %s. Run arise doctor vdb", issues[0].Path, issues[0].Message)
	}
	projected := projection.packages
	for _, p := range installed {
		if !projection.replaced[p.CP()+":"+p.Slot] {
			projected = append(projected, p)
		}
	}
	plan := &RollbackPlan{Restore: restore, Additions: []AdditionReview{}, Blockers: []string{}}
	remove := map[string]bool{}
	for _, a := range slices.Backward(manifest.Additions) {
		status, err := reviewAddition(request.SetPath, request.VDBDir, manifest, a)
		if err != nil {
			return nil, err
		}
		plan.Additions = append(plan.Additions, AdditionReview{Addition: a, Status: status})
		if status == "matched" {
			remove[a.CPV] = true
			plan.PreviewTargets = append(plan.PreviewTargets, "="+a.CPV)
		}
	}
	retained := make([]vdb.Package, 0, len(projected))
	for _, p := range projected {
		if remove[p.CPV()] {
			delete(remove, p.CPV())
			continue
		}
		retained = append(retained, p)
	}
	if len(remove) != 0 {
		return nil, fmt.Errorf("recovery set: committed addition missing from projected installed state")
	}
	plan.AfterRestore = append([]planvalidate.Violation{}, planvalidate.InstalledFindings(planadapter.InstalledState(projected))...)
	plan.AfterRemoval = append([]planvalidate.Violation{}, planvalidate.InstalledFindings(planadapter.InstalledState(retained))...)
	existing := map[planvalidate.Violation]bool{}
	for _, f := range plan.AfterRestore {
		existing[f] = true
	}
	for _, f := range plan.AfterRemoval {
		if !existing[f] {
			plan.Blockers = append(plan.Blockers, fmt.Sprintf("%s needs %s (%s)", f.Package, f.Requirement, f.Message))
		}
	}
	if len(plan.Blockers) > 0 {
		plan.PreviewTargets = nil
	}
	return plan, nil
}

// Overlay each saved record by CP and slot, preserving unrelated slots.
// Only the original installed bindings are relevant to runtime checks.
type restoration struct {
	packages []vdb.Package
	replaced map[string]bool
}

func (r *restoration) add(a Artifact, saved *binpkg.RecoveryManifest) error {
	meta, _, err := restoreVDBMetadata(saved)
	if err != nil {
		return err
	}
	id := saved.Package
	p := vdb.Package{
		Category: id.Category, Package: id.Package, Version: id.Version,
		Slot: id.Slot, Subslot: id.Subslot, Repository: id.Repository,
		Use: strings.Fields(meta["USE"]), IUse: strings.Fields(meta["IUSE"]),
		EAPI: strings.TrimSuffix(meta["EAPI"], "\n"), RDepend: meta["RDEPEND"],
		PDepend: meta["PDEPEND"], RequiredUse: meta["REQUIRED_USE"],
	}
	key := p.CP() + ":" + p.Slot
	if p.CPV() != a.CPV || a.Slot != id.Slot || r.replaced[key] {
		return fmt.Errorf("recovery set: inconsistent restore slot %s", key)
	}
	r.replaced[key] = true
	r.packages = append(r.packages, p)
	return nil
}
