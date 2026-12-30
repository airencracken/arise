package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/distfiles"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/resolve"
)

// Each edit replaces the request for one package. Immutable snapshots also
// keep a running preview isolated from undo, redo, and subsequent key presses.
type pendingItem struct {
	target string
	remove bool
	use    useDraft
}
type pendingSet map[string]pendingItem

const useStage = "package.use"

type pendingReview struct {
	interrupted                       bool
	stage, problem, digest            string
	options, targets, later, warnings []string
	plan                              jsonPlan
	cost                              explorePlan
	use                               useDraft
	file                              string
	sources                           []resolve.PkgAction
}

func (r *pendingReview) collect(set pendingSet) error {
	r.use = useDraft{}
	for _, cp := range slices.Sorted(maps.Keys(set)) {
		item := set[cp]
		if item.remove {
			r.later = append(r.later, item.target)
			continue
		}
		r.targets = append(r.targets, item.target)
		for key, on := range item.use {
			a, err := atom.ParsePackageAtom(key.atom)
			if err != nil || strings.ContainsAny(key.atom, " \t\n\r") || a.Category == "" || a.Slot == "" || a.CP()+":"+a.Slot != key.atom || !depstring.ValidUseName(key.flag) {
				return fmt.Errorf("invalid USE edit %q %q", key.atom, key.flag)
			}
			if prev, ok := r.use[key]; ok && prev != on {
				return fmt.Errorf("conflicting edits for %s %s. Remove one of the conflicting requests", key.atom, key.flag)
			}
			r.use[key] = on
		}
	}
	r.stage = "install"
	if len(r.targets) == 0 {
		r.stage = "uninstall"
		r.targets, r.later = r.later, nil
	} else if len(r.use) > 0 {
		r.stage = useStage
	}
	if len(r.targets) == 0 {
		return fmt.Errorf("nothing staged")
	}
	return nil
}

func (r *pendingReview) preview(ctx context.Context, set pendingSet) error {
	if err := r.collect(set); err != nil {
		return err
	}
	opts, err := transactionOptions("pending changes")
	if err != nil {
		return err
	}
	r.options = opts
	if r.stage == useStage {
		return r.previewUse(ctx)
	}
	if r.stage == "install" {
		r.options = append(r.options, "--newuse", "--complete-graph")
		if slices.Contains(r.targets, "@world") {
			r.options = append(r.options, "--update", "--deep")
		}
	}
	cmd := r.command(ctx, "--pretend", "--json")
	var diag bytes.Buffer
	cmd.Stderr = &diag
	data, err := cmd.Output()
	if err != nil {
		return r.previewError(data, diag.String(), err)
	}
	if err := json.Unmarshal(data, &r.plan); err != nil {
		return fmt.Errorf("read transaction preview: %w", err)
	}
	if err := r.verify(); err != nil {
		return err
	}
	r.warnings = slices.Clone(r.plan.Warnings)
	if r.plan.DeferredUpdates != nil {
		r.warnings = append(r.warnings, r.plan.DeferredUpdates.Summary())
	}
	r.estimate(ctx)
	return ctx.Err()
}

func (r *pendingReview) previewError(data []byte, diag string, err error) error {
	var problem jsonPlan
	if json.Unmarshal(data, &problem) == nil {
		if len(problem.Conflicts) > 0 {
			return fmt.Errorf("conflicts: %s", strings.Join(problem.Conflicts, "\n"))
		}
		if problem.Error != "" {
			return fmt.Errorf("%s", problem.Error)
		}
	}
	return fmt.Errorf("%s preview: %w\n%s", r.stage, err, diag)
}

func (r *pendingReview) verify() error {
	r.digest = ""
	p := r.plan
	operation := r.stage
	if operation == "install" && slices.Contains(r.targets, "@world") {
		operation = "update"
	}
	digest, err := hex.DecodeString(p.PlanSHA256)
	if err != nil || len(digest) != 32 || p.Schema != 1 || p.Operation != operation || !slices.Equal(p.Targets, r.targets) ||
		!p.Complete || p.Resolution.Incomplete != nil || !p.Resolution.Verified || p.Resolution.Verification != resolve.VerificationVerified || p.Error != "" || len(p.Conflicts) > 0 {
		return fmt.Errorf("no complete verified %s plan for these targets", operation)
	}
	if operation == "uninstall" && !r.matchesRemovals() {
		return fmt.Errorf("removal would affect a different version or additional packages. Refresh Packages and select each version explicitly")
	}
	r.digest = p.PlanSHA256
	return nil
}

