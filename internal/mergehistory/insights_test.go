package mergehistory

import (
	"testing"
	"time"
)

func TestInsightPriorOnly(t *testing.T) {
	var events []Event
	for i, n := range []int64{100, 102, 104, 106, 108, 110, 301, 0} {
		stamp := time.Unix(int64(i), 0)
		events = append(events, Event{Kind: "merge", Status: "completed", Package: "cat/pkg", CPV: "cat/pkg-1", FinishedAt: &stamp, DurationSeconds: &n})
	}
	x := Analyze(events)
	if !x.Slow || x.Prior.Samples != 6 || x.Prior.Seconds != 105 || x.Seconds != 301 || *x.Median95 != (Interval{100, 110}) {
		t.Fatalf("%+v", x)
	}
	if x := Analyze(events[:6]); x.Slow || x.Median95 != nil {
		t.Fatalf("small sample %+v", x)
	}
	for i := range events {
		if i < 6 {
			events[i].Repository = "other"
		} else {
			events[i].Repository = "local"
		}
	}
	if x := Analyze(events); x.Slow || x.Prior.Samples != 0 {
		t.Fatal(x)
	}
	v := make([]int64, 2000)
	for i := range v {
		v[i] = int64(i)
	}
	if x := medianInterval(v); x.Low < 945 || x.Low > 960 || x.High != 1999-x.Low {
		t.Fatal(x)
	}
}
