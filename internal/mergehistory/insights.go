package mergehistory

import (
	"math"
	"slices"
)

type Interval struct {
	Low  int64 `json:"low_seconds"`
	High int64 `json:"high_seconds"`
}
type Insight struct {
	Latest   string     `json:"latest_cpv"`
	Seconds  int64      `json:"latest_seconds"`
	Prior    Prediction `json:"prior"`
	Median95 *Interval  `json:"prior_median_95,omitempty"`
	Slow     bool       `json:"unusually_slow"`
}

// Two-sided sign interval for the population median under independent
// sampling. Stop at the largest tail with binomial mass at most 2.5%.
// Log probabilities keep large histories from underflowing at the start.
func medianInterval(sorted []int64) *Interval {
	n := len(sorted)
	var tail float64
	logP := -float64(n) * math.Ln2
	last := -1
	for i := 0; i < n/2; i++ {
		tail += math.Exp(logP)
		if tail > 0.025 {
			break
		}
		last = i
		logP += math.Log(float64(n-i) / float64(i+1))
	}
	if last < 0 {
		return nil
	}
	return &Interval{sorted[last], sorted[n-1-last]}
}

// Analyze a single prefiltered package history. Compare the newest
// completion with strictly earlier observations, excluding timestamp ties.
func Analyze(events []Event) *Insight {
	var latest *Event
	for i, e := range events {
		if e.FinishedAt == nil || e.DurationSeconds == nil || *e.DurationSeconds <= 0 || *e.DurationSeconds >= 7*86400 || e.Kind != "merge" || e.Status != "completed" {
			continue
		}
		if latest == nil || e.FinishedAt.After(*latest.FinishedAt) {
			latest = &events[i]
		}
	}
	if latest == nil {
		return nil
	}
	var earlier []Event
	for _, e := range events {
		if e.FinishedAt != nil && e.FinishedAt.Before(*latest.FinishedAt) {
			earlier = append(earlier, e)
		}
	}
	p, v := predictionSamples(earlier, latest.Package, latest.CPV, latest.Repository, latest.Root)
	if len(v) < 3 {
		p, v = predictionSamples(earlier, latest.Package, "", latest.Repository, latest.Root)
	}
	r := &Insight{Latest: latest.CPV, Seconds: *latest.DurationSeconds, Prior: p, Median95: medianInterval(v)}
	if len(v) >= 3 {
		dev := make([]float64, len(v))
		for i, t := range v {
			dev[i] = math.Abs(float64(t) - p.Seconds)
		}
		slices.Sort(dev)
		r.Slow = float64(r.Seconds)-p.Seconds > max(60, p.Seconds/2, 4.5*median(dev))
	}
	return r
}
