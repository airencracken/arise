package mergehistory

import (
	"container/heap"
	"fmt"
	"sort"
	"time"
)

// Schedule ranks ready actions only. A smaller rank wins. The plan and its
// prerequisite identities stay in their original order.
type Schedule struct {
	Mode         string        `json:"mode"`
	Known        int           `json:"known"`
	Total        int           `json:"total"`
	Baseline     time.Duration `json:"plan_elapsed_ns"`
	Elapsed      time.Duration `json:"elapsed_ns"`
	BaselineMean time.Duration `json:"plan_mean_finish_ns"`
	Mean         time.Duration `json:"mean_finish_ns"`
	Rank         []int         `json:"-"`
	Reason       string        `json:"reason,omitempty"`
}

// ChooseSchedule tests two alternatives against the same bounded worker
// pool. Minimize elapsed time, then mean completion time. Model unmeasured
// packages at the median only for this comparison, never for the live ETA.
func ChooseSchedule(tasks []Task, jobs int) (Schedule, error) {
	var samples []time.Duration
	model := append([]Task(nil), tasks...)
	for _, t := range tasks {
		if t.Known && t.Expected > 0 {
			samples = append(samples, t.Expected)
		}
	}
	s := Schedule{Mode: "plan", Known: len(samples), Total: len(tasks)}
	if jobs < 2 || len(tasks) < 2 || jobs >= len(tasks) {
		s.Reason = "no competition for parallel job slots"
		return s, nil
	}
	if len(samples) == 0 {
		s.Reason = "no matching build history"
		return s, nil
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	mid := len(samples) / 2
	median := samples[mid]
	if len(samples)%2 == 0 {
		median = samples[mid-1] + (median-samples[mid-1])/2
	}
	for i, t := range model {
		if !t.Known || t.Expected == 0 {
			model[i].Known, model[i].Expected = true, median
		}
	}
	g, err := prepareForecast(model, nil, nil)
	if err != nil {
		return s, err
	}
	s.Elapsed, s.Mean = g.simulate(jobs, nil)
	s.Baseline, s.BaselineMean = s.Elapsed, s.Mean
	for _, mode := range []string{"critical-path", "shortest-first"} {
		order := make([]int, len(tasks))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool {
			a, b := order[i], order[j]
			if mode == "critical-path" && g.tail[a] != g.tail[b] {
				return g.tail[a] > g.tail[b]
			}
			return g.duration[a] < g.duration[b]
		})
		rank := make([]int, len(tasks))
		for pos, i := range order {
			rank[i] = pos
		}
		elapsed, mean := g.simulate(jobs, rank)
		if elapsed < s.Elapsed || elapsed == s.Elapsed && mean < s.Mean {
			s.Elapsed, s.Mean, s.Mode, s.Rank = elapsed, mean, mode, rank
		}
	}
	return s, nil
}

type forecastGraph struct {
	Forecast
	duration, tail []time.Duration
	remaining      []int
	dependents     [][]int
	active, done   []bool
}

type item struct {
	index int
	key   time.Duration
}
type queue []item

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	return q[i].key < q[j].key || q[i].key == q[j].key && q[i].index < q[j].index
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)   { *q = append(*q, x.(item)) }
func (q *queue) Pop() any     { n := len(*q) - 1; x := (*q)[n]; *q = (*q)[:n]; return x }

// ReadyQueue is shared by the forecast and executor. The heap contains
// only tasks whose prerequisites have already completed.
type ReadyQueue struct {
	items queue
	rank  []int
}

func NewReadyQueue(rank []int) *ReadyQueue { return &ReadyQueue{rank: rank} }
func (q *ReadyQueue) Len() int             { return len(q.items) }
func (q *ReadyQueue) Add(i int) {
	key := i
	if len(q.rank) > 0 {
		key = q.rank[i]
	}
	heap.Push(&q.items, item{i, time.Duration(key)})
}
func (q *ReadyQueue) Next() int { return heap.Pop(&q.items).(item).index }

func (g *forecastGraph) simulate(jobs int, rank []int) (time.Duration, time.Duration) {
	ready := NewReadyQueue(rank)
	left := append([]int(nil), g.remaining...)
	var running queue
	for i, count := range left {
		switch {
		case g.done[i]:
		case g.active[i]:
			heap.Push(&running, item{i, g.duration[i]})
		case count == 0:
			ready.Add(i)
		}
	}
	var clock time.Duration
	var mean, remainder time.Duration
	count := time.Duration(max(g.Total, 1))
	for ready.Len() > 0 || len(running) > 0 {
		for ready.Len() > 0 && len(running) < jobs {
			i := ready.Next()
			heap.Push(&running, item{i, addDuration(clock, g.duration[i])})
		}
		clock = running[0].key
		for len(running) > 0 && running[0].key == clock {
			i := heap.Pop(&running).(item).index
			mean += clock / count
			remainder += clock % count
			for _, child := range g.dependents[i] {
				left[child]--
				if left[child] == 0 && !g.done[child] && !g.active[child] {
					ready.Add(child)
				}
			}
		}
	}
	return clock, mean + remainder/count
}

// ForecastWithRank retains active workers and estimates only measured work.
func ForecastWithRank(tasks []Task, jobs int, active map[string]time.Duration, completed map[string]bool, rank []int) (Forecast, error) {
	if len(rank) != 0 && len(rank) != len(tasks) {
		return Forecast{}, fmt.Errorf("estimate: invalid priority count")
	}
	g, err := prepareForecast(tasks, active, completed)
	if err != nil {
		return Forecast{}, err
	}
	g.Elapsed, _ = g.simulate(max(jobs, 1), rank)
	return g.Forecast, nil
}
