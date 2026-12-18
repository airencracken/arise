package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

type vdbFinding struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

type vdbReport struct {
	Schema   int          `json:"schema"`
	Records  int          `json:"records_read"`
	Findings []vdbFinding `json:"findings"`
	Rebuilds []string     `json:"old_phase_abi"`
}

// The installed database may be the only usable source of evidence in a rescue root.
// Do not open an index or load the profile before this check.
func diagnoseVDB(ctx context.Context, path string) (vdbReport, error) {
	pkgs, issues, err := vdb.ScanWithIssues(ctx, path, true)
	if err != nil {
		return vdbReport{}, err
	}
	r, err := validateVDBRecords(ctx, path, pkgs)
	var findings []vdbFinding
	for _, issue := range issues {
		findings = append(findings, vdbFinding{string(issue.Code), issue.Path, issue.Message})
	}
	if len(findings) != 0 {
		r.Findings = append(findings, r.Findings...)
	}
	return r, err
}

func validateVDBRecords(ctx context.Context, path string, pkgs []vdb.Package) (vdbReport, error) {
	r := vdbReport{1, len(pkgs), []vdbFinding{}, []string{}}
	// A few large CONTENTS files (especially kernel sources) can dominate
	// a scan. Assign records dynamically but report in inventory order.
	findings := make([][]vdbFinding, len(pkgs))
	var next atomic.Int64
	var group sync.WaitGroup
	for range min(len(pkgs), runtime.GOMAXPROCS(0), 6) {
		group.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(pkgs) {
					return
				}
				findings[i] = validateVDBRecord(path, pkgs[i])
			}
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return vdbReport{}, err
	}
	for i, pkg := range pkgs {
		if pkg.PhaseEnvABI != "" && !portage.PhaseEnvironmentABICompatible(pkg.PhaseEnvABI) {
			r.Rebuilds = append(r.Rebuilds, pkg.CPV())
		}
		r.Findings = append(r.Findings, findings[i]...)
	}
	return r, nil
}

func validateVDBRecord(path string, pkg vdb.Package) []vdbFinding {
	var findings []vdbFinding
	for _, field := range []struct{ key, value string }{
		{"BDEPEND", pkg.BDepend}, {"DEPEND", pkg.Depend}, {"IDEPEND", pkg.IDepend},
		{"RDEPEND", pkg.RDepend}, {"PDEPEND", pkg.PDepend}, {"REQUIRED_USE", pkg.RequiredUse},
	} {
		if problem := depstring.MetadataProblem(field.key, field.value, pkg.EAPI); problem != "" {
			findings = append(findings, vdbFinding{"invalid_dependency", filepath.Join(path, pkg.CPV(), field.key), problem})
		}
	}
	lineNo := 0
	for line := range strings.SplitSeq(pkg.Contents, "\n") {
		lineNo++
		if strings.TrimSpace(line) == "" {
			continue
		}
		e, ok := contents.ParseLine(line)
		if !ok || filepath.Clean(e.Path) != e.Path || e.Type == "obj" && !contents.ValidDigest(e.MD5) {
			findings = append(findings, vdbFinding{"invalid_contents", filepath.Join(path, pkg.CPV(), "CONTENTS"), fmt.Sprintf("invalid record at line %d", lineNo)})
			break
		}
	}
	return findings
}

func writeVDBReport(w io.Writer, r vdbReport, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	_, err := io.WriteString(w, vdbSummary(r, *verbose))
	return err
}
