// Package executor connects verified resolver actions to the serial build and
// transaction pipeline. Live ROOT remains fail-closed until lifecycle writes
// are staged inside the journal boundary.
package executor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/fetch"
	"github.com/airencracken/arise/internal/humansize"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

type PackageRunner func(context.Context, string, *rebuild.RebuildConfig) error
type ActionPreflight func(resolve.PkgAction, *rebuild.RebuildConfig) error
type FreeSpace func(string) (uint64, error)
type MutationLockAcquirer func(context.Context, string) (func() error, error)

type PreflightFailure struct {
	Action resolve.PkgAction
	Err    error
}

func (f PreflightFailure) Error() string {
	return fmt.Sprintf("preflight %s: %v", actionLabel(f.Action), f.Err)
}

func (f PreflightFailure) Unwrap() error { return f.Err }

func (f PreflightFailure) FailedPackage() string {
	if f.Action.Atom == nil {
		return ""
	}
	return actionLabel(f.Action)
}

func (f PreflightFailure) ErrorHeading() string {
	if f.Action.Atom == nil {
		return "Plan preflight failed"
	}
	return "preflight " + actionLabel(f.Action)
}

// PreflightAll validates install actions and their blocker removals without
// applying Execute's live-root size limits. It performs no fetch, build,
// merge, VDB/world, journal, resume or operation-lock mutation and returns the
// complete failure set for large-plan compatibility audits.
func PreflightAll(result *resolve.ResolveResult, base rebuild.RebuildConfig) []PreflightFailure {
	return PreflightAllContext(context.Background(), result, base, nil)
}

type PreflightProgress func(index, total int, action resolve.PkgAction)

func PreflightAllContext(ctx context.Context, result *resolve.ResolveResult, base rebuild.RebuildConfig, onStart PreflightProgress) []PreflightFailure {
	if result == nil || !result.Verified || result.Verification != resolve.VerificationVerified || len(result.Conflicts) != 0 {
		return []PreflightFailure{{Err: fmt.Errorf("refusing non-verified plan")}}
	}
	var failures []PreflightFailure
	for index, action := range result.Install {
		if onStart != nil {
			onStart(index+1, len(result.Install), action)
		}
		actionCfg := actionRebuildConfig(base, action)
		if err := preflightAction(ctx, action, &actionCfg); err != nil {
			failures = append(failures, PreflightFailure{Action: action, Err: err})
			if ctx.Err() != nil {
				return failures
			}
		}
	}
	if _, err := planBlockerRemovals(result, base); err != nil {
		failures = append(failures, PreflightFailure{Err: err})
	}
	return failures
}

type Config struct {
	WorldSelections []string
	Rebuild         rebuild.RebuildConfig
	ResumePath      string
	Resume          bool
	ResumeSHA256    string
	ResumeOptions   *resolve.ResumeOptions
	OnResumePath    func(string)
	// FinishTransaction commits caller bookkeeping while the checkpoint lease
	// is still held. Success retires the checkpoint before releasing that lease.
	FinishTransaction func() error
	Jobs              int
	Resources         *buildusage.Plan
	OnBuildUsage      func(resolve.PkgAction, buildusage.Cost)
	ReadyRank         []int // Optional priority per resolved action. Never bypass prerequisites.
	LoadAverage       float64
	// TmpdirRequireFreeGB mirrors emerge's --jobs-tmpdir-require-free-gb:
	// parallel job admission is reduced when the scaled reserve is unavailable.
	TmpdirRequireFreeGB   int
	FreeSpace             FreeSpace
	AcquireMutationLock   MutationLockAcquirer
	Runner                PackageRunner
	Preflight             ActionPreflight
	OnPreflightStart      PreflightProgress
	OnActionStart         func(index, total int, action resolve.PkgAction)
	OnActionInstall       func(index, total int, action resolve.PkgAction)
	OnActionCompile       func(index int, repository string, elapsed time.Duration)
	OnActionStage         func(index, total int, action resolve.PkgAction, stage string)
	OnActionProgress      func(index, total int, action resolve.PkgAction, stage string, current, stageTotal int)
	OnActionNotice        func(index, total int, action resolve.PkgAction, class, message string)
	OnActionFollowUpError func(index, total int, action resolve.PkgAction, err error)
	OnActionComplete      func(index, total int, action resolve.PkgAction)
	OnSpaceWait           func(path string, available, required uint64)
	// ValidateLocked reruns state authorization after acquiring the live VDB
	// lock and immediately before each prepared package mutates live state.
	ValidateLocked func() error
	// RecordLockedMutation advances the caller's expected state fingerprint
	// after an Arise commit and before the live VDB lock is released.
	RecordLockedMutation func() error
	// PrepareMutation must durably publish prerequisites such as a complete
	// recovery set. It runs once after locked validation and immediately before
	// the first package mutation; builds may already have completed by then.
	PrepareMutation func(context.Context) error
	removalCount    int
}

