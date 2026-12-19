package mergehistory

import "testing"

func TestEstimateDetails(t *testing.T) {
	// A five-hour outlier shifts the mean but leaves the median and MAD alone.
	runs := []int64{3000, 3000, 3000, 3000, 3000, 3000, 3000, 3000, 3000, 18000}
	d := estimateDetails(runs, median(runs), 600, 2400)
	if d.MeanSeconds != 4500 || d.P90Seconds != 3000 || d.MADSeconds != 0 || d.ModeSeconds == nil || *d.ModeSeconds != 3000 || d.ModeCount != 9 {
		t.Fatalf("totals: %+v", d)
	}
	if d.LongerRuns != 10 || *d.MedianLeft != 2400 || *d.P90Left != 2400 || *d.FinishedWithin != 9 {
		t.Fatalf("remaining: %+v", d)
	}
	// At exactly 50 minutes, only the outlier was still running.
	d = estimateDetails(runs, median(runs), 3000, 14999)
	if d.LongerRuns != 1 || *d.MedianLeft != 15000 || *d.P90Left != 15000 || *d.FinishedWithin != 0 {
		t.Fatalf("tail: %+v", d)
	}
	d = estimateDetails(runs, median(runs), 18000, 60)
	if d.LongerRuns != 0 || d.MedianLeft != nil || d.P90Left != nil || d.FinishedWithin != nil {
		t.Fatalf("extrapolated beyond history: %+v", d)
	}
}

func TestEstimateDetailsTies(t *testing.T) {
	for _, tc := range []struct {
		values []int64
		count  int
		mode   int64 // zero means no unique repeated value
		mad    float64
	}{
		{[]int64{4}, 1, 0, 0},
		{[]int64{2, 3, 6, 8}, 1, 0, 2},
		{[]int64{10, 10, 11, 11}, 2, 0, 0.5},
		{[]int64{5, 5, 7, 7, 9, 9, 9}, 3, 9, 2},
	} {
		d := estimateDetails(tc.values, median(tc.values), 0, 0)
		if d.ModeCount != tc.count || (d.ModeSeconds == nil) != (tc.mode == 0) || d.ModeSeconds != nil && *d.ModeSeconds != tc.mode || d.MADSeconds != tc.mad || d.FinishedWithin != nil {
			t.Fatalf("values %v: %+v", tc.values, d)
		}
	}
}
