package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
)

type buildForecast struct {
	Jobs    int      `json:"jobs"`
	Known   int      `json:"known"`
	Total   int      `json:"total"`
	Elapsed *float64 `json:"elapsed_seconds"`
	Work    *float64 `json:"work_seconds"`
	Chain   *float64 `json:"critical_path_seconds"`
}

func forecastBuilds(actions []jsonAction, costs []buildCost, jobs int) buildForecast {
	f := buildForecast{Jobs: max(1, jobs), Total: len(actions)}
	var tasks []mergehistory.Task
	for i, a := range actions {
		t := mergehistory.Task{ID: a.ID, Prerequisites: a.Prerequisites}
		if i < len(costs) && costs[i].timed {
			t.Known, t.Expected = true, costs[i].elapsed
			f.Known++
		}
		tasks = append(tasks, t)
	}
	if f.Known != f.Total {
		return f
	}
	if v, err := mergehistory.ForecastPlan(tasks, f.Jobs, nil, nil); err == nil {
		elapsed, work, chain := v.Elapsed.Seconds(), v.Work.Seconds(), v.CriticalPath.Seconds()
		f.Elapsed, f.Work, f.Chain = &elapsed, &work, &chain
	}
	return f
}

func durationLabel(s *float64) string {
	if s == nil {
		return "unknown"
	}
	return formatEstimate(time.Duration(*s * float64(time.Second)))
}
func (f buildForecast) text() string {
	if f.Elapsed == nil {
		return fmt.Sprintf("History %d/%d · Elapsed time unknown", f.Known, f.Total)
	}
	return fmt.Sprintf("History %d/%d · %s serial · %s chain · ~%s at %s", f.Known, f.Total, durationLabel(f.Work), durationLabel(f.Chain), durationLabel(f.Elapsed), reportCount(f.Jobs, "job"))
}

type draftSide struct {
	Name     string          `json:"name"`
	Requests []draftRequest  `json:"requests"`
	Builds   []jsonAction    `json:"builds"`
	Only     []decisionBuild `json:"unique_builds"`
	Download *int64          `json:"download_bytes"`
	Forecast buildForecast   `json:"forecast"`
	Removals []jsonAction    `json:"removals"`
	Later    []string        `json:"deferred_removal_requests,omitempty"`
	Warnings []string        `json:"warnings,omitempty"`
}

type draftComparison struct {
	Left  draftSide `json:"left"`
	Right draftSide `json:"right"`
}

func draftResult(name string, set pendingSet, r, other pendingReview) draftSide {
	d := draftSide{Name: name, Requests: set.document().Requests, Builds: r.plan.Actions, Only: uniqueBuilds(r, other), Forecast: forecastBuilds(r.plan.Actions, r.cost.costs, *jobsVal), Removals: r.plan.Uninstall, Later: r.later, Warnings: r.warnings}
	if r.cost.Sized == len(d.Builds) {
		d.Download = &r.cost.DownloadBytes
	}
	return d
}

func compareDrafts(ctx context.Context, left, right string, current pendingSet) (draftComparison, error) {
	var result draftComparison
	before, err := comparisonState()
	if err != nil {
		return result, err
	}
	var reviews [2]pendingReview
	sets := [2]pendingSet{current, nil}
	for i, name := range []string{left, right} {
		if i == 1 || name != "" {
			sets[i], err = loadDraft(name)
			if err != nil {
				return result, err
			}
		}
		if err := reviews[i].preview(ctx, sets[i]); err != nil {
			return result, fmt.Errorf("preview %q: %w", name, err)
		}
	}
	after, err := comparisonState()
	if err != nil {
		return result, err
	}
	if !before.matches(after) {
		return result, fmt.Errorf("system, index, or history changed during comparison. Refresh and compare again")
	}
	if left == "" {
		left = "Pending changes"
	}
	result.Left = draftResult(left, sets[0], reviews[0], reviews[1])
	result.Right = draftResult(right, sets[1], reviews[1], reviews[0])
	return result, ctx.Err()
}

func (d draftSide) downloadLabel() string {
	if d.Download == nil {
		return "unknown"
	}
	return formatSize(*d.Download)
}

func (c draftComparison) table() string {
	l, r := c.Left, c.Right
	var b strings.Builder
	row := func(name string, a, bv any) { fmt.Fprintf(&b, "%-16s %-18v %v\n", name, a, bv) }
	row("Draft", l.Name, r.Name)
	row("Builds", len(l.Builds), len(r.Builds))
	row("Only here", len(l.Only), len(r.Only))
	row("Download", l.downloadLabel(), r.downloadLabel())
	row("Serial", durationLabel(l.Forecast.Work), durationLabel(r.Forecast.Work))
	row("Critical path", durationLabel(l.Forecast.Chain), durationLabel(r.Forecast.Chain))
	row("At "+reportCount(l.Forecast.Jobs, "job"), durationLabel(l.Forecast.Elapsed), durationLabel(r.Forecast.Elapsed))
	row("Removals", len(l.Removals), len(r.Removals))
	row("Review later", len(l.Later), len(r.Later))
	row("Warnings", len(l.Warnings), len(r.Warnings))
	return b.String() + "Build estimates exclude removal time. Only here includes different USE settings."
}
func (d draftSide) text() string {
	lines := []string{d.Name, d.Forecast.text()}
	for _, req := range d.Requests {
		op := "Request "
		if req.Remove {
			op = "Request removal "
		}
		lines = append(lines, op+req.Target)
		lines = append(lines, req.Use...)
	}
	for _, a := range d.Removals {
		lines = append(lines, "Remove "+a.CPV)
	}
	for _, id := range d.Later {
		lines = append(lines, "Unverified removal for later review "+id)
	}
	for _, w := range d.Warnings {
		lines = append(lines, "Warning "+w)
	}
	for _, b := range d.Only {
		a := b.Action
		lines = append(lines, "Only here  "+a.CPV+":"+a.Slot+"::"+a.Repository+" "+a.Domain+" "+a.Reason)
		if len(a.UseEnabled) > 0 {
			lines = append(lines, "  USE "+strings.Join(a.UseEnabled, " "))
		}
	}
	for i, a := range d.Builds {
		lines = append(lines, fmt.Sprintf("%d. %s  %s", i+1, a.CPV, a.Reason))
	}
	for i, s := range lines {
		lines[i] = reportText(s)
	}
	return strings.Join(lines, "\n")
}

type draftState struct {
	system  string
	index   os.FileInfo
	history os.FileInfo
}

func comparisonState() (draftState, error) {
	var state draftState
	digest, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
	if err != nil {
		return state, err
	}
	state.system = digest
	state.index, err = os.Stat(*dbPath)
	if err != nil && !os.IsNotExist(err) {
		return state, err
	}
	state.history, _ = os.Stat(*emergeLog)
	return state, nil
}

func sameDraftInput(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

func (s draftState) matches(other draftState) bool {
	return s.system == other.system && sameDraftInput(s.index, other.index) && sameDraftInput(s.history, other.history)
}