func Execute(ctx context.Context, result *resolve.ResolveResult, cfg Config) (returnErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if result == nil || !result.Verified || result.Verification != resolve.VerificationVerified || len(result.Conflicts) != 0 {
		return fmt.Errorf("executor: refusing non-verified plan")
	}
	root, err := filepath.Abs(cfg.Rebuild.RootDir)
	if err != nil {
		return fmt.Errorf("executor: resolve ROOT: %w", err)
	}
	if filepath.Clean(root) == string(filepath.Separator) {
		if !cfg.Rebuild.AllowLiveRoot {
			return fmt.Errorf("executor: live ROOT requires explicit canary eligibility")
		}
		if len(result.Install) == 0 {
			return fmt.Errorf("executor: live execution requires at least one install action")
		}
		if len(result.Install) > 2 && cfg.ResumePath == "" {
			return fmt.Errorf("executor: live plans larger than two actions require durable resume state")
		}
		for _, item := range result.Install {
			if action := item.Action; action != "install" && action != "reinstall" && action != "update" {
				return fmt.Errorf("executor: live execution does not support action %q for %s", action, actionLabel(item))
			}
		}
	}
	removals, err := planBlockerRemovals(result, cfg.Rebuild)
	if err != nil {
		return err
	}
	cfg.removalCount = len(result.Uninstall)
	if err := cfg.Resources.Validate(len(result.Install)); err != nil {
		return fmt.Errorf("executor: %w", err)
	}
	if cfg.Resources != nil && len(result.Uninstall) > 0 {
		return fmt.Errorf("executor: resource scheduling cannot reorder blocker removals")
	}
	if len(cfg.ReadyRank) > 0 && (len(cfg.ReadyRank) != len(result.Install) || cfg.Jobs < 2 || len(result.Uninstall) > 0) {
		return fmt.Errorf("executor: ready priorities require one rank per install and a parallel plan without removals")
	}
	if err := validateActionGraph(result.Install); err != nil {
		return err
	}
	if cfg.Rebuild.BuildOnly {
		for _, action := range result.Install {
			if action.MergeType == "binary" {
				return fmt.Errorf("executor: build-only execution requires source actions")
			}
		}
	}
	if cfg.Runner == nil {
		cfg.Runner = func(ctx context.Context, label string, packageConfig *rebuild.RebuildConfig) error {
			if packageConfig.BinaryPackagePath != "" {
				return rebuild.InstallBinaryPackage(ctx, label, packageConfig)
			}
			return rebuild.RebuildPackage(ctx, label, packageConfig)
		}
	}
	if cfg.Rebuild.Fetcher == nil {
		cfg.Rebuild.Fetcher = &fetch.Fetcher{}
	}
	if cfg.Rebuild.CallbackLock == nil {
		cfg.Rebuild.CallbackLock = &sync.Mutex{}
	}
	if cfg.Preflight == nil {
		cfg.Preflight = func(action resolve.PkgAction, cfg *rebuild.RebuildConfig) error {
			return preflightAction(ctx, action, cfg)
		}
	}
	if cfg.TmpdirRequireFreeGB < 0 {
		return fmt.Errorf("executor: --jobs-tmpdir-require-free-gb must not be negative")
	}
	if cfg.FreeSpace == nil {
		cfg.FreeSpace = FilesystemAvailableBytes
	}
	if cfg.AcquireMutationLock == nil {
		cfg.AcquireMutationLock = func(ctx context.Context, vdbDir string) (func() error, error) {
			lock, err := oplock.AcquireVDBContext(ctx, vdbDir)
			if err != nil {
				return nil, err
			}
			return lock.Release, nil
		}
	}
	// Source preflight can invoke pkg_pretend. Acquire the existing
	// checkpoint before any such hook and keep ownership through final
	// bookkeeping. A new plan still creates no progress until preflight passes.
	var checkpoint resumeCheckpoint
	if cfg.Resume && cfg.ResumePath != "" {
		checkpoint, err = reserveResumeCheckpoint(cfg.ResumePath, true)
		if err != nil {
			return err
		}
		defer func() { returnErr = errors.Join(returnErr, checkpoint.release()) }()
		if err := checkResumeSnapshot(cfg.ResumePath, cfg.ResumeSHA256); err != nil {
			return err
		}
	}
	// Preflight every action before the first build or merge, retaining the
	// action-specific frozen policy/query results for its eventual worker.
	actionConfigs := make([]rebuild.RebuildConfig, len(result.Install))
	for index, action := range result.Install {
		actionCfg := actionRebuildConfig(cfg.Rebuild, action)
		actionCfg.StageForInstall = !actionCfg.BuildOnly && !actionCfg.BuildPackage && cfg.Jobs > 1 && len(result.Install) > 1 && len(result.Uninstall) == 0 && action.Action == "install" && action.MergeType != "binary"
		if cfg.OnPreflightStart != nil {
			cfg.OnPreflightStart(index+1, len(result.Install), action)
		}
		if err := cfg.Preflight(action, &actionCfg); err != nil {
			return fmt.Errorf("executor: %w", PreflightFailure{Action: action, Err: err})
		}
		actionConfigs[index] = actionCfg
	}
	if filepath.Clean(root) == string(filepath.Separator) && !cfg.Rebuild.BuildOnly && cfg.ValidateLocked == nil {
		return fmt.Errorf("executor: live canary requires locked state validation")
	}
	if filepath.Clean(root) == string(filepath.Separator) && !cfg.Rebuild.BuildOnly {
		commitLock := &sync.Mutex{}
		var preparationLock sync.Mutex
		preparationComplete := false
		for index := range actionConfigs {
			actionCfg := &actionConfigs[index]
			actionCfg.VDBLockHeld = true
			actionCfg.CommitLock = commitLock
			actionCfg.BeginMutation = func(mutationCtx context.Context) (func() error, error) {
				release, lockErr := cfg.AcquireMutationLock(mutationCtx, cfg.Rebuild.VdbDir)
				if lockErr != nil {
					return nil, fmt.Errorf("acquire operation VDB lock: %w", lockErr)
				}
				if release == nil {
					return nil, fmt.Errorf("acquire operation VDB lock returned a nil release function")
				}
				fail := func(err error) (func() error, error) {
					if releaseErr := release(); releaseErr != nil {
						return nil, errors.Join(err, releaseErr)
					}
					return nil, err
				}
				if validateErr := cfg.ValidateLocked(); validateErr != nil {
					return fail(fmt.Errorf("locked state validation: %w", validateErr))
				}
				preparationLock.Lock()
				defer preparationLock.Unlock()
				if !preparationComplete && cfg.PrepareMutation != nil {
					if prepareErr := cfg.PrepareMutation(mutationCtx); prepareErr != nil {
						return fail(fmt.Errorf("prepare mutation: %w", prepareErr))
					}
					// A large recovery set can take minutes. The VDB lock
					// cannot prevent changes to configuration or sources.
					if err := cfg.ValidateLocked(); err != nil {
						return fail(fmt.Errorf("locked state validation after preparation: %w", err))
					}
				}
				preparationComplete = true
				return release, nil
			}
			actionCfg.OnTransactionCommit = func(error) error {
				if cfg.RecordLockedMutation != nil {
					return cfg.RecordLockedMutation()
				}
				return nil
			}
		}
	}
	if cfg.ResumePath != "" {
		if cfg.Resume {
			// An older client may have written progress without the lease.
			if err := checkResumeSnapshot(cfg.ResumePath, cfg.ResumeSHA256); err != nil {
				return err
			}
		} else {
			checkpoint, err = reserveProgress(cfg.ResumePath, false, cfg.ResumeOptions != nil && cfg.ResumeOptions.PythonRepair != "")
			if err != nil {
				return err
			}
			defer func() { returnErr = errors.Join(returnErr, checkpoint.release()) }()
		}
		if checkpoint.path != cfg.ResumePath && cfg.OnResumePath != nil {
			cfg.OnResumePath(checkpoint.path)
		}
		cfg.ResumePath = checkpoint.path
		if err := resolve.SaveResumeWithOptions(cfg.ResumePath, result, cfg.WorldSelections, cfg.ResumeOptions); err != nil {
			if checkpoint.private {
				if info, statErr := os.Stat(checkpoint.path); statErr == nil && info.Size() == 0 {
					_ = os.Remove(checkpoint.path)
				}
			}
			return fmt.Errorf("executor: initialize resume state: %w", err)
		}
		if checkpoint.private || cfg.FinishTransaction != nil {
			defer func() {
				if returnErr == nil {
					returnErr = resolve.RemoveCompletedResume(cfg.ResumePath)
				} else if checkpoint.private {
					returnErr = fmt.Errorf("%w (saved progress: %s)", returnErr, cfg.ResumePath)
				}
			}()
		}
	}
	for index, action := range result.Install {
		if len(result.Uninstall) == 0 {
			break
		}
		removals.wrapMutation(action, &actionConfigs[index], cfg, len(result.Install))
	}
	if len(result.Install) == 0 {
		return nil
	}
	if cfg.Jobs < 1 {
		cfg.Jobs = 1
	}
	if err := executeConcurrent(ctx, result.Install, actionConfigs, cfg); err != nil {
		return err
	}
	if len(removals.completed) != len(removals.actions) {
		return fmt.Errorf("executor: package runner did not execute planned blocker removals")
	}
	if cfg.FinishTransaction != nil {
		return cfg.FinishTransaction()
	}
	return nil
}

