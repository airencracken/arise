// Package vdbrepair plans narrow, offline repairs of installed dependencies.
// Neither the installed environment nor the repository ebuild is executed.
package vdbrepair

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/moveinst"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/vdb"
)

type Request struct {
	Root        string   `json:"root"`
	VDB         string   `json:"vdb"`
	Journal     string   `json:"journal"`
	Backup      string   `json:"from_vdb,omitempty"`
	Repo        string   `json:"from_repo,omitempty"`
	RestoreIUse bool     `json:"restore_iuse,omitempty"`
	Targets     []string `json:"targets,omitempty"`
}

type Document struct {
	Schema    int    `json:"schema"`
	Operation string `json:"operation"`
	Complete  bool   `json:"complete"`
	Request
	PlanSHA256 string            `json:"plan_sha256"`
	Warning    string            `json:"warning,omitempty"`
	Actions    []moveinst.Action `json:"actions"`
	Records    map[string]string `json:"record_sha256"`
}

func inside(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(rel)
}

func (r Request) validate() error {
	if (r.Backup == "") == (r.Repo == "") {
		return fmt.Errorf("specify exactly one trusted source with --from-vdb DIR or --from-repo DIR")
	}
	if r.RestoreIUse && (r.Repo == "" || len(r.Targets) == 0) {
		return fmt.Errorf("--restore-iuse requires --from-repo and exact installed CPVs")
	}
	source := r.Backup
	if source == "" {
		source = r.Repo
	}
	for _, path := range []string{r.Root, r.VDB, source, r.Journal} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("expected a clean absolute path, got %q", path)
		}
		if err := rejectLinks(path); err != nil {
			return err
		}
	}
	if !inside(r.Root, r.VDB) || r.Root == r.VDB || inside(r.VDB, source) || inside(source, r.VDB) || inside(r.VDB, r.Journal) || inside(source, r.Journal) || inside(r.Journal, r.VDB) || inside(r.Journal, source) {
		return fmt.Errorf("require VDB below ROOT and separate VDB, repair source and journal paths")
	}
	for _, path := range []string{r.VDB, source} {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			return fmt.Errorf("missing or inaccessible directory %q", path)
		}
	}
	return nil
}

func Plan(ctx context.Context, r Request) (Document, error) {
	if err := r.validate(); err != nil {
		return Document{}, err
	}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, r.VDB, false)
	if err != nil {
		return Document{}, err
	}
	if len(issues) > 0 {
		return Document{}, fmt.Errorf("inspect with doctor vdb before repair: %s: %s", issues[0].Path, issues[0].Message)
	}
	doc := Document{Schema: 1, Operation: "maintain-vdb", Complete: true, Request: r, Actions: []moveinst.Action{}, Records: map[string]string{}}
	wanted := make(map[string]bool)
	for _, cpv := range r.Targets {
		wanted[cpv] = true
	}
	for _, pkg := range pkgs {
		if err := ctx.Err(); err != nil {
			return Document{}, err
		}
		if len(r.Targets) > 0 && !wanted[pkg.CPV()] {
			continue
		}
		delete(wanted, pkg.CPV())
		if err := doc.inspect(pkg); err != nil {
			return Document{}, fmt.Errorf("%s: %w", pkg.CPV(), err)
		}
	}
	for cpv := range wanted {
		return Document{}, fmt.Errorf("no installed record for exact CPV %q", cpv)
	}
	if r.Repo != "" && len(doc.Actions) > 0 {
		doc.Warning = "Repository expressions cannot recover historical USE or ABI bindings. Rebuild each reconstructed package."
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return Document{}, err
	}
	doc.PlanSHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	return doc, nil
}

