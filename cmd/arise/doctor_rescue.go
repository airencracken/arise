package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/launchers"
	"github.com/airencracken/arise/internal/llvmtargets"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/pythoncleaner"
	"github.com/airencracken/arise/internal/resumemaint"
	"github.com/airencracken/arise/internal/vdb"
)

type rescueFinding struct {
	Area    string `json:"area"`
	Subject string `json:"subject"`
	Problem string `json:"problem"`
	Next    string `json:"next_check"`
}

func (f rescueFinding) manualReview() bool {
	return f.Area == "linkage" || f.Area == "unreadable" || f.Area == "kernel-source"
}

type rescueReport struct {
	prefix              string
	dependencies        []planvalidate.Violation
	Schema              int                             `json:"schema"`
	ERoot               string                          `json:"eroot,omitempty"`
	VDBPath             string                          `json:"vdb_path,omitempty"`
	Records             int                             `json:"records_read"`
	DependenciesChecked bool                            `json:"dependencies_checked"`
	Findings            []rescueFinding                 `json:"findings"`
	FlagGaps            []planvalidate.ProviderFlagGap  `json:"provider_flag_gaps,omitempty"`
	ProviderConflicts   []planvalidate.ProviderConflict `json:"provider_conflicts,omitempty"`
}

func (r rescueReport) manualOnly() bool {
	for _, f := range r.Findings {
		if !f.manualReview() {
			return false
		}
	}
	return len(r.Findings) != 0
}

// A Portage-only system may have no profile, repository or working runtime.
// Keep every check on the same inventory and never execute target programs.
func diagnoseRescue(ctx context.Context, root, db string) (rescueReport, error) {
	return diagnoseRescuePrefix(ctx, root, db, "")
}

func diagnoseRescuePrefix(ctx context.Context, root, db, prefix string) (rescueReport, error) {
	r := rescueReport{prefix: prefix, Schema: 1, Findings: []rescueFinding{}}
	if !filepath.IsAbs(root) {
		return r, fmt.Errorf("inspect an installation with an absolute ROOT, got %q", root)
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		r.Findings = append(r.Findings, rescueFinding{"vdb", root, fmt.Sprintf("Cannot open target. Check ROOT, EPREFIX, and the mount (%v).", err), "arise info --value EROOT VDB_PATH"})
		return r, nil
	}
	defer tree.Close()
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if issue := rescueDatabaseIssue(tree, root, db); issue != "" {
		r.Findings = append(r.Findings, rescueFinding{"vdb", db, issue, "arise doctor vdb"})
		r.inspectPortageQueue(tree)
		return r, nil
	}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, db, true)
	if err != nil {
		return r, err
	}
	r.Records = len(pkgs)
	for _, issue := range issues {
		r.Findings = append(r.Findings, rescueFinding{"vdb", issue.Path, issue.Message, "arise doctor vdb"})
	}
	if len(pkgs) == 0 && len(issues) == 0 {
		r.Findings = append(r.Findings, rescueFinding{"vdb", db, "No installed records. Check the mounted root and VDB path.", "arise doctor vdb"})
	}
	records, err := validateVDBRecords(ctx, db, pkgs)
	if err != nil {
		return r, err
	}
	for _, f := range records.Findings {
		r.Findings = append(r.Findings, rescueFinding{"vdb", f.Path, f.Message, "arise doctor vdb"})
	}
	if prefix != "" {
		for i := range pkgs {
			pkg := &pkgs[i]
			pkg.Contents, err = contents.InPrefix(pkg.Contents, prefix)
			if err != nil {
				r.Findings = append(r.Findings, rescueFinding{"vdb", filepath.Join(db, pkg.CPV(), "CONTENTS"), err.Error(), "arise doctor vdb"})
			}
		}
	}
	r.inspectPortageQueue(tree)
	r.inspectLaunchers(tree, pkgs)
	for _, pkg := range pkgs {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		r.inspectRuntime(tree, root, pkg)
	}
	if err := r.inspectLinkage(ctx, tree, db, pkgs); err != nil {
		return r, err
	}
	r.DependenciesChecked = true
	for _, finding := range r.Findings {
		if finding.Area == "vdb" {
			r.DependenciesChecked = false
			break
		}
	}
	if r.DependenciesChecked {
		state := planadapter.InstalledState(pkgs)
		r.dependencies = planvalidate.InstalledFindings(state)
		r.FlagGaps, r.ProviderConflicts = planvalidate.ExplainProviders(state, r.dependencies)
		for _, f := range r.dependencies {
			r.Findings = append(r.Findings, rescueFinding{"deps", f.Package, f.Message, "arise doctor deps"})
		}
	}
	return r, nil
}