// FilesystemAvailableBytes probes the closest existing ancestor without creating paths.
func FilesystemAvailableBytes(path string) (uint64, error) {
	path = filepath.Clean(path)
	for {
		var stat syscall.Statfs_t
		if err := syscall.Statfs(path, &stat); err == nil {
			return uint64(stat.Bavail) * uint64(stat.Bsize), nil
		} else if !errors.Is(err, syscall.ENOENT) {
			return 0, err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, fmt.Errorf("no existing ancestor for temporary work directory %s", path)
		}
		path = parent
	}
}

func tmpdirRequiredBytes(gib, running int) uint64 {
	if gib <= 0 {
		return 0
	}
	// Match Portage Scheduler._can_add_job: one GiB per running job
	// plus the configured reserve for the job being considered.
	total := uint64(gib) + uint64(running)
	if total > math.MaxUint64>>30 {
		return math.MaxUint64
	}
	return total << 30
}

// BuildSpaceThresholds reports the serial safety floor and the reserve for
// admitting a second job. Even a disabled reserve requires a non-full disk.
func BuildSpaceThresholds(gib int) (serial, second uint64) {
	return min(tmpdirRequiredBytes(gib, 0), uint64(1<<30)), tmpdirRequiredBytes(gib, 1)
}

// admitTmpdirJob scales the reserve for parallel jobs. A serial job
// may start below the full configured reserve for forward progress, but not
// below a bounded safety floor. Setting the reserve to zero explicitly disables
// the floor.
func admitTmpdirJob(cfg Config, running int) (bool, error) {
	path := cfg.Rebuild.WorkDirBase
	if path == "" {
		path = "/var/tmp/arise"
	}
	available, err := cfg.FreeSpace(path)
	if err != nil {
		return false, fmt.Errorf("executor: inspect temporary work filesystem for %s: %w", path, err)
	}
	if available == 0 {
		return false, fmt.Errorf("executor: temporary work filesystem for %s has no free space (%s available). Free space or point --work-dir at a larger filesystem before retrying", path, humansize.Bytes(available))
	}
	required := tmpdirRequiredBytes(cfg.TmpdirRequireFreeGB, running)
	if running == 0 && required > 0 {
		floor, _ := BuildSpaceThresholds(cfg.TmpdirRequireFreeGB)
		if available < floor {
			return false, fmt.Errorf(
				"executor: temporary work filesystem for %s has %s available; at least %s is required before starting a serial build (%s short). Free space or point --work-dir at a larger filesystem. Check the download cache and installation root separately.",
				path, humansize.Bytes(available), humansize.Bytes(floor), humansize.Bytes(floor-available),
			)
		}
	}
	if running > 0 && required > 0 && available < required {
		if cfg.OnSpaceWait != nil {
			cfg.OnSpaceWait(path, available, required)
		}
		return false, nil
	}
	return true, nil
}

