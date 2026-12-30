//go:build tui

package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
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
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/resolve"
)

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
				return fmt.Errorf("conflicting edits for %s %s. Remove one request with x", key.atom, key.flag)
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

// The reviewed file is a new fragment. Never follow a package.use symlink,
// replace a user's file, or approve the resulting package plan implicitly.
func (r *pendingReview) publishUse(ctx context.Context) error {
	if !allowPendingWrites() || r.stage != useStage || len(r.use) == 0 {
		return fmt.Errorf("USE writes disabled")
	}
	lock, err := oplock.TryAcquireVDB(*vdbDir, commandBuildRoots().PhaseDependencies()...)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		return err
	}
	state, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, r.sources)
	if err != nil {
		return err
	}
	if state != r.digest {
		return fmt.Errorf("state changed since review")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return publishUseFragment(r.file, strings.Join(r.use.lines(), "\n")+"\n")
}

func publishUseFragment(path, data string) error {
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("requires an existing package.use directory. Keep your current configuration and review the rules manually")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	opened, err := d.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return fmt.Errorf("package.use changed while opening")
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() >= filepath.Base(path) {
			return fmt.Errorf("cannot put this rule after %q without changing existing priority", e.Name())
		}
	}
	tmp := ".arise-use-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.WriteString(data)
	if err == nil {
		err = f.Chmod(0644)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := root.Link(tmp, filepath.Base(path)); err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		return fmt.Errorf("published %s but directory sync failed: %w", path, err)
	}
	return nil
}
