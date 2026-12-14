package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/recoveryset"
	"github.com/airencracken/arise/internal/world"
)

// These checks use current files. Repeat the preview after restoring the
// predecessors, when the on-disk ELF consumers may have changed.
func checkRollbackRemoval(plan *recoveryset.RollbackPlan, vdbDir, worldPath string) error {
	if len(plan.PreviewTargets) == 0 {
		return nil
	}
	selected, err := world.LoadWorld(worldPath)
	if err != nil {
		return err
	}
	for _, entry := range selected.Atoms {
		rule, err := atom.ParsePackageAtom(entry)
		if err != nil {
			plan.Blockers = append(plan.Blockers, fmt.Sprintf("cannot check world selection %q", entry))
			continue
		}
		// Conservatively retain a selected slot across changes to USE or ABI.
		rule.Subslot = ""
		rule.UseFlags = nil
		for _, a := range plan.Additions {
			if a.Status == "matched" && portage.PackageAtomMatches(rule.String(), a.CPV, a.Slot, a.Repository) {
				plan.Blockers = append(plan.Blockers, fmt.Sprintf("%s matches world selection %s", a.CPV, entry))
			}
		}
	}
	var cpvs []string
	for _, target := range plan.PreviewTargets {
		cpvs = append(cpvs, strings.TrimPrefix(target, "="))
	}
	if err := validateELFRemovalOrder(vdbDir, cpvs); err != nil {
		plan.Blockers = append(plan.Blockers, err.Error())
	}
	if len(plan.Blockers) > 0 {
		plan.PreviewTargets = nil
	}
	return nil
}

func writeRollbackPlan(w io.Writer, plan *recoveryset.RollbackPlan, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(plan)
	}
	fmt.Fprintf(w, "Rollback preview  |  %s  |  read only\n\n", reportText(plan.Restore.SetID))
	fmt.Fprintf(w, "Restore %s in reverse capture order\n", reportCount(len(plan.Restore.Artifacts), "saved package"))
	for _, a := range plan.Restore.Artifacts {
		identity := a.CPV + ":" + a.Slot
		if a.Subslot != "" && a.Subslot != a.Slot {
			identity += "/" + a.Subslot
		}
		if a.Repository != "" {
			identity += "::" + a.Repository
		}
		fmt.Fprintf(w, "  %s\n", reportText(identity))
	}
	for _, d := range plan.Restore.Drift {
		fmt.Fprintf(w, "  Drift: %s\n", d)
	}
	if plan.Restore.DriftApprovalSHA256 != "" {
		fmt.Fprintf(w, "  Drift approval SHA-256: %s\n", plan.Restore.DriftApprovalSHA256)
	}
	fmt.Fprintln(w, "\nPlanned additions  |  restore-set leaves new installations in place")
	if len(plan.Additions) == 0 {
		fmt.Fprintln(w, "  No additions recorded. Older sets cannot identify new installations.")
	}
	for _, a := range plan.Additions {
		fmt.Fprintf(w, "  %-12s %s:%s\n", a.Status, a.CPV, a.Slot)
	}
	fmt.Fprintf(w, "\nProjected runtime findings after restore: %d, after removing matched additions: %d\n", len(plan.AfterRestore), len(plan.AfterRemoval))
	for _, item := range plan.AfterRemoval {
		fmt.Fprintf(w, "  %s  %s  %s\n", reportText(item.Package), reportText(item.Requirement), reportText(item.Message))
	}
	if len(plan.Blockers) > 0 {
		fmt.Fprintln(w, "\nRemoval preview withheld")
		for _, blocker := range plan.Blockers {
			fmt.Fprintf(w, "  %s\n", reportText(blocker))
		}
	}
	fmt.Fprintln(w, "\nReview world and system sets. Repeat this check after restoring packages.")
	if len(plan.PreviewTargets) > 0 {
		fmt.Fprintln(w, "Review removals separately with the same root and directory options")
		fmt.Fprintln(w, "  arise --pretend uninstall "+strings.Join(plan.PreviewTargets, " "))
	}
	return nil
}