type concurrentResult struct {
	index          int
	err            error
	holdDependents bool
}

func (cfg *Config) postCommitResult(index, totalActions int, action resolve.PkgAction, err error, hold bool) concurrentResult {
	// The transaction has already advanced the checkpoint. Do
	// not publish a failed prerequisite as usable to its clients.
	if hold {
		if cfg.OnActionNotice != nil {
			cfg.OnActionNotice(index+1, totalActions, action, "WARN", "dependent jobs are paused until the committed package's follow-up failure is resolved")
		}
		return concurrentResult{index: index, err: err, holdDependents: true}
	}
	if cfg.OnActionFollowUpError != nil {
		cfg.OnActionFollowUpError(index+1, totalActions, action, &ActionError{Package: actionLabel(action), Err: err})
	} else if cfg.OnActionNotice != nil {
		cfg.OnActionNotice(index+1, totalActions, action, "WARN", "committed package has a post-commit lifecycle failure: "+err.Error())
	}
	return concurrentResult{index: index}
}

func (cfg *Config) bindActionProgress(actionCfg *rebuild.RebuildConfig, number, totalActions int, action resolve.PkgAction) {
	actionCfg.OnStage = func(stage string) {
		if cfg.OnActionStage != nil {
			cfg.OnActionStage(number, totalActions, action, stage)
		}
	}
	actionCfg.OnProgress = func(stage string, current, stageTotal int) {
		if cfg.OnActionProgress != nil {
			cfg.OnActionProgress(number, totalActions, action, stage, current, stageTotal)
		}
	}
	actionCfg.OnNotice = func(class, message string) {
		if cfg.OnActionNotice != nil {
			cfg.OnActionNotice(number, totalActions, action, class, message)
		}
	}
	installReported := false
	if cfg.OnActionCompile != nil && action.MergeType != "binary" {
		bindCompileTimer(actionCfg, func(elapsed time.Duration) {
			cfg.OnActionCompile(number, action.Repository, elapsed)
		})
	}
	phaseStart := actionCfg.OnPhaseStart
	actionCfg.OnPhaseStart = func(phase string) {
		if phaseStart != nil {
			phaseStart(phase)
		}
		if phase == "src_install" && !installReported && cfg.OnActionInstall != nil {
			installReported = true
			cfg.OnActionInstall(number, totalActions, action)
		}
	}
}

