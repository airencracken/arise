package main

import (
	"encoding/json"
	"io"
	"sort"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

type jsonPlan struct {
	NextCheckArgs         []string                    `json:"next_check_args,omitempty"`
	RepairSuggestions     []repairSuggestion          `json:"repair_suggestions,omitempty"`
	DeferredUpdates       *resolve.WorldDeferral      `json:"deferred_updates,omitempty"`
	Schedule              *mergehistory.Schedule      `json:"schedule,omitempty"`
	Schema                int                         `json:"schema"`
	Operation             string                      `json:"operation"`
	Targets               []string                    `json:"targets"`
	Options               planOptions                 `json:"options"`
	Complete              bool                        `json:"complete"`
	Resolution            jsonResolution              `json:"resolution"`
	Actions               []jsonAction                `json:"actions"`
	Uninstall             []jsonAction                `json:"uninstall,omitempty"`
	Conflicts             []string                    `json:"conflicts"`
	Details               []resolve.ConflictDetail    `json:"conflict_details,omitempty"`
	Warnings              []string                    `json:"warnings"`
	WarningDiagnostics    []resolve.WarningDiagnostic `json:"warning_diagnostics,omitempty"`
	Error                 string                      `json:"error,omitempty"`
	PlanSHA256            string                      `json:"plan_sha256,omitempty"`
	StateSHA256           string                      `json:"state_sha256,omitempty"`
	IndependentValidation *jsonIndependentValidation  `json:"independent_validation,omitempty"`
}

type jsonIndependentValidation struct {
	Schema  int                           `json:"schema"`
	Fixture planvalidate.Fixture          `json:"fixture"`
	Plan    planvalidate.Plan             `json:"plan"`
	Result  planvalidate.ValidationResult `json:"result"`
}

type jsonResolution struct {
	Verified              bool                        `json:"verified"`
	Verification          string                      `json:"verification"`
	DurationNS            int64                       `json:"duration_ns"`
	BacktrackUsed         int                         `json:"backtrack_used"`
	BacktrackLimit        int                         `json:"backtrack_limit"`
	Decisions             []resolve.BacktrackDecision `json:"decisions"`
	Branches              []resolve.BranchEvaluation  `json:"branches"`
	CandidateDecisions    resolve.DecisionLedger      `json:"candidate_decisions"`
	IndexNS               int64                       `json:"index_ns"`
	StateNS               int64                       `json:"state_ns"`
	GraphNS               int64                       `json:"graph_ns"`
	SolverNS              int64                       `json:"solver_ns"`
	StateFingerprintNS    int64                       `json:"state_fingerprint_ns"`
	SearchNS              int64                       `json:"search_ns"`
	DirectUpdateRefreshNS int64                       `json:"direct_update_refresh_ns"`
	CompleteGraphNS       int64                       `json:"complete_graph_ns"`
	VerificationNS        int64                       `json:"verification_ns"`
	SortNS                int64                       `json:"sort_ns"`
	Incomplete            *resolve.IncompleteCause    `json:"incomplete,omitempty"`
	CompleteGraphPasses   uint64                      `json:"complete_graph_passes"`
	CandidateEvaluations  uint64                      `json:"candidate_evaluations"`
	ReplayBranches        uint64                      `json:"replay_branches"`
	VerifierPasses        uint64                      `json:"verifier_passes"`
	VerifierRepairs       uint64                      `json:"verifier_repairs"`
	UndoLogOperations     uint64                      `json:"undo_log_operations"`
	CancellationChecks    uint64                      `json:"cancellation_checks"`
	Allocations           uint64                      `json:"allocations"`
	AllocatedBytes        uint64                      `json:"allocated_bytes"`
	CandidateCacheHits    uint64                      `json:"candidate_cache_hits"`
	CandidateCacheMisses  uint64                      `json:"candidate_cache_misses"`
}

type jsonAction struct {
	ID                   string   `json:"action_id,omitempty"`
	PhaseEnvRepair       bool     `json:"phase_env_repair,omitempty"`
	Action               string   `json:"action"`
	CPV                  string   `json:"cpv"`
	Slot                 string   `json:"slot,omitempty"`
	Subslot              string   `json:"subslot,omitempty"`
	Repository           string   `json:"repository,omitempty"`
	MergeType            string   `json:"merge_type,omitempty"`
	BinaryPath           string   `json:"binary_path,omitempty"`
	BinaryMetadataSHA256 string   `json:"binary_metadata_sha256,omitempty"`
	Reason               string   `json:"reason,omitempty"`
	Domain               string   `json:"domain"`
	UseEnabled           []string `json:"use_enabled,omitempty"`
	UseDisabled          []string `json:"use_disabled,omitempty"`
	Prerequisites        []string `json:"prerequisites,omitempty"`
	AlsoReplacesSlot     string   `json:"also_replaces_slot,omitempty"`
	BeforeBuildRemovals  []string `json:"before_build_removals,omitempty"`
	RemovalBefore        []string `json:"removal_before,omitempty"`
	Restrict             string   `json:"restrict,omitempty"`
}

type planTimings struct {
	Suggestions                        []repairSuggestion
	Schedule                           *mergehistory.Schedule
	Total, Index, State, Graph, Solver time.Duration
	StateFingerprint                   time.Duration
	StateSHA256                        string
	Operation                          string
	Validation                         *independentPlanAudit
	ValidationResult                   *planvalidate.ValidationResult
}

func writePlanJSON(w io.Writer, targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult, resolveErr error, timings planTimings) error {
	if result == nil {
		result = &resolve.ResolveResult{}
	}
	operation := "install"
	if cfg.Update {
		operation = "update"
	}
	if timings.Operation != "" {
		operation = timings.Operation
	}
	document := jsonPlan{RepairSuggestions: timings.Suggestions, Schedule: timings.Schedule,
		Schema: 1, Operation: operation, Targets: append([]string{}, targets...),
		Options: optionsForPlan(cfg),
		Complete: resolveErr == nil && result.Verified && len(result.Conflicts) == 0 &&
			(timings.ValidationResult == nil || timings.ValidationResult.Valid),
		Resolution: jsonResolution{
			Verified: result.Verified, Verification: result.Verification,
			DurationNS: timings.Total.Nanoseconds(), BacktrackUsed: result.BacktrackLevel, BacktrackLimit: cfg.Backtrack,
			Decisions:          append([]resolve.BacktrackDecision(nil), result.DecisionHistory...),
			Branches:           append([]resolve.BranchEvaluation(nil), result.BranchEvaluations...),
			CandidateDecisions: result.DecisionLedger,
			IndexNS:            timings.Index.Nanoseconds(), StateNS: timings.State.Nanoseconds(), GraphNS: timings.Graph.Nanoseconds(), SolverNS: timings.Solver.Nanoseconds(),
			StateFingerprintNS: timings.StateFingerprint.Nanoseconds(),
			SearchNS:           result.Metrics.Search.Nanoseconds(), CompleteGraphNS: result.Metrics.CompleteGraph.Nanoseconds(),
			DirectUpdateRefreshNS: result.Metrics.DirectUpdateRefresh.Nanoseconds(),
			VerificationNS:        result.Metrics.Verification.Nanoseconds(), SortNS: result.Metrics.Sort.Nanoseconds(),
			Incomplete:           result.Incomplete,
			CompleteGraphPasses:  result.Metrics.CompleteGraphPasses,
			CandidateEvaluations: result.Metrics.CandidateEvaluations,
			ReplayBranches:       result.Metrics.ReplayBranches,
			VerifierPasses:       result.Metrics.VerifierPasses,
			VerifierRepairs:      result.Metrics.VerifierRepairs,
			UndoLogOperations:    result.Metrics.UndoLogOperations,
			CancellationChecks:   result.Metrics.CancellationChecks,
			Allocations:          result.Metrics.Allocations,
			AllocatedBytes:       result.Metrics.AllocatedBytes,
			CandidateCacheHits:   result.Metrics.CandidateCacheHits,
			CandidateCacheMisses: result.Metrics.CandidateCacheMisses,
		},
		Actions: previewActions(result.Install), Uninstall: jsonActions(result.Uninstall),
		DeferredUpdates: result.DeferredUpdates,
		Conflicts:       append([]string(nil), result.Conflicts...), Details: append([]resolve.ConflictDetail(nil), result.ConflictDetails...),
		Warnings:           append([]string(nil), result.Warnings...),
		WarningDiagnostics: append([]resolve.WarningDiagnostic(nil), result.WarningDiagnostics...),
	}
	if recommendCycleCheck(result, cfg) {
		document.NextCheckArgs = []string{"rescue", "cycles"}
	}
	if warning := existingIssueWarning(timings.ValidationResult); warning != "" {
		document.Warnings = append(document.Warnings, warning)
	}
	document.StateSHA256 = timings.StateSHA256
	if timings.Validation != nil {
		document.IndependentValidation = &jsonIndependentValidation{
			Schema:  planvalidate.SchemaVersion,
			Fixture: timings.Validation.fixture,
			Plan:    timings.Validation.plan,
		}
		if timings.ValidationResult != nil {
			document.IndependentValidation.Result = *timings.ValidationResult
		}
	}
	if document.Complete && timings.StateSHA256 != "" {
		document.PlanSHA256 = canonicalPlanSHA256(targets, cfg, result, timings.StateSHA256)
	}
	if document.Actions == nil {
		document.Actions = []jsonAction{}
	}
	if document.Resolution.Decisions == nil {
		document.Resolution.Decisions = []resolve.BacktrackDecision{}
	}
	if document.Resolution.Branches == nil {
		document.Resolution.Branches = []resolve.BranchEvaluation{}
	}
	if document.Conflicts == nil {
		document.Conflicts = []string{}
	}
	if document.Warnings == nil {
		document.Warnings = []string{}
	}
	if resolveErr != nil {
		document.Error = resolveErr.Error()
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(document)
}

func jsonActions(actions []resolve.PkgAction) []jsonAction {
	return encodeActions(actions, false)
}

// Diagnostic fields are excluded from the canonical authorization document.
func previewActions(actions []resolve.PkgAction) []jsonAction {
	return encodeActions(actions, true)
}

func encodeActions(actions []resolve.PkgAction, diagnostics bool) []jsonAction {
	result := make([]jsonAction, 0, len(actions))
	for _, action := range actions {
		if action.Atom == nil {
			continue
		}
		cpv := action.Atom.CP()
		if action.Atom.Version != nil {
			cpv += "-" + action.Atom.Version.Raw
		}
		domain := action.Domain
		if domain == "" {
			domain = resolve.DomainROOT
		}
		item := jsonAction{Action: action.Action, CPV: cpv, Slot: action.Slot, Subslot: action.Subslot, Repository: action.Repository, MergeType: action.MergeType, BinaryPath: action.BinaryPath, BinaryMetadataSHA256: action.BinaryMetadataSHA256, Reason: displayedActionReason(action), Domain: string(domain), Prerequisites: append([]string(nil), action.Prerequisites...), Restrict: action.Restrict}
		item.AlsoReplacesSlot = action.AlsoReplacesSlot
		if diagnostics {
			item.ID = resolve.ActionIdentity(action)
			item.PhaseEnvRepair = hasIncompatibleBuildMarker(action)
		}
		item.BeforeBuildRemovals = append([]string(nil), action.BeforeBuildRemovals...)
		item.RemovalBefore = append([]string(nil), action.RemovalBefore...)
		for flag, enabled := range action.UseFlags {
			if enabled {
				item.UseEnabled = append(item.UseEnabled, flag)
			} else {
				item.UseDisabled = append(item.UseDisabled, flag)
			}
		}
		sort.Strings(item.UseEnabled)
		sort.Strings(item.UseDisabled)
		sort.Strings(item.Prerequisites)
		sort.Strings(item.BeforeBuildRemovals)
		sort.Strings(item.RemovalBefore)
		result = append(result, item)
	}
	return result
}
