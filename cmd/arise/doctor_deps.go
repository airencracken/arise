package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/vdb"
)

type dependencyFinding struct {
	planvalidate.Violation
	Providers  []string `json:"installed_candidates,omitempty"`
	Introduced bool     `json:"introduced,omitempty"`
}

type dependencyReport struct {
	slots       map[string]string
	Schema      int                 `json:"schema"`
	Records     int                 `json:"records_read"`
	Without     []string            `json:"without,omitempty"`
	Before      int                 `json:"before"`
	Owners      []string            `json:"affected_packages"`
	Findings    []dependencyFinding `json:"findings"`
	Rebuild     []string            `json:"rebuild_preview_targets,omitempty"`
	Unavailable []string            `json:"no_visible_source,omitempty"`
	Scope       string              `json:"scope"`
}

func runDoctorDeps(args []string, index string) int {
	const usage = "Usage: arise [--json] doctor deps [--suggest | --without category/package-version ...]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		return 0
	}
	suggest := len(args) == 1 && args[0] == "--suggest"
	if suggest {
		args = nil
	} else if len(args) > 0 {
		if len(args) < 2 || args[0] != "--without" {
			fmt.Fprintln(os.Stderr, usage)
			return 2
		}
		args = args[1:]
	}
	report, err := diagnoseDependencies(commandContext, *vdbDir, args)
	if err == nil && suggest && len(report.Owners) > 0 {
		err = suggestDependencyRepairs(&report, index)
	}
	if err == nil {
		err = writeDependencyReport(os.Stdout, report, *jsonOutput)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor deps: %v\n", err)
		return 1
	}
	if len(report.Findings) > 0 {
		return 1
	}
	return 0
}

// Use installed metadata only. A resolver candidate is not evidence of an
// installed provider, and historical build tools are not runtime requirements.
func diagnoseDependencies(ctx context.Context, path string, without []string) (dependencyReport, error) {
	pkgs, issues, err := vdb.ScanWithIssues(ctx, path, false)
	if err != nil {
		return dependencyReport{}, err
	}
	if len(issues) != 0 {
		return dependencyReport{}, fmt.Errorf("incomplete VDB at %q: %s. Run arise doctor vdb", issues[0].Path, issues[0].Message)
	}
	exclude := make(map[string]bool, len(without))
	for _, cpv := range without {
		if exclude[cpv] {
			return dependencyReport{}, fmt.Errorf("duplicate installed CPV %q", cpv)
		}
		exclude[cpv] = true
	}
	remaining := make([]vdb.Package, 0, len(pkgs))
	candidates := make(map[string][]string)
	for _, p := range pkgs {
		if exclude[p.CPV()] {
			delete(exclude, p.CPV())
			continue
		}
		remaining = append(remaining, p)
		candidates[p.CP()] = append(candidates[p.CP()], p.CPV()+":"+p.Slot+"/"+atom.EffectiveSubslot(p.Slot, p.Subslot))
	}
	for cpv := range exclude {
		return dependencyReport{}, fmt.Errorf("expected exact installed CPV, got %q", cpv)
	}
	before := planvalidate.InstalledFindings(planadapter.InstalledState(pkgs))
	after := before
	if len(without) > 0 {
		after = planvalidate.InstalledFindings(planadapter.InstalledState(remaining))
	}
	existing := map[planvalidate.Violation]bool{}
	for _, item := range before {
		existing[item] = true
	}
	report := dependencyReport{Schema: 1, Records: len(pkgs), Without: without, Before: len(before), Owners: []string{}, Findings: []dependencyFinding{}, Scope: "Installed RDEPEND, PDEPEND and REQUIRED_USE only. This does not check world selection, file ownership or ELF linkage."}
	owners := map[string]bool{}
	for _, item := range after {
		if item.Package != "" && !owners[item.Package] {
			owners[item.Package] = true
			report.Owners = append(report.Owners, item.Package)
		}
		report.Findings = append(report.Findings, dependencyFinding{Violation: item, Introduced: !existing[item], Providers: installedCandidates(item, candidates)})
	}
	sort.Strings(report.Owners)
	report.slots = map[string]string{}
	for _, p := range remaining {
		if owners[p.CPV()] {
			report.slots[p.CPV()] = p.CP() + ":" + p.Slot
		}
	}
	return report, nil
}

func suggestDependencyRepairs(r *dependencyReport, index string) error {
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return err
	}
	db, err := ingest.OpenReadOnlyDB(index)
	if err != nil {
		return err
	}
	defer db.Close()
	return r.suggest(func(target string) (bool, error) {
		best, err := repositoryquery.BestVisible(db, cfg, target)
		return best != nil, err
	})
}

func (r *dependencyReport) suggest(visible func(string) (bool, error)) error {
	for _, cpv := range r.Owners {
		target := r.slots[cpv]
		if _, err := atom.ParsePackageAtom(target); err != nil {
			return err
		}
		ok, err := visible(target)
		if err != nil {
			return err
		}
		if ok {
			r.Rebuild = append(r.Rebuild, target)
		} else {
			r.Unavailable = append(r.Unavailable, cpv)
		}
	}
	return nil
}

func installedCandidates(item planvalidate.Violation, byCP map[string][]string) []string {
	if item.DependencyClass == "" {
		return nil
	}
	node, err := depstring.Parse(item.Requirement)
	if err != nil || node == nil {
		return nil
	}
	var matches []string
	seen := map[string]bool{}
	for _, raw := range node.Atoms() {
		a, err := atom.ParsePackageAtom(raw)
		if err == nil && !seen[a.CP()] {
			matches = append(matches, byCP[a.CP()]...)
			seen[a.CP()] = true
		}
	}
	return matches
}

func writeDependencyReport(w io.Writer, r dependencyReport, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Installed records: %d. Findings: %d across %d packages.\n", r.Records, len(r.Findings), len(r.Owners))
	if len(r.Without) > 0 {
		fmt.Fprintf(&b, "Simulated without %d records. Original findings: %d. No packages changed.\n", len(r.Without), r.Before)
	}
	for _, f := range r.Findings {
		if f.Introduced {
			b.WriteString("NEW ")
		}
		fmt.Fprintf(&b, "%s %s %q\n", f.Package, strings.TrimSpace(f.DependencyClass+" "+f.Kind), f.Requirement)
		if len(f.Providers) > 0 {
			fmt.Fprintf(&b, "  Installed candidates: %s\n", strings.Join(f.Providers, ", "))
		} else {
			fmt.Fprintf(&b, "  %s\n", f.Message)
		}
	}
	if len(r.Rebuild) > 0 {
		fmt.Fprintf(&b, "Preview same-slot rebuilds with arise --pretend --oneshot --complete-graph %s\n", strings.Join(r.Rebuild, " "))
	}
	for _, cpv := range r.Unavailable {
		fmt.Fprintf(&b, "No visible same-slot source for %s. Check masks, keywords and repository state.\n", cpv)
	}
	fmt.Fprintln(&b, r.Scope)
	_, err := io.WriteString(w, b.String())
	return err
}
