package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
)

type cleanupPlan struct {
	Schema     int            `json:"schema"`
	Command    string         `json:"command"`
	Operation  string         `json:"operation"`
	Mode       string         `json:"mode"`
	Complete   bool           `json:"complete"`
	PlanSHA256 string         `json:"plan_sha256,omitempty"`
	Blocker    string         `json:"blocker,omitempty"`
	Impact     *cleanupImpact `json:"impact,omitempty"`
	cleanupPreview
}

func runDepclean(ctx context.Context, args []string) error {
	if *nodeps || *resume || *autoUnmaskW {
		return fmt.Errorf("cleanup requires complete dependency checks and a fresh plan")
	}
	if !*pretend {
		approved, err := approvedPlanDigest(*approvePlanSHA256, *approvePlan, *planDir)
		if err != nil {
			return err
		}
		if approved == "" {
			return fmt.Errorf("cleanup is read-only without approval. Preview with arise --pretend depclean [atom ...] and review the exact removals first")
		}
		return applyCleanup(ctx, args, approved)
	}
	p, pkgs, cfg, err := reviewCleanup(ctx, args)
	if err != nil {
		return err
	}
	if len(p.Results) > 0 {
		p.Impact, err = measureCleanup(ctx, pkgs, cfg, p.Results)
		if err != nil {
			return err
		}
	}
	if err := emitSavableMutationPlan("depclean", p); err != nil {
		return err
	}
	if !*jsonOutput {
		p.print()
		if p.Impact != nil {
			p.Impact.print()
			if *verbose {
				for _, row := range p.Impact.Rows {
					fmt.Printf("  %s  %s  compile %s  remerge %s  local binary %s\n", row.CPV, formatSize(row.Bytes), row.Compile.display(1), row.Rebuild.display(1), row.Binary)
				}
			}
		}
		if p.Blocker != "" {
			fmt.Println("Cannot apply this preview.", reportText(p.Blocker))
		}
		if p.Complete {
			fmt.Printf("After review, repeat without --pretend and put --approve-plan-sha256 %s before the command.\n", p.PlanSHA256)
		}
		fmt.Println("Preview only. No packages or world entries were changed.")
	}
	return nil
}

func reviewCleanup(ctx context.Context, args []string) (cleanupPlan, []vdb.Package, *portage.Config, error) {
	p := cleanupPlan{Schema: 1, Command: "depclean", Mode: "preview", Operation: "depclean"}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return p, nil, nil, err
	}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return p, nil, nil, err
	}
	p.cleanupPreview, err = selectCleanup(ctx, args, pkgs, cfg)
	if err != nil || len(p.Results) == 0 {
		return p, pkgs, cfg, err
	}
	if err := p.authorizeOrder(ctx, args, pkgs); err != nil {
		p.Blocker = err.Error()
	} else {
		p.Complete = true
	}
	return p, pkgs, cfg, ctx.Err()
}

// The removal hooks may impose a stricter order than the dependency closure.
// Reproduce it in the preview, then independently check it against the VDB
// and actual ELF consumers under the lock. Advisory costs never grant consent.
func (p *cleanupPlan) authorizeOrder(ctx context.Context, args []string, pkgs []vdb.Package) error {
	items := map[string]cleanupItem{}
	var ids []string
	for _, item := range p.Results {
		ids = append(ids, item.CPV)
		items[item.CPV] = item
	}
	for _, raw := range p.Deselect {
		if !slices.ContainsFunc(p.Results, func(i cleanupItem) bool { return portage.PackageAtomMatches(raw, i.CPV, i.Slot, i.Repository) }) {
			return fmt.Errorf("%s is still required. Keep its world entry or review arise deselect separately", raw)
		}
	}
	actions, err := p.removals()
	if err != nil {
		return err
	}
	elf, err := cleanupELF(ctx, *vdbDir, pkgs, ids)
	if err != nil {
		return err
	}
	ordered, err := resolve.OrderUninstalls(uninstallGraph(pkgs), actions, elf)
	if err != nil {
		return err
	}
	for i, a := range ordered {
		p.Results[i] = items[a.Atom.CPV()]
		p.Targets[i] = "=" + a.Atom.CPV()
	}
	state, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, ordered)
	if err != nil {
		return err
	}
	h := sha256.New()
	if err := json.NewEncoder(h).Encode([]any{"arise.depclean.v1", commandEnv("ROOT", "/"), targetPrefix(), *worldFile, *vdbDir, *portageConfigRoot, *strictnessMode, args, state, p.cleanupPreview}); err != nil {
		return err
	}
	p.PlanSHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return nil
}

