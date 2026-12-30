package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/recoveryset"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/resumemaint"
	"github.com/airencracken/arise/internal/vdb"
)

// Saved plans are evidence only. Always derive the stages and recovery paths
// again from the installed inventory and the independent repair audit.
type rescueApproval struct {
	repairPlan
	Operation string   `json:"operation"`
	Complete  bool     `json:"complete"`
	Root      string   `json:"root"`
	Options   []string `json:"options"`
	Targets   []string `json:"targets"`
	Recovery  []string `json:"recovery_packages"`
	State     string   `json:"state_sha256"`
	Digest    string   `json:"plan_sha256,omitempty"`
}

func (p rescueApproval) digest() (string, error) {
	p.Digest = ""
	data, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func rescueOptions() ([]string, error) {
	return transactionOptions("rescue apply")
}

// Re-executed transactions must use the same paths and resolver settings
// for preview and approval. Reject switches we cannot reproduce.
func transactionOptions(caller string) ([]string, error) {
	var bad string
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "pretend", "p", "json", "verbose", "v", "color", "save-plan", "plan-dir", "approve-plan", "approve-plan-sha256", "strictness", "backtrack", "resolver-timeout", "jobs", "j", "fetch-jobs", "db", "repo", "distfiles-dir", "vdb-dir", "work-dir", "binpkg-dir", "portage-config-root", "world-file", "journal-dir", "emerge-log":
		default:
			bad = f.Name
		}
	})
	if bad != "" {
		return nil, fmt.Errorf("--%s is unsupported with %s", bad, caller)
	}
	var options []string
	for _, name := range []string{"db", "repo", "distfiles-dir", "vdb-dir", "work-dir", "binpkg-dir", "portage-config-root", "world-file", "journal-dir", "emerge-log"} {
		path := flag.Lookup(name).Value.String()
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("--%s must be absolute", name)
		}
		options = append(options, "--"+name+"="+path)
	}
	for _, name := range []string{"strictness", "backtrack", "resolver-timeout", "jobs", "fetch-jobs"} {
		options = append(options, "--"+name+"="+flag.Lookup(name).Value.String())
	}
	return options, nil
}

func applyRescue(ctx context.Context, args []string) error {
	opts, err := rescueOptions()
	if err != nil {
		return err
	}
	if slices.Contains(args, "--binary") || targetsNeedCompleteGraph(args) {
		return fmt.Errorf("use rescue plan for binary or package set previews. Apply requires source repairs")
	}
	approved, err := reviewedRescueDigest(*approvePlanSHA256, *approvePlan, *planDir)
	if err != nil {
		return err
	}
	if *pretend && approved != "" {
		return fmt.Errorf("preview without approval, then rerun with the reviewed digest")
	}
	if !*pretend && (*savePlan != "" || approved == "") {
		return fmt.Errorf("preview with --pretend rescue apply, then use --approve-plan or --approve-plan-sha256")
	}
	p, before, err := prepareRescue(ctx, args, opts)
	if err != nil {
		if *pretend && p.interrupted() && *savePlan == "" {
			return errors.Join(err, p.preview())
		}
		return err
	}
	if *pretend {
		return p.preview()
	}
	if !p.Complete {
		return fmt.Errorf("no repair actions to apply")
	}
	if err := validatePlanAuthorization(approved, p.Digest); err != nil {
		return err
	}
	return p.runApproved(ctx, before)
}

func (p rescueApproval) runApproved(ctx context.Context, before rescueState) error {
	fmt.Printf("Backing up %d installed packages before the first change. This can take several minutes.\n", len(p.Recovery))
	path, err := p.backup(ctx)
	if err != nil {
		return fmt.Errorf("before first stage: %w", err)
	}
	fmt.Printf("Saved %d original packages in %s\n", len(p.Recovery), path)
	fmt.Printf("Review rollback with arise --pretend recover restore-set %q\n", path)
	err = p.execute(ctx, before, path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Rescue stopped. Check arise recover status before restoring the set. Earlier changes may have committed.")
	}
	return errors.Join(err, markRecoverySetOutcome(path, err))
}

