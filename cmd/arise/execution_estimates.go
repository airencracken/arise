package main

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/resolve"
)

func estimateTasks(actions []resolve.PkgAction, estimates mergeEstimates) []mergehistory.Task {
	tasks := make([]mergehistory.Task, 0, len(actions))
	for _, action := range actions {
		expected, known := estimates.forAction(action)
		tasks = append(tasks, mergehistory.Task{ID: resolve.ActionIdentity(action), Prerequisites: append([]string(nil), action.Prerequisites...), Expected: expected, Known: known})
	}
	return tasks
}

func writePlanEstimates(writer io.Writer, actions []resolve.PkgAction, jobs int, estimates mergeEstimates) {
	forecast, err := mergehistory.ForecastWithResources(estimateTasks(actions, estimates), jobs, nil, nil, estimates.rank, estimates.resources)
	if err != nil {
		fmt.Fprintf(writer, "Time estimate unavailable: %v\n", err)
		return
	}
	if estimates.err != nil {
		fmt.Fprintf(writer, "Time estimate unavailable: %v\n", estimates.err)
		return
	}
	if forecast.Known == 0 {
		fmt.Fprintln(writer, "Time estimate unavailable: no matching history.")
		return
	}
	label := "Historical estimate"
	if forecast.Known < forecast.Total {
		label = "Partial historical estimate"
	}
	fmt.Fprintf(writer, "%s: ~%s elapsed at %d job(s); %s package work\n", label, formatEstimate(forecast.Elapsed), max(jobs, 1), formatEstimate(forecast.Work))
	fmt.Fprintf(writer, "  History: %d/%d packages; dependency chain %s. Load and temporary-space limits may reduce concurrency.\n", forecast.Known, forecast.Total, formatEstimate(forecast.CriticalPath))
	fmt.Fprintln(writer, "  Based on past merges; build settings and removal time are not recorded in this estimate.")
}

type executionEstimate struct {
	mu          sync.Mutex
	tasks       []mergehistory.Task
	rank        []int
	resources   *buildusage.Plan
	jobs, total int
	started     time.Time
	active      map[string]time.Time
	completed   map[string]bool
}

func newExecutionEstimate(actions []resolve.PkgAction, total, jobs int, estimates mergeEstimates, now time.Time) *executionEstimate {
	return &executionEstimate{resources: estimates.resources, rank: estimates.rank, tasks: estimateTasks(actions, estimates), jobs: jobs, total: total, started: now, active: make(map[string]time.Time), completed: make(map[string]bool)}
}

func (estimate *executionEstimate) start(action resolve.PkgAction, now time.Time) {
	if estimate == nil {
		return
	}
	estimate.mu.Lock()
	defer estimate.mu.Unlock()
	estimate.active[resolve.ActionIdentity(action)] = now
}

func (estimate *executionEstimate) complete(action resolve.PkgAction) {
	if estimate == nil {
		return
	}
	estimate.mu.Lock()
	defer estimate.mu.Unlock()
	id := resolve.ActionIdentity(action)
	delete(estimate.active, id)
	estimate.completed[id] = true
}

func (estimate *executionEstimate) status(now time.Time) string {
	estimate.mu.Lock()
	defer estimate.mu.Unlock()
	active := make(map[string]time.Duration, len(estimate.active))
	for id, started := range estimate.active {
		active[id] = max(now.Sub(started), 0)
	}
	forecast, err := mergehistory.ForecastWithResources(estimate.tasks, estimate.jobs, active, estimate.completed, estimate.rank, estimate.resources)
	parts := []string{fmt.Sprintf("Jobs: %d/%d complete", len(estimate.completed), estimate.total), fmt.Sprintf("%d running", len(estimate.active)), "elapsed " + formatEstimate(now.Sub(estimate.started))}
	switch {
	case err != nil || forecast.Known == 0 && forecast.Total > 0:
		parts = append(parts, "ETA unavailable")
	case forecast.Overdue > 0:
		parts = append(parts, fmt.Sprintf("ETA unknown (%d over estimate)", forecast.Overdue))
	case forecast.Total == 0:
		parts = append(parts, "finishing")
	default:
		eta := "~" + formatEstimate(forecast.Elapsed) + " left"
		if forecast.Known < forecast.Total {
			eta += " (partial)"
		}
		parts = append(parts, eta, "finish ~"+now.Add(forecast.Elapsed).Format("15:04"))
	}
	if forecast.Total > 0 {
		parts = append(parts, fmt.Sprintf("history %d/%d", forecast.Known, forecast.Total))
	}
	return strings.Join(parts, " | ")
}

// Only interactive terminals receive periodic updates. Redirected logs get
// status on real start/complete events and never carriage-return animations.
func watchExecutionEstimate(progress *terminalProgress, estimate *executionEstimate) func() {
	if estimate == nil || progress == nil || !progress.terminal {
		return func() {}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				progress.setStatus(estimate.status(time.Now()))
			case <-stop:
				return
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stop) }); <-done }
}

func planSchedule(result *resolve.ResolveResult, cfg resolve.ResolveConfig, estimates mergeEstimates) *mergehistory.Schedule {
	if !cfg.SmartJobs || cfg.FetchOnly || result == nil || !result.Verified || len(result.Conflicts) > 0 {
		return nil
	}
	fallback := &mergehistory.Schedule{Mode: "plan", Total: len(result.Install)}
	if cfg.Jobs > 1 && len(result.Install) > 1 && len(result.Uninstall) == 0 {
		fallback.Resources = planResources(result.Install, cfg)
	}
	switch {
	case len(result.Uninstall) > 0:
		fallback.Reason = "blocker removals require the original queue"
	case estimates.err != nil:
		fallback.Reason = "merge history unavailable"
	default:
		s, err := mergehistory.ChooseWithResources(estimateTasks(result.Install, estimates), cfg.Jobs, fallback.Resources)
		if err == nil {
			return &s
		}
		fallback.Reason = err.Error()
	}
	return fallback
}

func writeSchedule(w io.Writer, s mergehistory.Schedule) {
	if p := s.Resources; p != nil {
		measured := 0
		for _, c := range p.Costs {
			if c.MemoryMiB > 0 {
				measured++
			}
		}
		fmt.Fprintf(w, "Build budget  %d MiB  |  %d CPUs  |  measured %d/%d packages (estimates only)\n", p.Budget.MemoryMiB, p.Budget.MilliCPU/1000, measured, len(p.Costs))
	}
	if s.Reason != "" {
		fmt.Fprintf(w, "Build queue  plan priority (%s)\n", reportText(s.Reason))
		return
	}
	fmt.Fprintf(w, "Build queue  %s  |  history %d/%d  |  modeled elapsed %s -> %s  |  mean finish %s -> %s\n", s.Mode, s.Known, s.Total, formatEstimate(s.Baseline), formatEstimate(s.Elapsed), formatEstimate(s.BaselineMean), formatEstimate(s.Mean))
	if s.Known < s.Total {
		fmt.Fprintln(w, "  Comparison uses the median for missing timings. Actual build times can differ.")
	}
}