// A mounted system can be missing a separate /var. Never follow an
// absolute link in the standard layout into the live system's database.
func rescueDatabaseIssue(tree *os.Root, root, db string) string {
	var info os.FileInfo
	var err error
	if rel, e := filepath.Rel(root, db); e == nil && filepath.IsLocal(rel) {
		info, err = tree.Lstat(rel)
	} else {
		// An explicit --vdb-dir can name an independent backup.
		info, err = os.Lstat(db)
	}
	switch {
	case os.IsNotExist(err):
		return "Installed database missing. Check ROOT and mount the target's /var if separate. Preserve any backups."
	case err != nil:
		return fmt.Sprintf("Cannot inspect installed database. Check the mount and directory permissions (%v).", err)
	case !info.IsDir():
		return "Expected an installed database directory. Verify the mount and VDB path before repair."
	}
	return ""
}

func (r *rescueReport) inspectPortageQueue(tree *os.Root) {
	if queues, err := resumemaint.InspectPortage(tree); err != nil {
		r.Findings = append(r.Findings, rescueFinding{"portage", "mtimedb", err.Error(), "arise doctor portage"})
	} else if len(queues.Active) > 0 {
		r.Findings = append(r.Findings, rescueFinding{"portage", "resume", fmt.Sprintf("Portage recorded %d pending actions. Preserve its queue.", len(queues.Active)), "arise doctor portage"})
	}
}

func (r *rescueReport) inspectLaunchers(tree *os.Root, pkgs []vdb.Package) {
	var issues []launchers.Issue
	if r.prefix != "" {
		var err error
		issues, err = launchers.InspectPrefix(tree, pkgs)
		if err != nil {
			r.Findings = append(r.Findings, rescueFinding{"vdb", "Prefix program ownership", err.Error(), "arise doctor vdb"})
		}
	} else {
		issues = launchers.Inspect(tree, pkgs)
	}
	canPreview := r.prefix != "" && tree.Name() != r.prefix && len(r.Findings) == 0
	for _, issue := range issues {
		area := "launcher"
		if strings.HasPrefix(issue.Package, "dev-lang/python-3.") {
			area = "python"
		}
		next := "arise rescue launchers"
		if r.prefix != "" {
			next = "arise installed --check =" + issue.Package
			if canPreview && issue.Missing() {
				next = "arise rescue plan"
			}
		}
		r.Findings = append(r.Findings, rescueFinding{area, issue.Package, issue.Problem, next})
	}
}

func (r *rescueReport) inspectRuntime(tree *os.Root, root string, pkg vdb.Package) {
	if llvmtargets.Applies(pkg.Category, pkg.Package) {
		if err := llvmtargets.Check(root, pkg.Package, pkg.Slot, pkg.Use); err != nil {
			r.Findings = append(r.Findings, rescueFinding{"llvm", pkg.CPV(), err.Error(), "arise doctor llvm"})
		}
	}
	switch pkg.CP() {
	case "sys-apps/portage", "dev-lang/perl", "sys-devel/gcc", "sys-libs/glibc":
		r.inspectPortageFiles(tree, pkg)
	}
	next := "arise python-cleaner --check"
	if r.prefix != "" {
		next = "arise installed --check " + pkg.CP()
	}
	if pkg.CP() == "dev-lang/python" && !strings.Contains(pkg.Slot, "/") && !strings.Contains(pkg.Contents, " /usr/bin/python"+pkg.Slot+" ") {
		name := "usr/bin/python" + pkg.Slot
		if info, err := tree.Stat(name); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			r.Findings = append(r.Findings, rescueFinding{"python", pkg.CPV(), "Missing or unusable /" + name, next})
		}
	}
	for _, issue := range pythoncleaner.InspectPayload(tree, pkg, nil) {
		r.Findings = append(r.Findings, rescueFinding{"python", pkg.CPV(), issue.Evidence, next})
	}
}

