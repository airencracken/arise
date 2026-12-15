package mergehistory

import (
	"slices"
	"testing"
	"time"
)

func TestSchedulePrioritizesChainAndKeepsInputs(t *testing.T) {
	tasks := []Task{{"a", nil, 2 * time.Second, true}, {"b", nil, 2 * time.Second, true}, {"c", nil, time.Second, true}, {"d", []string{"c"}, time.Second, true}, {"e", []string{"d"}, time.Second, true}, {"f", []string{"e"}, time.Second, true}}
	s, err := ChooseSchedule(tasks, 2)
	if err != nil || s.Mode != "critical-path" || s.Baseline != 6*time.Second || s.Elapsed != 4*time.Second || s.Mean >= s.BaselineMean || s.Rank[2] != 0 || tasks[0].ID != "a" {
		t.Fatalf("schedule %+v %v", s, err)
	}
	f, err := ForecastWithRank(tasks, 2, nil, nil, s.Rank)
	if err != nil || f.Elapsed != s.Elapsed {
		t.Fatalf("ETA %+v %v", f, err)
	}
	tasks[2].Known = false
	s, err = ChooseSchedule(tasks, 2)
	if err != nil || s.Known != 5 || s.Elapsed != 4*time.Second || tasks[2].Known {
		t.Fatalf("partial %+v %v", s, err)
	}
}

func TestScheduleTieBreakAndFallback(t *testing.T) {
	tasks := []Task{{"long", nil, 8 * time.Second, true}, {"long2", nil, 8 * time.Second, true}, {"a", nil, time.Second, true}, {"b", nil, time.Second, true}}
	s, err := ChooseSchedule(tasks, 2)
	if err != nil || s.Mode != "shortest-first" || s.Elapsed != s.Baseline || s.Mean >= s.BaselineMean || !slices.Equal(s.Rank, []int{2, 3, 0, 1}) {
		t.Fatalf("tie %+v %v", s, err)
	}
	for _, jobs := range []int{0, 1, 4, 99} {
		got, err := ChooseSchedule(tasks, jobs)
		if err != nil || got.Mode != "plan" || got.Rank != nil {
			t.Fatal(got, err)
		}
	}
	for i := range tasks {
		tasks[i].Known = false
	}
	if s, err := ChooseSchedule(tasks, 2); err != nil || s.Rank != nil || s.Reason == "" {
		t.Fatal(s, err)
	}
	tasks[0].Known = true
	tasks[0].Prerequisites = []string{"long"}
	if _, err := ChooseSchedule(tasks, 2); err == nil {
		t.Fatal("accepted cycle")
	}
}

func TestReadyQueueOnlyRanksAdmittedTasks(t *testing.T) {
	for _, rank := range [][]int{nil, {2, 0, 1}} {
		q := NewAdmissionQueue(rank, nil)
		q.Add(2)
		q.Add(0)
		first, ok := q.Take()
		q.Add(1)
		second, next := q.Take()
		if !ok || !next || rank == nil && first != 0 || rank != nil && first != 2 || second != 1 {
			t.Fatal(rank, first)
		}
	}
}

func BenchmarkForecastLargePlan(b *testing.B) {
	tasks := make([]Task, 2000)
	for i := range tasks {
		tasks[i] = Task{ID: string(rune(1000 + i)), Expected: time.Second, Known: true}
	}
	for b.Loop() {
		if _, err := ForecastPlan(tasks, 4, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}