// Each worker owns its timer. Keep existing progress callbacks intact, and
// never infer a compile duration from the rest of the package transaction.
func bindCompileTimer(run *rebuild.RebuildConfig, report func(time.Duration)) {
	start, end := run.OnPhaseStart, run.OnPhaseEnd
	var began time.Time
	run.OnPhaseStart = func(phase string) {
		if start != nil {
			start(phase)
		}
		if phase == "src_compile" {
			began = time.Now()
		}
	}
	run.OnPhaseEnd = func(phase string, err error) {
		if phase == "src_compile" && !began.IsZero() {
			if err == nil {
				report(time.Since(began))
			}
			began = time.Time{}
		}
		if end != nil {
			end(phase, err)
		}
	}
}

func (cfg *Config) reportSpaceWaitOnce() {
	if report := cfg.OnSpaceWait; report != nil {
		var once sync.Once
		cfg.OnSpaceWait = func(path string, available, required uint64) {
			once.Do(func() { report(path, available, required) })
		}
	}
}

func executeConcurrent(ctx context.Context, actions []resolve.PkgAction, actionConfigs []rebuild.RebuildConfig, cfg Config) error {
	totalActions := len(actions) + cfg.removalCount
	outerCtx := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cfg.reportSpaceWaitOnce()
	remaining, dependents, err := actionPrerequisites(actions)
	if err != nil {
		return err
	}
	ready := mergehistory.NewAdmissionQueue(cfg.ReadyRank, cfg.Resources)
	for index, count := range remaining {
		if count == 0 {
			ready.Add(index)
		}
	}
	if ready.Len() == 0 {
		return fmt.Errorf("executor: planned prerequisite graph has no ready action")
	}
	results := make(chan concurrentResult, len(actions))
	commitLock := &sync.Mutex{}
	running, completed := 0, 0
	launch := func(index int) {
		// Avoid a binary round trip for a serial dependency chain.
		hasPeer := running > 0 || ready.Len() > 0
		running++
		action := actions[index]
		// Admission is ordered by the ready queue. Report it here rather than
		// after each worker's load wait, which lets goroutine scheduling announce
		// later plan indexes before earlier ones.
		if cfg.OnActionStart != nil {
			cfg.OnActionStart(index+1, totalActions, action)
		}
		go func() {
			if err := rebuild.WaitForLoadContext(ctx, cfg.LoadAverage); err != nil {
				results <- concurrentResult{index: index, err: err}
				return
			}
			actionCfg := actionConfigs[index]
			actionCfg.StageForInstall = actionCfg.StageForInstall && hasPeer
			actionCfg.PostCommitContext = outerCtx
			cfg.bindActionProgress(&actionCfg, index+1, totalActions, action)
			if actionCfg.CommitLock == nil {
				actionCfg.CommitLock = commitLock
			}
			var transactionCommitted atomic.Bool
			var completionLock sync.Mutex
			var completionFailure error
			recordCommit := actionCfg.OnTransactionCommit
			if actionCfg.BuildOnly {
				recordCommit = nil
			}
			complete := func(committedErr error) (returnErr error) {
				completionLock.Lock()
				defer completionLock.Unlock()
				defer func() {
					completionFailure = errors.Join(completionFailure, returnErr)
				}()
				if completionFailure != nil {
					return completionFailure
				}
				if !transactionCommitted.CompareAndSwap(false, true) {
					return fmt.Errorf("duplicate transaction commit notification for %s", actionLabel(action))
				}
				if recordCommit != nil {
					if err := recordCommit(committedErr); err != nil {
						transactionCommitted.Store(false)
						return err
					}
				}
				if cfg.ResumePath != "" {
					if err := resolve.MarkResumeComplete(cfg.ResumePath, action.Atom.String()); err != nil {
						return err
					}
				}
				if cfg.OnActionComplete != nil {
					cfg.OnActionComplete(index+1, totalActions, action)
				}
				return nil
			}
			if cfg.ResumePath != "" && !actionCfg.BuildOnly {
				actionCfg.BeforeJournalCommit = func() error {
					return resolve.BeginResumeCommit(cfg.ResumePath, action.Atom.String())
				}
			}
			actionCfg.OnTransactionCommit = complete
			if actionCfg.BuildOnly {
				actionCfg.OnTransactionCommit = func(error) error {
					completionLock.Lock()
					defer completionLock.Unlock()
					completionFailure = fmt.Errorf("build-only runner attempted a transaction commit")
					return completionFailure
				}
			}
			var peak buildusage.Cost
			if cfg.OnBuildUsage != nil && action.MergeType != "binary" {
				actionCfg.OnUsage = peak.Observe
			}
			err := cfg.Runner(ctx, actionLabel(action), &actionCfg)
			if actionCfg.BuildOnly && err == nil {
				err = complete(nil)
			}
			completionLock.Lock()
			callbackErr := completionFailure
			completionLock.Unlock()
			err = errors.Join(err, callbackErr)
			if err == nil && transactionCommitted.Load() && cfg.OnBuildUsage != nil && peak.MemoryMiB > 0 {
				cfg.OnBuildUsage(action, peak)
			}
			var postCommit *merge.PostCommitError
			if errors.As(err, &postCommit) && transactionCommitted.Load() && callbackErr == nil {
				results <- cfg.postCommitResult(index, totalActions, action, err, len(dependents[index]) > 0)
				return
			}
			if err == nil && !transactionCommitted.Load() {
				err = fmt.Errorf("runner returned without transaction commit notification")
			}
			results <- concurrentResult{index: index, err: err}
		}()
	}
	var failures []error
	// Hard failures cancel the remaining workers. A committed package
	// with a failed hook only blocks jobs that wait for it.
	stop := func(cause error) error {
		cancel()
		failures = append(failures, cause)
		for running > 0 {
			peer := <-results
			if peer.err != nil && !OnlyCanceled(peer.err) {
				failures = append(failures, &ActionError{Package: actionLabel(actions[peer.index]), Err: peer.err})
			}
			running--
		}
		if len(failures) == 1 {
			return failures[0]
		}
		return errors.Join(failures...)
	}
	for completed < len(actions) {
		for ready.Len() > 0 && running < cfg.Jobs {
			admitted, err := admitTmpdirJob(cfg, running)
			if err != nil {
				return stop(err)
			}
			if !admitted {
				break
			}
			index, ok := ready.Take()
			if !ok {
				break
			}
			launch(index)
		}
		if running == 0 {
			if len(failures) > 0 {
				return errors.Join(failures...)
			}
			return fmt.Errorf("executor: planned prerequisite graph stalled after %d of %d actions", completed, len(actions))
		}
		outcome := <-results
		ready.Release(outcome.index)
		running--
		if outcome.err != nil {
			failure := &ActionError{Package: actionLabel(actions[outcome.index]), Err: outcome.err}
			if !outcome.holdDependents {
				return stop(failure)
			}
			failures = append(failures, failure)
			continue
		}
		completed++
		for _, dependent := range dependents[outcome.index] {
			remaining[dependent]--
			if remaining[dependent] == 0 {
				ready.Add(dependent)
			}
		}
	}
	return nil
}