func (p rescueApproval) preview() error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if *savePlan != "" {
		if !p.Complete {
			return fmt.Errorf("no actions to save")
		}
		path, err := savePlanDocument(*savePlan, *planDir, data)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Saved rescue plan to %s\n", path)
	}
	if *jsonOutput {
		_, err = os.Stdout.Write(append(data, '\n'))
		return err
	}
	printRepairPlan(p.repairPlan)
	if !p.Complete {
		return nil
	}
	fmt.Printf("\nBefore execution Arise will back up %d packages. Rollback is explicit.\n", len(p.Recovery))
	fmt.Printf("Review the targets, then repeat without --pretend and add --approve-plan-sha256 %s\n", p.Digest)
	return nil
}

func prepareRescue(ctx context.Context, args, opts []string) (rescueApproval, rescueState, error) {
	p := rescueApproval{Operation: "rescue", Root: commandRootPath("/"), Targets: args, Options: opts}
	var before rescueState
	if err := checkRescueQueues(p.Root); err != nil {
		return p, before, fmt.Errorf("cannot verify pending transactions: %w. Use rescue plan for a read-only diagnosis", err)
	}
	initial, err := p.snapshot()
	if err != nil {
		return p, before, err
	}
	p.repairPlan, err = planRepairs(ctx, args)
	if err != nil {
		return p, before, err
	}
	if p.Unresolved > 0 && p.Unresolved == len(p.Problems) {
		return p, before, errManualRescueReview
	}
	if p.interrupted() {
		return p, before, fmt.Errorf("search stopped before completion. Review with rescue plan and repeat before applying")
	}
	if !p.Verified || len(p.Changes) > 0 {
		return p, before, fmt.Errorf("a verified plan without policy changes is required. Review arise rescue plan")
	}
	if p.Cleanup == nil && len(p.Stages) == 0 {
		return p, before, nil
	}
	if len(args) > 0 {
		if err := p.includeExistingFindings(ctx); err != nil {
			return p, before, err
		}
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return p, before, err
	}
	p.Recovery, err = rescueCoverage(p.repairPlan, pkgs)
	if err != nil {
		return p, before, err
	}
	unchanged, err := (rescueApproval{}).snapshot()
	if err != nil {
		return p, before, err
	}
	if unchanged.digest() != initial.digest() {
		return p, before, fmt.Errorf("installed state or policy changed during rescue planning")
	}
	before, err = p.snapshot()
	if err != nil {
		return p, before, err
	}
	if !maps.Equal(initial.vdbEntries, before.vdbEntries) || initial.extra != before.extra {
		return p, before, fmt.Errorf("installed records changed during rescue planning")
	}
	p.State = before.digest()
	// Only the first stage can be resolved against the current inventory.
	// Later stages must be resolved again against the actual committed state.
	if _, err := p.review(ctx, p.steps()[0], before); err != nil {
		return p, before, err
	}
	p.Complete = true
	p.Digest, err = p.digest()
	return p, before, err
}

func rescueCoverage(plan repairPlan, pkgs []vdb.Package) ([]string, error) {
	var packages []string
	bySlot := map[string][]string{}
	for _, pkg := range pkgs {
		k := pkg.CP() + ":" + pkg.Slot
		bySlot[k] = append(bySlot[k], pkg.CPV())
	}
	removed := map[string]bool{}
	if plan.Cleanup != nil {
		for _, item := range plan.Cleanup.Results {
			removed[item.CPV] = true
			packages = append(packages, item.CPV)
		}
	}
	for _, stage := range plan.Stages {
		for _, a := range stage.Actions {
			id, err := atom.Parse(a.CPV)
			if err != nil || id.Version == nil || a.Domain != "ROOT" || a.MergeType != "source" {
				return nil, fmt.Errorf("unsupported recovery target %q", a.CPV)
			}
			old := bySlot[id.CP()+":"+a.Slot]
			if len(old) != 1 || removed[old[0]] {
				return nil, fmt.Errorf("no unique recoverable installed slot for %s:%s. New slots require separate installation", a.CPV, a.Slot)
			}
			if !slices.Contains(packages, old[0]) {
				packages = append(packages, old[0])
			}
		}
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("no recoverable actions")
	}
	return packages, nil
}

