// Package vdb reads Portage's installed-package database without conflating it
// with available repository metadata.
package vdb

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/gentooling"
)

// Package is the package-manager state retained for one installed CPV.
type Package struct {
	NoRemovalHooks bool `json:",omitempty"`
	Category       string
	Package        string
	Version        string
	Slot           string
	Subslot        string
	Repository     string
	Use            []string
	IUse           []string
	EffectiveIUse  []string
	Depend         string
	RDepend        string
	BDepend        string
	IDepend        string
	PDepend        string
	RequiredUse    string
	BuildTime      int64
	BuildID        string
	PhaseEnvABI    string
	Counter        int64
	EAPI           string
	Contents       string
}

func (p Package) CP() string  { return p.Category + "/" + p.Package }
func (p Package) CPV() string { return p.CP() + "-" + p.Version }

// Metadata converts installed state into the common dependency metadata shape
// without implying that the record came from an available repository.
func (p Package) Metadata() *metadata.PackageMetadata {
	return &metadata.PackageMetadata{
		Repository: p.Repository, Category: p.Category, Package: p.Package, Version: p.Version,
		SLOT: p.Slot, Subslot: p.Subslot, IUSE: strings.Join(p.IUse, " "), EAPI: p.EAPI,
		DEPEND: p.Depend, RDEPEND: p.RDepend, BDEPEND: p.BDepend, IDEPEND: p.IDepend, PDEPEND: p.PDepend,
	}
}

// Scan returns every valid installed CPV in deterministic CPV order.
func Scan(root string) ([]Package, error) {
	return scanPackages(root, true)
}

// ScanResolverState returns installed package identity and dependency policy
// without retaining CONTENTS payloads. It still requires a regular CONTENTS
// file as part of the minimum committed VDB record.
func ScanResolverState(root string) ([]Package, error) {
	return scanPackages(root, false)
}

func scanPackages(root string, includeContents bool) ([]Package, error) {
	packages, issues, err := ScanWithIssues(context.Background(), root, includeContents)
	if err != nil {
		return nil, err
	}
	for _, issue := range issues {
		// Treating a committed package as absent could permit an unsafe
		// replacement. Incomplete transactions are still ignored.
		if filepath.Base(issue.Path) != "EAPI" || issue.Code == gentooling.IssueInterruptedRecord {
			continue
		}
		if !includeContents || issue.Code == gentooling.IssueInvalidMetadata {
			return nil, fmt.Errorf("installed state: %w", issue)
		}
	}
	return packages, nil
}

// ScanWithIssues retains Gentooling's typed evidence diagnostics for callers
// that need to distinguish interrupted merges from corrupt or unreadable VDB
// records. Resolver scans intentionally use partial mode because uncommitted
// records must not enter package state.
func ScanWithIssues(ctx context.Context, root string, includeContents bool) ([]Package, []gentooling.Issue, error) {
	inventory, err := gentooling.ReadInstalled(ctx, gentooling.SystemPaths{VDB: root}, gentooling.InstalledOptions{
		Integrity:       gentooling.AllowPartial,
		IncludeContents: includeContents,
	})
	if err != nil {
		return nil, nil, err
	}
	issues, rejected := checkIssueEAPIs(root, inventory.Issues)
	packages := make([]Package, 0, len(inventory.Packages))
	for _, installed := range inventory.Packages {
		cpv := installed.ID.CPV()
		if rejected[cpv] {
			continue
		}
		dir := filepath.Join(root, cpv)
		// The inventory reader trims whitespace in all fields. An EAPI
		// must match exactly, including any extra record terminators.
		level, levelErr := ReadKnownEAPI(dir)
		if levelErr == nil && level != installed.EAPI {
			levelErr = fmt.Errorf("EAPI changed during installed package scan")
		}
		if levelErr != nil {
			issues = append(issues, invalidEAPI(dir, installed.ID, levelErr))
			continue
		}
		effective, readErr := ReadEffectiveIUSE(dir)
		if readErr != nil {
			issues = append(issues, gentooling.Issue{Code: gentooling.IssueInvalidMetadata, Path: filepath.Join(dir, "IUSE_EFFECTIVE"), Package: &installed.ID, Message: readErr.Error(), Cause: readErr})
		}
		packages = append(packages, Package{EffectiveIUse: effective,
			NoRemovalHooks: installed.Dependencies.RDepend != "" && noRemovalHooks(dir),
			Category:       installed.ID.Category, Package: installed.ID.Name, Version: installed.ID.Version,
			Slot: installed.ID.Slot, Subslot: installed.ID.Subslot, Repository: installed.ID.Repository,
			Use: append([]string(nil), installed.EnabledUse...), IUse: renderUseDeclarations(installed.DeclaredUse),
			Depend: installed.Dependencies.Depend, RDepend: installed.Dependencies.RDepend,
			BDepend: installed.Dependencies.BDepend, IDepend: installed.Dependencies.IDepend,
			PDepend: installed.Dependencies.PDepend, RequiredUse: installed.RequiredUse, EAPI: installed.EAPI,
			BuildTime: installed.Build.Time, BuildID: installed.Build.ID,
			PhaseEnvABI: installed.Build.PhaseEnvABI, Counter: installed.Build.Counter,
			Contents: installed.Contents,
		})
	}
	return packages, issues, nil
}

func renderUseDeclarations(declarations []gentooling.UseDeclaration) []string {
	rendered := make([]string, len(declarations))
	for index, declaration := range declarations {
		rendered[index] = declaration.String()
	}
	return rendered
}

// Only a complete, recognized DEFINED_PHASES list can establish that the
// old package has no removal code. Unknown metadata keeps ordering strict.
func noRemovalHooks(dir string) bool {
	raw, present, err := readUseField(dir, "DEFINED_PHASES")
	if err != nil || !present || raw == "" {
		return false
	}
	if raw == "-" {
		return true
	}
	for _, phase := range strings.Fields(raw) {
		switch ebuild.PhaseFunction(phase) {
		case "", "pkg_prerm", "pkg_postrm":
			return false
		}
	}
	return true
}

// The inventory reader can reject a record before returning its EAPI, or
// report optional field errors alongside it. Never let a broken SLOT hide
// an unknown EAPI, or use diagnostics derived from that package's metadata.
func checkIssueEAPIs(root string, issues []gentooling.Issue) ([]gentooling.Issue, map[string]bool) {
	if len(issues) == 0 {
		return nil, nil
	}
	rejected := make(map[string]bool)
	out := issues[:0]
	for _, issue := range issues {
		field := filepath.Base(issue.Path)
		if issue.Package == nil || field == "EAPI" || (issue.Code == gentooling.IssueInterruptedRecord && field == "CONTENTS") {
			out = append(out, issue)
			continue
		}
		cpv := issue.Package.CPV()
		if rejected[cpv] {
			continue
		}
		dir := filepath.Join(root, cpv)
		if err := RequireKnownEAPI(dir); err != nil {
			rejected[cpv] = true
			issue = invalidEAPI(dir, *issue.Package, err)
		}
		out = append(out, issue)
	}
	return out, rejected
}

func invalidEAPI(dir string, id gentooling.PackageID, err error) gentooling.Issue {
	id.Slot, id.Subslot, id.Repository = "", "", ""
	return gentooling.Issue{Code: gentooling.IssueInvalidMetadata, Path: filepath.Join(dir, "EAPI"), Package: &id, Message: err.Error(), Cause: err}
}