func PreflightAction(action resolve.PkgAction, cfg *rebuild.RebuildConfig) error {
	return preflightAction(context.Background(), action, cfg)
}

func preflightAction(ctx context.Context, action resolve.PkgAction, cfg *rebuild.RebuildConfig) error {
	if action.Atom == nil || action.Atom.Version == nil || action.Atom.Version.Raw == "" {
		return fmt.Errorf("action lacks exact package version")
	}
	if action.Domain != "" && action.Domain != resolve.DomainROOT {
		return fmt.Errorf("unsupported mutation domain %s", action.Domain)
	}
	if action.MergeType != "" && action.MergeType != "source" && action.MergeType != "binary" {
		return fmt.Errorf("unsupported merge type %q", action.MergeType)
	}
	if action.MergeType == "binary" {
		cfg.BinaryPackagePath = action.BinaryPath
		cfg.BinaryMetadataSHA256 = action.BinaryMetadataSHA256
		return rebuild.PreflightBinaryPackageContext(ctx, actionLabel(action), cfg)
	}
	if action.Repository == "" || action.RepositoryPath == "" {
		return fmt.Errorf("action lacks repository identity")
	}
	if cfg == nil || !cfg.PhaseProtocol {
		return fmt.Errorf("versioned phase protocol is required")
	}
	if cfg.PhaseLogDir == "" {
		return fmt.Errorf("durable package log directory is required")
	}
	if cfg.JournalDir == "" {
		return fmt.Errorf("durable journal directory is required")
	}
	return rebuild.PreflightPackageContext(ctx, actionLabel(action), cfg)
}

