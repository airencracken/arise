package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

func cleanupRows[T any](rows []T) []T {
	if *verbose || len(rows) <= 20 {
		return rows
	}
	fmt.Printf("Showing the first 20 of %d. Use --verbose or --json for all entries.\n", len(rows))
	return rows[:20]
}

func auditCleanup(ctx context.Context, mode string, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("audit %s takes no arguments", mode)
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return err
	}
	if mode == "dependencies" {
		return auditDependencies(ctx, pkgs)
	}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return err
	}
	p, err := installedCleanupPreview(ctx, pkgs, cfg, nil)
	if err != nil {
		return err
	}
	// Old slots can still have consumers. Include them for review but keep
	// their protection visible and separate from removable orphans.
	items := slices.Clone(p.Results)
	for i := range items {
		items[i].Reason = "orphan"
	}
	nodes, indexErr := installedRecipeSnapshot(pkgs)
	if indexErr == nil {
		_, retired := retiredCandidates(pkgs, nodes, nil)
		for i := range items {
			if retired[items[i].CPV] != "" {
				items[i].Reason = "orphan, retired slot"
			}
		}
		for _, keep := range p.Protected {
			if retired[keep.CPV] != "" {
				keep.Reason = "keep retired slot: " + keep.Reason
				items = append(items, keep)
			}
		}
	}
	impact, err := measureCleanup(ctx, pkgs, cfg, items)
	if err != nil {
		return err
	}
	if indexErr != nil {
		impact.Warnings = append(impact.Warnings, "Retired slot check unavailable. Run arise index.")
	}
	impact.rank()
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Schema  string `json:"schema"`
			Orphans int    `json:"orphans"`
			*cleanupImpact
		}{"arise.audit-cleanup.v1", len(p.Results), impact})
	}
	fmt.Printf("Cleanup review  |  %d orphans  |  %d protected retired slots  |  largest installations first\n", len(p.Results), len(items)-len(p.Results))
	fmt.Println("Installed package                            Size       Compile    Remerge    Local binary")
	for _, row := range cleanupRows(impact.Rows) {
		fmt.Printf("%-43s %-10s %-10s %-10s %-10s  %s\n", reportText(row.CPV+":"+row.Slot), formatSize(row.Bytes), row.Compile.display(1), row.Rebuild.display(1), row.Binary, reportText(row.Status))
	}
	impact.print()
	fmt.Println("Totals include protected slots. Review one package with arise why --keep ATOM or preview arise --pretend depclean ATOM.")
	return nil
}

type missingDeclaration struct {
	CPV       string `json:"cpv"`
	Class     string `json:"class"`
	Atom      string `json:"atom"`
	Inherited string `json:"inherited,omitempty"`
}

// Compare active package names per dependency class. An installed := binding
// may legitimately differ from its source, as can a reduced any-of group.
func declarations(raw string, use map[string]bool, alternatives bool) map[string]string {
	out := map[string]string{}
	var visit func(depstring.DepNode)
	visit = func(node depstring.DepNode) {
		var children []depstring.DepNode
		switch n := node.(type) {
		case *depstring.AtomDep:
			if a, err := atom.ParsePackageAtom(n.Atom); err == nil {
				out[a.CP()] = n.Atom
			}
		case *depstring.UseConditional:
			if !depstring.InactiveChoice(n, use) {
				children = n.Children
			}
		case *depstring.AllOfGroup:
			children = n.Children
		case *depstring.AnyOfGroup:
			if alternatives {
				children = n.Children
			}
		}
		for _, child := range children {
			visit(child)
		}
	}
	if n, err := depstring.Parse(raw); err == nil {
		visit(n)
	}
	return out
}

func missingDeclarations(p vdb.Package, m metadata.PackageMetadata) []missingDeclaration {
	use := map[string]bool{}
	for _, flag := range p.Use {
		use[flag] = true
	}
	var rows []missingDeclaration
	for _, pair := range [][3]string{{"RDEPEND", p.RDepend, m.RDEPEND}, {"PDEPEND", p.PDepend, m.PDEPEND}, {"DEPEND", p.Depend, m.DEPEND}, {"BDEPEND", p.BDepend, m.BDEPEND}, {"IDEPEND", p.IDepend, m.IDEPEND}} {
		if pair[1] == pair[2] {
			continue
		}
		recorded := declarations(pair[1], use, true)
		for cp, raw := range declarations(pair[2], use, false) {
			if recorded[cp] == "" {
				rows = append(rows, missingDeclaration{p.CPV(), pair[0], raw, m.INHERITED})
			}
		}
	}
	return rows
}

func auditDependencies(ctx context.Context, pkgs []vdb.Package) error {
	rows := []missingDeclaration{}
	n, err := visitCleanupRecipes(ctx, pkgs, func(p vdb.Package, m metadata.PackageMetadata) {
		rows = append(rows, missingDeclarations(p, m)...)
	})
	if err != nil {
		return err
	}
	slices.SortFunc(rows, func(a, b missingDeclaration) int {
		runtime := func(s string) bool { return s == "RDEPEND" || s == "PDEPEND" }
		if runtime(a.Class) != runtime(b.Class) {
			if runtime(a.Class) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.CPV+" "+a.Class+" "+a.Atom, b.CPV+" "+b.Class+" "+b.Atom)
	})
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(resultFields{"schema": "arise.audit-dependencies.v1", "matched_recipes": n, "installed": len(pkgs), "results": rows})
	}
	fmt.Printf("Compared %d/%d installed packages with matching cached recipes. %d possible missing declarations.\n", n, len(pkgs), len(rows))
	for _, row := range cleanupRows(rows) {
		fmt.Printf("  %s  %s lacks %s\n", row.CPV, row.Class, reportText(row.Atom))
	}
	fmt.Println("Eclasses may have changed since installation. Inspect the stored ebuild and preview a rebuild with arise --pretend =CATEGORY/PACKAGE-VERSION before repairing metadata.")
	return nil
}
