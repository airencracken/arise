package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/transactionlog"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

type mergeDurations struct{ source, binary []float64 }

type binaryTiming struct {
	Compile       float64                  `json:"compile_seconds,omitempty"`
	Merge         *mergehistory.Prediction `json:"merge_history,omitempty"`
	Source        float64                  `json:"source_seconds,omitempty"`
	SourceSamples int                      `json:"source_samples,omitempty"`
	Binary        float64                  `json:"binary_seconds,omitempty"`
	BinarySamples int                      `json:"binary_samples,omitempty"`
	Mbps          float64                  `json:"download_mbps,omitempty"`
	BreakEvenMbps float64                  `json:"break_even_mbps,omitempty"`
	Transfer      *float64                 `json:"transfer_seconds,omitempty"`
	Saved         *float64                 `json:"estimated_seconds_saved,omitempty"`
}

// Keep source and binary observations separate. Old transaction logs do
// not identify binary merges. The emerge.log median can mix both types.
func (o worldAuditOptions) mergeDurations(report transactionlog.Report, installed map[string]vdb.Package) map[string]mergeDurations {
	out := map[string]mergeDurations{}
	for _, tx := range report.Transactions {
		for _, p := range tx.Packages {
			current, ok := installed[p.CPV]
			if !ok || current.Repository != p.Repository || !o.includes(p.Completed, p.Repository, current.Repository) {
				continue
			}
			d := p.Completed.Sub(p.Started)
			if d <= 0 || d >= 7*24*time.Hour {
				continue
			}
			samples := out[p.CPV]
			switch p.MergeType {
			case "source":
				samples.source = append(samples.source, d.Seconds())
			case "binary":
				samples.binary = append(samples.binary, d.Seconds())
			default:
				continue
			}
			out[p.CPV] = samples
		}
	}
	return out
}

func medianMerge(samples []float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	slices.Sort(samples)
	return (samples[(len(samples)-1)/2] + samples[len(samples)/2]) / 2
}

func (c auditBinary) needsDownload() bool {
	return c.Source != "local" && !c.Cached
}

func (c *auditBinary) recommend(history mergehistory.Prediction, compile float64, samples map[string]mergeDurations, mbps float64) {
	if c.CPV == "" {
		return
	}
	d := samples[c.Installed]
	if c.Installed != c.CPV {
		d.binary = nil
	}
	c.measure(history, compile, d, mbps)
	c.Advice = c.advice()
}

func (c *auditBinary) measure(history mergehistory.Prediction, compile float64, d mergeDurations, mbps float64) {
	t := &binaryTiming{Compile: compile}
	c.Timing = t
	if history.Samples > 0 {
		t.Merge = &history
	}
	if c.needsDownload() && c.Size > 0 && mbps > 0 {
		seconds := float64(c.Size) * 8 / (mbps * 1e6)
		t.Transfer, t.Mbps = &seconds, mbps
	}
	t.Source, t.SourceSamples = medianMerge(d.source), len(d.source)
	t.Binary, t.BinarySamples = medianMerge(d.binary), len(d.binary)
	if len(c.Blockers) == 0 && len(c.USE) == 0 {
		t.Saved = c.savings(t)
	}
}

func (c auditBinary) savings(t *binaryTiming) *float64 {
	if t.SourceSamples == 0 || t.BinarySamples == 0 {
		return nil
	}
	saved := t.Source - t.Binary
	if c.needsDownload() {
		if saved > 0 && c.Size > 0 {
			t.BreakEvenMbps = float64(c.Size) * 8 / (saved * 1e6)
		}
		if t.Transfer == nil {
			return nil
		}
		saved -= *t.Transfer
	}
	return &saved
}

func (c auditBinary) advice() string {
	switch {
	case len(c.Blockers) > 0:
		return "Resolve the blockers before switching to this build."
	case len(c.USE) > 0:
		return "Keep the source build to preserve enabled USE flags."
	case c.Timing.SourceSamples > 0 && c.Timing.BinarySamples > 0 && c.Timing.Binary >= c.Timing.Source,
		c.Timing.Saved != nil && *c.Timing.Saved <= 0:
		return "Keep the source build for speed based on the recorded timings."
	case c.Verification == "index":
		return "Check the signed build settings with --inspect before deciding."
	}
	var changed []string
	for _, s := range c.Settings {
		if s.Status == gentooling.BuildChanged {
			changed = append(changed, s.Name)
		}
	}
	if len(changed) > 0 {
		return "Review " + strings.Join(changed, ", ") + " before switching. Keep building locally if you need your tuning."
	}
	if c.Timing.Compile >= slowBuildSeconds || c.Timing.Source >= slowBuildSeconds {
		return "Consider a binary to avoid a long build. Review any unknown settings first."
	}
	return "Preview the binary and check any unknown settings before switching."
}

func auditSeconds(seconds float64) string {
	if seconds < 1 {
		return "<1s"
	}
	return formatEstimate(time.Duration(seconds * float64(time.Second)))
}

func (c auditBinary) writeEvidence(b *strings.Builder) {
	if c.Cached {
		fmt.Fprintln(b, "  Cached file matches the binhost index. No archive download needed.")
	}
	switch c.Verification {
	case "index":
		fmt.Fprintln(b, "  Index only. The archive and its signature have not been checked.")
	case "signed_metadata":
		fmt.Fprintf(b, "  Verified signed metadata (%s fetched). Package image unchecked.\n", formatSize(c.InspectedBytes))
	case "signed_archive":
		fmt.Fprintln(b, "  Local archive and signature verified.")
	case "local_unverified":
		fmt.Fprintln(b, "  Local archive. Signature verification was not required.")
	}
	if t := c.Timing; t != nil {
		t.write(b)
	}
	if c.Advice != "" {
		fmt.Fprintln(b, "  "+c.Advice)
	}
}

func sampleCount(n int) string {
	if n == 1 {
		return "1 sample"
	}
	return fmt.Sprintf("%d samples", n)
}

func (t binaryTiming) write(b *strings.Builder) {
	if t.Compile > 0 {
		fmt.Fprintln(b, "  Median compile phase", auditSeconds(t.Compile))
	}
	if t.SourceSamples > 0 {
		fmt.Fprintf(b, "  Median source merge %s (%s)\n", auditSeconds(t.Source), sampleCount(t.SourceSamples))
	} else if t.Merge != nil {
		fmt.Fprintf(b, "  Median merge %s (%s, may include binaries)\n", auditSeconds(t.Merge.Seconds), sampleCount(t.Merge.Samples))
	}
	if t.BinarySamples > 0 {
		fmt.Fprintf(b, "  Median binary install %s (%s)\n", auditSeconds(t.Binary), sampleCount(t.BinarySamples))
	}
	if t.Transfer != nil {
		fmt.Fprintf(b, "  Estimated transfer %s at %g Mbps\n", auditSeconds(*t.Transfer), t.Mbps)
	}
	if t.BreakEvenMbps > 0 {
		fmt.Fprintf(b, "  Break-even download speed %.3g Mbps. Faster transfers favor the binary.\n", t.BreakEvenMbps)
	}
	if t.Saved != nil {
		if *t.Saved == 0 {
			fmt.Fprintln(b, "  Both options take the same time at this estimate.")
			return
		}
		label := "Estimated time saved"
		if *t.Saved < 0 {
			label = "Estimated extra time"
		}
		fmt.Fprintln(b, "  "+label, auditSeconds(math.Abs(*t.Saved)))
	}
}
