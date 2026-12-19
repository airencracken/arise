package mergehistory

import (
	"math"
	"slices"
	"sort"
)

type EstimateOptions struct {
	Details       bool
	WithinSeconds int64
}

// EstimateDetails describes the same successful timings as Prediction.
// A mode requires a unique most frequent duration with at least two runs.
type EstimateDetails struct {
	MeanSeconds    float64  `json:"mean_seconds"`
	ModeSeconds    *int64   `json:"mode_seconds"`
	ModeCount      int      `json:"mode_count"`
	MADSeconds     float64  `json:"mad_seconds"`
	P90Seconds     int64    `json:"p90_seconds"`
	LongerRuns     int      `json:"longer_runs"`
	MedianLeft     *float64 `json:"median_remaining_seconds"`
	P90Left        *int64   `json:"p90_remaining_seconds"`
	WithinSeconds  int64    `json:"within_seconds,omitempty"`
	FinishedWithin *int     `json:"finished_within,omitempty"`
}

// values is nonempty and sorted. Count runs of equal whole seconds without
// binning nearby timings together. Preserve fractional median deviations.
func estimateDetails(values []int64, center float64, elapsed, within int64) *EstimateDetails {
	d := &EstimateDetails{P90Seconds: p90(values), WithinSeconds: within}
	deviations := make([]float64, len(values))
	start := 0
	for i, v := range values {
		d.MeanSeconds += float64(v)
		deviations[i] = math.Abs(float64(v) - center)
		if i+1 < len(values) && v == values[i+1] {
			continue
		}
		count := i - start + 1
		start = i + 1
		switch {
		case count > d.ModeCount:
			d.ModeCount = count
			if count > 1 {
				d.ModeSeconds = &v
			}
		case count == d.ModeCount:
			d.ModeSeconds = nil
		}
	}
	d.MeanSeconds /= float64(len(values))
	slices.Sort(deviations)
	d.MADSeconds = median(deviations)

	// Condition on being unfinished at elapsed: among T > elapsed,
	// count T - elapsed <= within. Never extrapolate beyond the sample.
	first := sort.Search(len(values), func(i int) bool { return values[i] > elapsed })
	longer := values[first:]
	d.LongerRuns = len(longer)
	if len(longer) != 0 {
		mid, high := median(longer)-float64(elapsed), p90(longer)-elapsed
		d.MedianLeft, d.P90Left = &mid, &high
		if within > 0 {
			n := sort.Search(len(longer), func(i int) bool { return longer[i]-elapsed > within })
			d.FinishedWithin = &n
		}
	}
	return d
}
