package mergehistory

import (
	"testing"
	"time"

	"github.com/airencracken/arise/internal/buildusage"
)

func TestResourceQueueBackfillsWithoutDroppingPriority(t *testing.T) {
	for _, budget := range []buildusage.Cost{{MemoryMiB: 10, MilliCPU: 10000}, {MemoryMiB: 100, MilliCPU: 1000}} {
		big := buildusage.Cost{MemoryMiB: 8, MilliCPU: 800}
		small := buildusage.Cost{MemoryMiB: 2, MilliCPU: 200}
		p := &buildusage.Plan{Budget: budget, Costs: []buildusage.Cost{big, big, small, small, {MemoryMiB: 200, MilliCPU: 20000}}}
		q := NewAdmissionQueue([]int{0, 1, 3, 2, 4}, p)
		for i := range p.Costs {
			q.Add(i)
		}
		check := func(want int) {
			t.Helper()
			got, ok := q.Take()
			if ok != (want >= 0) || ok && got != want {
				t.Fatalf("%+v: expected %d, got %d %v", budget, want, got, ok)
			}
		}
		check(0)
		check(3)
		check(-1)
		q.Release(0)
		check(1)
		check(-1)
		q.Release(3)
		check(2)
		q.Release(1)
		check(-1)
		q.Release(2)
		check(4)
		check(-1)
	}
}

func TestResourceForecastTracksActiveAndDone(t *testing.T) {
	tasks := []Task{{"a", nil, 6 * time.Second, true}, {"b", nil, 5 * time.Second, true}, {"c", nil, time.Second, true}, {"d", []string{"b"}, time.Second, true}}
	big := buildusage.Cost{MemoryMiB: 8, MilliCPU: 800}
	small := buildusage.Cost{MemoryMiB: 2, MilliCPU: 200}
	p := &buildusage.Plan{Budget: buildusage.Cost{MemoryMiB: 10, MilliCPU: 2000}, Costs: []buildusage.Cost{big, big, small, small}}
	s, err := ChooseWithResources(tasks, 4, p)
	if err != nil || s.Baseline != 12*time.Second || s.Elapsed != 11*time.Second {
		t.Fatal(s, err)
	}
	f, err := ForecastWithResources(tasks, 4, map[string]time.Duration{"a": time.Second}, map[string]bool{"c": true}, nil, p)
	if err != nil || f.Elapsed != 11*time.Second || f.Total != 3 {
		t.Fatal(f, err)
	}
	p.Costs = p.Costs[:3]
	if _, err := ChooseWithResources(tasks, 4, p); err == nil {
		t.Fatal("accepted missing cost")
	}
}
