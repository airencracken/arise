package mergehistory

import (
	"fmt"
	"math"
	"time"
)

type Task struct {
	ID            string
	Prerequisites []string
	Expected      time.Duration
	Known         bool
}

type Forecast struct {
	Work         time.Duration
	CriticalPath time.Duration
	Elapsed      time.Duration
	Known        int
	Total        int
	Overdue      int
}

// ForecastPlan simulates the dependency-ready queue with a bounded worker pool.
// Unknown tasks contribute no invented duration; callers must label coverage as
// partial. Active tasks retain their slots and use nonnegative remaining work.
func ForecastPlan(tasks []Task, jobs int, active map[string]time.Duration, completed map[string]bool) (Forecast, error) {
	return ForecastWithRank(tasks, jobs, active, completed, nil)
}

func prepareForecast(tasks []Task, active map[string]time.Duration, completed map[string]bool) (*forecastGraph, error) {
	indexes := make(map[string]int, len(tasks))
	for i, task := range tasks {
		if task.ID == "" {
			return nil, fmt.Errorf("estimate: empty task identity")
		}
		if _, exists := indexes[task.ID]; exists {
			return nil, fmt.Errorf("estimate: duplicate task %s", task.ID)
		}
		if task.Expected < 0 {
			return nil, fmt.Errorf("estimate: negative duration for %s", task.ID)
		}
		indexes[task.ID] = i
	}
	remaining := make([]int, len(tasks))
	dependents := make([][]int, len(tasks))
	durations := make([]time.Duration, len(tasks))
	result := Forecast{}
	for i, task := range tasks {
		if !completed[task.ID] {
			result.Total++
			if task.Known {
				result.Known++
				durations[i] = task.Expected
				if elapsed, running := active[task.ID]; running {
					if elapsed < 0 {
						return nil, fmt.Errorf("estimate: negative elapsed time")
					}
					if elapsed >= task.Expected {
						result.Overdue++
						durations[i] = 0
					} else {
						durations[i] -= elapsed
					}
				}
			}
			result.Work = addDuration(result.Work, durations[i])
		}
		seen := make(map[string]bool)
		for _, id := range task.Prerequisites {
			before, ok := indexes[id]
			if !ok || seen[id] {
				return nil, fmt.Errorf("estimate: invalid prerequisite %s", id)
			}
			seen[id] = true
			remaining[i]++
			dependents[before] = append(dependents[before], i)
		}
	}
	// Topological traversal validates the whole graph, including completed tasks.
	var ready []int
	for i, count := range remaining {
		if count == 0 {
			ready = append(ready, i)
		}
	}
	order := make([]int, 0, len(tasks))
	critical := make([]time.Duration, len(tasks))
	for len(ready) > 0 {
		i := ready[0]
		ready = ready[1:]
		order = append(order, i)
		critical[i] = addDuration(critical[i], durations[i])
		result.CriticalPath = max(result.CriticalPath, critical[i])
		for _, after := range dependents[i] {
			critical[after] = max(critical[after], critical[i])
			remaining[after]--
			if remaining[after] == 0 {
				ready = append(ready, after)
			}
		}
	}
	if len(order) != len(tasks) {
		return nil, fmt.Errorf("estimate: cyclic task graph")
	}
	g := &forecastGraph{Forecast: result, remaining: remaining, dependents: dependents, duration: durations, tail: make([]time.Duration, len(tasks)), active: make([]bool, len(tasks)), done: make([]bool, len(tasks))}
	// The topological pass leaves all counters at zero. Rebuild only
	// outstanding edges, and score each task by its longest remaining chain.
	for j := len(order) - 1; j >= 0; j-- {
		i := order[j]
		g.done[i] = completed[tasks[i].ID]
		_, g.active[i] = active[tasks[i].ID]
		for _, child := range dependents[i] {
			g.tail[i] = max(g.tail[i], g.tail[child])
			if !g.done[i] {
				remaining[child]++
			}
		}
		g.tail[i] = addDuration(g.tail[i], durations[i])
	}
	return g, nil
}

func addDuration(left, right time.Duration) time.Duration {
	if right > time.Duration(math.MaxInt64)-left {
		return time.Duration(math.MaxInt64)
	}
	return left + right
}