type rescueState struct {
	mutationStateSnapshot
	extra string
}

func (s rescueState) digest() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.sha256+s.extra)))
}

func (p rescueApproval) snapshot() (rescueState, error) {
	var sources []resolve.PkgAction
	for _, stage := range p.Stages {
		sources = append(sources, stage.sources...)
	}
	state, err := captureMutationState(*vdbDir, *worldFile, *portageConfigRoot, sources)
	if err != nil {
		return rescueState{}, err
	}
	h := sha256.New()
	for _, path := range []string{*worldFile, filepath.Join(filepath.Dir(*worldFile), "world_sets"), filepath.Join(*repoPath, "eclass", "kernel-2.eclass")} {
		if err := hashStatePath(h, path, path); err != nil {
			return rescueState{}, err
		}
	}
	return rescueState{state, fmt.Sprintf("%x", h.Sum(nil))}, nil
}

func checkActiveJournals(root string) error {
	return journal.CheckIdle(*journalDir, root)
}

func checkRescueQueues(root string) error {
	if err := checkActiveJournals(root); err != nil {
		return err
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	queues, err := resumemaint.InspectPortage(tree)
	if err != nil {
		return err
	}
	if len(queues.Active) > 0 {
		return fmt.Errorf("pending Portage transaction. Run arise doctor portage")
	}
	return nil
}

func (p rescueApproval) backup(ctx context.Context) (string, error) {
	lock, err := oplock.TryAcquireVDB(*vdbDir)
	if err != nil {
		return "", err
	}
	defer lock.Release()
	if err := checkRescueQueues(p.Root); err != nil {
		return "", err
	}
	current, err := p.snapshot()
	if err != nil {
		return "", err
	}
	if current.digest() != p.State {
		return "", fmt.Errorf("state changed after review")
	}
	id, err := recoveryset.NewID()
	if err != nil {
		return "", err
	}
	cfg, err := binpkg.FingerprintConfiguration(*portageConfigRoot)
	if err != nil {
		return "", err
	}
	repo, err := binpkg.FingerprintRepositoryIdentity(*repoPath)
	if err != nil {
		return "", err
	}
	req := recoveryset.Request{RequireRestorable: true, Directory: filepath.Join(*binpkgDir, ".arise-recovery"), SetID: id, OperationID: id, PlanSHA256: p.Digest, RootDir: p.Root, ConfigurationFingerprint: cfg, RepositoryFingerprint: repo}
	for _, cpv := range p.Recovery {
		req.Packages = append(req.Packages, recoveryset.Package{VDBEntryPath: filepath.Join(*vdbDir, cpv)})
	}
	return recoveryset.Publish(ctx, req)
}

func (p *rescueApproval) includeExistingFindings(ctx context.Context) error {
	report, err := diagnoseRescue(ctx, p.Root, *vdbDir)
	if err != nil {
		return err
	}
	if !report.DependenciesChecked {
		return fmt.Errorf("incomplete installed database. Run arise doctor vdb before repair")
	}
	for _, f := range report.Findings {
		if f.Area != "deps" {
			p.Problems = append(p.Problems, f.Subject+" "+f.Problem)
		}
	}
	return nil
}

func reviewedRescueDigest(hash, ref, dir string) (string, error) {
	approved, err := approvedPlanDigest(hash, ref, dir)
	if err != nil || ref == "" {
		return approved, err
	}
	path, err := resolvePlanPath(ref, dir)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var saved rescueApproval
	if err := json.Unmarshal(data, &saved); err != nil {
		return "", err
	}
	actual, err := saved.digest()
	if err != nil {
		return "", err
	}
	if saved.Operation != "rescue" || !saved.Complete || saved.interrupted() || len(saved.Changes) > 0 || !saved.Verified || actual != approved || saved.Digest != approved {
		return "", fmt.Errorf("saved rescue plan is incomplete or changed")
	}
	return approved, nil
}