func (d *Document) inspect(pkg vdb.Package) error {
	cpv := pkg.CPV()
	dir := filepath.Join(d.VDB, cpv)
	action := moveinst.Action{CPV: cpv, ResultCPV: cpv, From: dir, To: dir, Files: map[string]string{}}
	for _, field := range []struct{ key, value string }{
		{"BDEPEND", pkg.BDepend}, {"DEPEND", pkg.Depend}, {"IDEPEND", pkg.IDepend}, {"PDEPEND", pkg.PDepend}, {"RDEPEND", pkg.RDepend}, {"REQUIRED_USE", pkg.RequiredUse},
	} {
		if problem := depstring.MetadataProblem(field.key, field.value, pkg.EAPI); problem != "" {
			action.Files[field.key] = field.value
			action.Reasons = append(action.Reasons, field.key+": "+problem)
		}
	}
	// Empty dependency fields are legitimate. Only compare them to an
	// identical installed build when the user named this exact CPV.
	compareEmpty := d.Backup != "" && len(d.Targets) > 0
	if len(action.Files) == 0 && !d.RestoreIUse && !compareEmpty {
		return nil
	}
	record, err := identity(dir, pkg)
	if err != nil {
		return err
	}
	var cache map[string]string
	if d.Backup != "" {
		backup, err := identity(filepath.Join(d.Backup, cpv), pkg)
		if err != nil {
			return err
		}
		if len(record) != len(backup) {
			return fmt.Errorf("different backup build evidence")
		}
		for key, value := range record {
			if other, found := backup[key]; !found || other != value {
				return fmt.Errorf("backup differs in %s", key)
			}
		}
	} else {
		cache, err = repositoryCache(d.Repo, pkg, record)
		if err != nil {
			return err
		}
	}
	if d.RestoreIUse {
		if err := extendIUse(&action, record["IUSE"], cache["IUSE"]); err != nil {
			return err
		}
		if len(action.Files) == 0 {
			return nil
		}
	}
	// Bind approval to all six original files, including healthy fields and
	// whitespace discarded by the installed package reader.
	for _, key := range []string{"BDEPEND", "DEPEND", "IDEPEND", "PDEPEND", "RDEPEND", "REQUIRED_USE"} {
		old, damaged := action.Files[key]
		raw, err := read(filepath.Join(dir, key))
		if os.IsNotExist(err) && !damaged {
			if !compareEmpty {
				continue
			}
		} else if err != nil {
			return err
		} else {
			record[key] = raw
		}
		if compareEmpty && !damaged && strings.TrimSpace(raw) == "" {
			saved, readErr := read(filepath.Join(d.Backup, cpv, key))
			if os.IsNotExist(readErr) {
				continue
			}
			if readErr != nil {
				return readErr
			}
			if strings.TrimSpace(saved) == "" {
				continue
			}
			if problem := depstring.MetadataProblem(key, saved, pkg.EAPI); problem != "" {
				return fmt.Errorf("backup %s: %s", key, problem)
			}
			action.Files[key] = saved
			action.Reasons = append(action.Reasons, key+": missing or empty compared with matching backup")
			continue
		}
		if !damaged {
			continue
		}
		if strings.TrimSpace(raw) != strings.TrimSpace(old) || depstring.MetadataProblem(key, raw, pkg.EAPI) == "" {
			return fmt.Errorf("%s changed during inspection", key)
		}
		value, err := d.replacement(cpv, key, raw, cache)
		if err != nil {
			return err
		}
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("empty replacement for %s", key)
		}
		if issue := depstring.MetadataProblem(key, value, pkg.EAPI); issue != "" {
			return fmt.Errorf("replacement %s: %s", key, issue)
		}
		action.Files[key] = value
	}
	if len(action.Files) == 0 {
		return nil
	}
	d.Records[cpv] = recordDigest(record)
	d.Actions = append(d.Actions, action)
	return nil
}

// CheckIdle identifies interrupted work before a no-op or digest check
// can hide it. Apply repeats the check under the VDB lock.
func (r Request) CheckIdle() error {
	active, err := journal.ActiveForRoot(r.Journal, "--all-active", r.Root)
	if err != nil {
		return err
	}
	if len(active) > 0 {
		return fmt.Errorf("active operation journal found, inspect arise recover status first")
	}
	return nil
}

// Apply rebuilds the plan under Portage's lock. Saved JSON is never executed.
func Apply(ctx context.Context, r Request, digest string) error {
	if err := r.validate(); err != nil {
		return err
	}
	lock, err := oplock.TryAcquireVDB(r.VDB)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := r.CheckIdle(); err != nil {
		return err
	}
	current, err := Plan(ctx, r)
	if err != nil {
		return err
	}
	if digest != current.PlanSHA256 {
		return fmt.Errorf("repair plan changed, review a new plan")
	}
	if len(current.Actions) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return moveinst.Apply(current.Actions, moveinst.ApplyConfig{RootDir: r.Root, VDBRoot: r.VDB, JournalDir: r.Journal})
}
