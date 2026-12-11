package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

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
	r := vdbReport{1, len(pkgs), []vdbFinding{}, []string{}}
	for _, issue := range issues {
		r.Findings = append(r.Findings, vdbFinding{string(issue.Code), issue.Path, issue.Message})
	}
	for _, pkg := range pkgs {
		if err := ctx.Err(); err != nil {
			return vdbReport{}, err
		}
		if pkg.PhaseEnvABI != "" && !portage.PhaseEnvironmentABICompatible(pkg.PhaseEnvABI) {
			r.Rebuilds = append(r.Rebuilds, pkg.CPV())
		}
		for _, field := range []struct{ key, value string }{
			{"BDEPEND", pkg.BDepend}, {"DEPEND", pkg.Depend}, {"IDEPEND", pkg.IDepend},
			{"RDEPEND", pkg.RDepend}, {"PDEPEND", pkg.PDepend},
		} {
			if problem := dependencyProblem(field.value, pkg.EAPI); problem != "" {
				r.Findings = append(r.Findings, vdbFinding{"invalid_dependency", filepath.Join(path, pkg.CPV(), field.key), problem})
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
				r.Findings = append(r.Findings, vdbFinding{"invalid_contents", filepath.Join(path, pkg.CPV(), "CONTENTS"), fmt.Sprintf("invalid record at line %d", lineNo)})
				break
			}
		}
	}
	return r, nil
}

func writeVDBReport(w io.Writer, r vdbReport, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "VDB records read: %d. Findings: %d. Incompatible Arise build markers: %d.\n", r.Records, len(r.Findings), len(r.Rebuilds))
	for _, f := range r.Findings {
		fmt.Fprintf(&text, "%s %q: %s\n", f.Code, f.Path, f.Message)
	}
	if len(r.Findings) > 0 {
		text.WriteString("Preserve the VDB and inspect 'arise recover status' and 'arise maintain merges --check' before repairs. Restore damaged records from a matching backup.\n")
	}
	for _, cpv := range r.Rebuilds {
		fmt.Fprintf(&text, "Rebuild candidate: %s\n", cpv)
	}
	_, err := io.WriteString(w, text.String())
	return err
}

// Inspect metadata as data only. The installed ebuild and saved environment
// may be incomplete or untrusted, even when CONTENTS looks healthy.
func dependencyProblem(raw, eapi string) string {
	if i := strings.IndexByte(raw, '$'); i >= 0 {
		token := raw[i:]
		if end := strings.IndexAny(token, " \t\n\r"); end >= 0 {
			token = token[:end]
		}
		return fmt.Sprintf("unexpanded dependency %q at line %d", token[:min(len(token), 96)], strings.Count(raw[:i], "\n")+1)
	}
	node, err := depstring.Parse(raw)
	if err == nil {
		err = depstring.ValidatePackageDependenciesEAPI(node, eapi)
	}
	if err != nil {
		return fmt.Sprintf("invalid package dependency %.200q", err.Error())
	}
	return ""
}