func applyCleanup(ctx context.Context, args []string, approved string) error {
	lock, err := oplock.TryAcquireVDB(*vdbDir, commandBuildRoots().PhaseDependencies()...)
	if err != nil {
		return err
	}
	defer lock.Release()
	selection, err := oplock.TryAcquirePath(*worldFile)
	if err != nil {
		return err
	}
	defer selection.Release()
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		return err
	}
	p, pkgs, cfg, err := reviewCleanup(ctx, args)
	if err != nil {
		return err
	}
	if !p.Complete {
		return fmt.Errorf("no executable cleanup plan. %s", p.Blocker)
	}
	if err := validatePlanAuthorization(approved, p.PlanSHA256); err != nil {
		return err
	}
	commit := &cleanupCommit{entries: p.Deselect, recheck: func() error {
		// Backup capture and interactive confirmation can be slow. Repeat
		// authorization at the last boundary before the first removal.
		current, _, _, err := reviewCleanup(ctx, args)
		if err != nil {
			return err
		}
		if !current.Complete {
			return fmt.Errorf("cleanup no longer executable. %s", current.Blocker)
		}
		return validatePlanAuthorization(approved, current.PlanSHA256)
	}}
	if err := commit.prepare(); err != nil {
		return err
	}
	paths := make([]string, len(p.Results))
	ids := make([]string, len(p.Results))
	for i, item := range p.Results {
		ids[i] = item.CPV
		paths[i] = filepath.Join(*vdbDir, item.CPV)
	}
	saved := map[string]*rebuild.SavedRemoval{}
	result, err := checkUninstall(pkgs, ids, uninstallConfig(cfg), saved)
	if err != nil {
		return err
	}
	if len(result.Uninstall) != len(ids) {
		return fmt.Errorf("removal set changed during verification")
	}
	for i, a := range result.Uninstall {
		if a.Atom.CPV() != ids[i] {
			return fmt.Errorf("removal order changed during verification")
		}
	}
	if *ask && !confirmUninstall(os.Stdin, os.Stdout, ids) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return executeUninstall(*repoPath, paths, saved, result, p.PlanSHA256, commit)
}

type cleanupCommit struct {
	recheck func() error
	entries []string
	before  string
}

func (c *cleanupCommit) prepare() error {
	if len(c.entries) == 0 {
		return nil
	}
	f, err := os.Lstat(*worldFile)
	if err != nil {
		return err
	}
	if !f.Mode().IsRegular() {
		return fmt.Errorf("expected a regular world file")
	}
	rel, err := filepath.Rel(commandEnv("ROOT", "/"), *worldFile)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("world file outside transaction root")
	}
	c.before, err = worldStateSHA256(*worldFile)
	return err
}

// The world lock spans the entire batch. Keep the selection through any
// interrupted unmerge. Only the final atomic world write needs a new journal.
func (c *cleanupCommit) finish() error {
	if len(c.entries) == 0 {
		return nil
	}
	now, err := worldStateSHA256(*worldFile)
	if err != nil {
		return err
	}
	if now != c.before {
		return fmt.Errorf("world changed during removal")
	}
	root := commandEnv("ROOT", "/")
	var j *journal.Journal
	if root == "/" {
		j, err = journal.BeginLiveRoot(*journalDir)
	} else {
		j, err = journal.Begin(*journalDir, root)
	}
	if err != nil {
		return err
	}
	if err = j.Capture(*worldFile); err == nil {
		err = world.DeselectLocked(*worldFile, c.entries)
	}
	if err == nil {
		err = j.Commit()
	}
	if err != nil {
		return errors.Join(err, j.Rollback())
	}
	fmt.Printf("Removed from world after successful cleanup: %s\n", reportText(strings.Join(c.entries, ", ")))
	return nil
}