// Even if the installed database changed after browsing, a request for a
// single version must never expand to other slots or equivalent revisions.
func (r *pendingReview) matchesRemovals() bool {
	if len(r.plan.Actions) != 0 || len(r.targets) == 0 || len(r.plan.Uninstall) != len(r.targets) {
		return false
	}
	expected := map[string]string{}
	for _, target := range r.targets {
		a, err := atom.ParsePackageAtom(target)
		if err != nil || a.Op != atom.OpEq || a.Version == nil {
			return false
		}
		expected[a.CPV()] = a.Repo
	}
	for _, a := range r.plan.Uninstall {
		repo, ok := expected[a.CPV]
		if !ok || (repo != "" && a.Repository != repo) {
			return false
		}
		delete(expected, a.CPV)
	}
	return true
}

func (r *pendingReview) command(ctx context.Context, flags ...string) *exec.Cmd {
	args := append(slices.Clone(r.options), flags...)
	args = append(args, r.stage)
	args = append(args, r.targets...)
	cmd := exec.CommandContext(ctx, "/proc/self/exe", args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	return cmd
}

func (r *pendingReview) estimate(ctx context.Context) {
	if len(r.plan.Actions) == 0 {
		return
	}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err == nil {
		defer db.Close()
	}
	estimates := loadMergeEstimates(*emergeLog)
	var sizes distfiles.DownloadSizer
	r.cost.costs = make([]buildCost, len(r.plan.Actions))
	for i, a := range r.plan.Actions {
		c := &r.cost.costs[i]
		if ctx.Err() != nil {
			return
		}
		cat, name, version, e := atom.SplitCPV(a.CPV)
		if e != nil || a.MergeType == "binary" {
			continue
		}
		cp := cat + "/" + name
		if t, ok := mergehistory.Predict(estimates.events[cp], cp, a.CPV, a.Repository, commandEnv("ROOT", "/")); ok {
			c.timed = true
			c.elapsed = time.Duration(t.Seconds * float64(time.Second))
			r.cost.MergeSeconds += int64(t.Seconds)
			r.cost.Timed++
		}
		if err != nil {
			continue
		}
		versions, e := ingest.QueryVersions(db, cp)
		if e != nil {
			continue
		}
		for _, v := range versions {
			if v.Version != version || v.Repository != a.Repository {
				continue
			}
			use := map[string]bool{}
			for _, flag := range a.UseEnabled {
				use[flag] = true
			}
			if size, e := sizes.EstimateSize(v.RepositoryPath, cat, name, v.SRC_URI, *distfilesDir, use); e == nil {
				c.bytes, c.sized = size, true
				r.cost.DownloadBytes += size
				r.cost.Sized++
			}
			break
		}
	}
}

func (r *pendingReview) summary() string {
	builds := len(r.plan.Actions)
	parts := []string{reportCount(builds, "build"), reportCount(len(r.plan.Uninstall), "removal")}
	if len(r.later) > 0 {
		parts = append(parts, reportCount(len(r.later), "removal request")+" later")
	}
	if len(r.warnings) > 0 {
		parts = append(parts, reportCount(len(r.warnings), "warning"))
	}
	if r.cost.Sized > 0 {
		parts = append(parts, formatSize(r.cost.DownloadBytes)+" known")
	}
	if r.cost.Timed > 0 {
		parts = append(parts, formatEstimate(time.Duration(r.cost.MergeSeconds)*time.Second)+" estimated")
	}
	return strings.Join(parts, " · ")
}

func (r *pendingReview) details() string {
	var lines []string
	digestLabel := "Plan SHA-256"
	if r.stage == useStage {
		digestLabel = "System state SHA-256"
		lines = append(lines, "# Save USE settings only", "Create "+r.file)
		lines = append(lines, r.use.lines()...)
		lines = append(lines, "The file persists. Review the new package plan before starting builds.")
	} else {
		lines = append(lines, "# Verified "+r.stage, strings.Join(r.targets, "  "))
		if world := r.plan.Options.WorldSelections; len(world) > 0 {
			lines = append(lines, "Select in world   "+strings.Join(world, "  "))
		}
		if r.stage == "uninstall" {
			lines = append(lines, "Review every version below. Standalone uninstall leaves world selections unchanged.")
		}
	}
	if len(r.later) > 0 {
		lines = append(lines, "# Separate removal review after installs", strings.Join(r.later, "  "))
	}
	if n := len(r.plan.Actions); n > 0 {
		lines = append(lines, r.costDetails(n))
		lines = append(lines, r.longestBuilds()...)
	}
	lines = append(lines, fmt.Sprintf("%d warnings · Scroll through all proposed actions before applying.", len(r.warnings)), digestLabel+"   "+r.digest)
	return strings.Join(lines, "\n")
}

func (r *pendingReview) longestBuilds() []string {
	if len(r.plan.Actions) < 2 {
		return nil
	}
	var timed []int
	for i, c := range r.cost.costs {
		if c.timed {
			timed = append(timed, i)
		}
	}
	if len(timed) == 0 {
		return nil
	}
	slices.SortStableFunc(timed, func(a, b int) int { return cmp.Compare(r.cost.costs[b].elapsed, r.cost.costs[a].elapsed) })
	lines := []string{"# Longest estimated builds"}
	for _, i := range timed[:min(3, len(timed))] {
		lines = append(lines, formatEstimate(r.cost.costs[i].elapsed)+"   "+r.plan.Actions[i].CPV)
	}
	return lines
}

func (r *pendingReview) costDetails(n int) string {
	download, eta := "unknown", "unknown"
	if r.cost.Sized > 0 {
		download = formatSize(r.cost.DownloadBytes)
	}
	if r.cost.Timed > 0 {
		eta = formatEstimate(time.Duration(r.cost.MergeSeconds) * time.Second)
	}
	return fmt.Sprintf("Download   %s (%d/%d known)\nSerial merge estimate   %s (%d/%d timed)", download, r.cost.Sized, n, eta, r.cost.Timed, n)
}

func (c buildCost) details() string {
	download, eta := "unknown", "unknown"
	if c.sized {
		download = formatSize(c.bytes)
	}
	if c.timed {
		eta = formatEstimate(c.elapsed)
	}
	return "Download   " + download + "\nMerge estimate   " + eta
}

func (r *pendingReview) previewUse(ctx context.Context) error {
	before, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
	if err != nil {
		return err
	}
	target := r.targets[0]
	if slices.Contains(r.targets, "@world") {
		target = "@world"
	}
	s, err := openExplorer(target)
	if err != nil {
		return err
	}
	s.cfg.CompleteGraph = true
	// A draft can outlive the profile or recipe that exposed these controls.
	base := s.solveTargets(ctx, r.targets, nil)
	if err := validateDraft(exploreChoices(base, ""), r.use); err != nil {
		return err
	}
	p := s.solveTargets(ctx, r.targets, r.use)
	if !p.Verified {
		return fmt.Errorf("USE preview blocked: %s", p.Problem)
	}
	r.plan.Actions, r.plan.Uninstall = p.Actions, p.Uninstall
	r.cost, r.sources, r.warnings = p, p.choices, p.Warnings
	r.file = filepath.Join(*portageConfigRoot, "package.use", fmt.Sprintf("zzzz-arise-%d", time.Now().UnixNano()))
	r.digest, err = mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, r.sources)
	if err != nil {
		return err
	}
	after, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
	if err != nil {
		return err
	}
	if before != after {
		return fmt.Errorf("system changed during USE preview. Refresh with r")
	}
	return ctx.Err()
}

// A saved edit might no longer refer to a flag in the current profile.
func validateDraft(groups [][]useChoice, draft useDraft) error {
	available := map[useEdit]bool{}
	for _, group := range groups {
		for _, c := range group {
			if _, ok := available[c.key]; !ok || c.lock != "" {
				available[c.key] = c.lock == ""
			}
		}
	}
	for key := range draft {
		if !available[key] {
			return fmt.Errorf("%s %s is unavailable or locked. Remove the stale edit and preview again", key.atom, key.flag)
		}
	}
	return nil
}