// PackageNofetch runs just the manual download instructions for a
// fetch-only source action, with the same frozen policy as a build.
func PackageNofetch(ctx context.Context, action resolve.PkgAction, base rebuild.RebuildConfig) error {
	if action.Atom == nil || action.Atom.Version == nil || action.MergeType == "binary" || action.RepositoryPath == "" {
		return fmt.Errorf("pkg_nofetch requires an exact source action")
	}
	cfg := actionRebuildConfig(base, action)
	return rebuild.PackageNofetch(ctx, actionLabel(action), &cfg)
}

func actionRebuildConfig(base rebuild.RebuildConfig, action resolve.PkgAction) rebuild.RebuildConfig {
	base.RepoDir = action.RepositoryPath
	base.Repository = action.Repository
	base.UseFlags = cloneUse(action.UseFlags)
	base.SourceMetadataSHA256 = action.SourceMetadataSHA256
	base.SourceURI = action.SrcURI
	base.SourceEAPI, base.SourceRestrict, base.SourceProperties = action.EAPI, action.Restrict, action.Properties
	base.SelectedSlot = action.Slot
	if action.Subslot != "" {
		base.SelectedSlot += "/" + action.Subslot
	}
	base.SelectedIUSE = action.IUse
	base.BinaryPackagePath = ""
	base.BinaryMetadataSHA256 = action.BinaryMetadataSHA256
	if action.MergeType == "binary" {
		base.BinaryPackagePath = action.BinaryPath
	}
	// Replacement selection is needed for disposable ROOTs as well as the live
	// lane. Build-only archives never replace installed state.
	base.AlsoReplacesSlot = action.AlsoReplacesSlot
	base.AllowLiveReplacement = !base.BuildOnly && action.Action == "reinstall"
	base.AllowLiveUpgrade = !base.BuildOnly && action.Action == "update"
	if base.AllowLiveUpgrade {
		base.AllowLiveReplacement = true
	}
	return base
}