// Only inspect entry points recorded by the installed build. Minimal systems
// and older Portage versions need not use the same wrapper layout.
func (r *rescueReport) inspectPortageFiles(tree *os.Root, pkg vdb.Package) {
	for line := range strings.SplitSeq(pkg.Contents, "\n") {
		entry, ok := contents.ParseLine(line)
		if !ok || entry.Type != "sym" && entry.Type != "obj" {
			continue
		}
		path := entry.Path
		executable := strings.HasPrefix(path, "/usr/lib/python-exec/") && strings.HasSuffix(path, "/emerge") && !launchers.Covers(pkg, path)
		switch pkg.CP() {
		case "dev-lang/perl":
			executable = path == "/usr/bin/perl" || strings.HasPrefix(path, "/usr/bin/perl5.")
		case "sys-devel/gcc":
			executable = strings.Contains(path, "/gcc-bin/") && (strings.HasSuffix(path, "/gcc") || strings.HasSuffix(path, "/g++"))
		case "sys-libs/glibc":
			executable = strings.HasPrefix(filepath.Base(path), "ld-linux") && strings.Contains(path, ".so")
		}
		if !executable && !strings.HasSuffix(path, "/site-packages/portage/__init__.py") {
			continue
		}
		info, err := tree.Stat(strings.TrimPrefix(path, "/"))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || executable && info.Mode().Perm()&0111 == 0 {
			r.Findings = append(r.Findings, rescueFinding{"launcher", pkg.CPV(), "Missing or unusable " + path, "arise installed --check " + pkg.CP()})
		}
	}
}

func runRescueDoctor(w io.Writer, root, db string, machine bool) int {
	r, err := diagnoseRescuePrefix(commandContext, root, db, targetPrefix())
	r.ERoot, r.VDBPath = root, db
	if err == nil && machine {
		err = json.NewEncoder(w).Encode(r)
	} else if err == nil {
		_, err = io.WriteString(w, rescueSummary(r, *verbose))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor rescue: %v\n", err)
		return 1
	}
	if len(r.Findings) > 0 {
		return 1
	}
	return 0
}

func runPortageDoctor(w io.Writer, root string, machine bool) int {
	tree, err := os.OpenRoot(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer tree.Close()
	queues, err := resumemaint.InspectPortage(tree)
	if err == nil && machine {
		err = json.NewEncoder(w).Encode(queues)
	} else if err == nil {
		var text strings.Builder
		switch {
		case len(queues.Active) > 0:
			text.WriteString("Portage has pending work. Check which versions are installed before planning repairs.\n")
		case len(queues.Backup) > 0:
			text.WriteString("No active Portage queue. The backup below may be stale.\n")
		default:
			text.WriteString("No pending Portage actions or saved backup queue.\n")
		}
		for _, q := range []struct {
			name  string
			items []resumemaint.PortageTask
		}{{"Active", queues.Active}, {"Backup", queues.Backup}} {
			if len(q.items) == 0 {
				continue
			}
			fmt.Fprintf(&text, "\n%s Portage queue  |  %s\n", q.name, reportCount(len(q.items), "action"))
			for _, item := range q.items {
				fmt.Fprintf(&text, "  %s %s %s in %q\n", reportText(item.Action), reportText(item.Type), reportText(item.CPV), item.Root)
			}
		}
		if len(queues.Active)+len(queues.Backup) > 0 {
			text.WriteString("Arise --resume only accepts Arise checkpoints.\n")
		}
		_, err = io.WriteString(w, text.String())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor portage: %v\n", err)
		return 1
	}
	if len(queues.Active) > 0 {
		return 1
	}
	return 0
}