func cloneUse(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for name, enabled := range src {
		dst[name] = enabled
	}
	return dst
}

func actionLabel(action resolve.PkgAction) string {
	if action.Atom == nil {
		return "<nil>"
	}
	label := action.Atom.CP()
	if action.Atom.Version != nil && action.Atom.Version.Raw != "" {
		label += "-" + action.Atom.Version.Raw
	}
	return label
}

func actionPrerequisites(actions []resolve.PkgAction) ([]int, map[int][]int, error) {
	identities := make(map[string]int, len(actions))
	for index, action := range actions {
		identity := resolve.ActionIdentity(action)
		if _, exists := identities[identity]; exists {
			return nil, nil, fmt.Errorf("executor: duplicate planned action identity %q", identity)
		}
		identities[identity] = index
	}
	remaining := make([]int, len(actions))
	dependents := make(map[int][]int)
	for index, action := range actions {
		seenPrerequisites := make(map[string]bool, len(action.Prerequisites))
		for _, prerequisite := range action.Prerequisites {
			if seenPrerequisites[prerequisite] {
				return nil, nil, fmt.Errorf("executor: %s repeats prerequisite %q", actionLabel(action), prerequisite)
			}
			seenPrerequisites[prerequisite] = true
			before, ok := identities[prerequisite]
			if !ok {
				return nil, nil, fmt.Errorf("executor: %s references missing prerequisite %q", actionLabel(action), prerequisite)
			}
			remaining[index]++
			dependents[before] = append(dependents[before], index)
		}
	}
	return remaining, dependents, nil
}

// Validate the complete graph before replacing resume state or running any
// package. An independent ready action does not make a later cycle executable.
func validateActionGraph(actions []resolve.PkgAction) error {
	remaining, dependents, err := actionPrerequisites(actions)
	if err != nil {
		return err
	}
	var ready []int
	for index, count := range remaining {
		if count == 0 {
			ready = append(ready, index)
		}
	}
	visited := 0
	for len(ready) > 0 {
		index := ready[0]
		ready = ready[1:]
		visited++
		for _, after := range dependents[index] {
			remaining[after]--
			if remaining[after] == 0 {
				ready = append(ready, after)
			}
		}
	}
	if visited != len(actions) {
		return fmt.Errorf("executor: planned prerequisite graph contains a cycle")
	}
	return nil
}
