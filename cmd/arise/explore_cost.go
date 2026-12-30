package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Compare each toggle to the same draft. The sign describes the change to
// the plan, not the cost of compiling a particular feature in isolation.
type flagCostDelta struct {
	Builds   int    `json:"builds"`
	Removals int    `json:"removals"`
	Download *int64 `json:"download_bytes"`
	Serial   *int64 `json:"estimated_serial_merge_seconds"`
}

type flagTrial struct {
	Choice  string         `json:"choice"`
	Enabled bool           `json:"enabled"`
	UseArgs []string       `json:"use_args"`
	Preview explorePlan    `json:"preview"`
	Delta   *flagCostDelta `json:"delta"`
}

type flagCostReport struct {
	Target   string      `json:"target"`
	UseArgs  []string    `json:"use_args"`
	Baseline explorePlan `json:"baseline"`
	Trials   []flagTrial `json:"trials"`
}

func (d useDraft) toggle(c useChoice) useDraft {
	edit := maps.Clone(d)
	if edit == nil {
		edit = useDraft{}
	}
	if _, ok := edit[c.key]; ok {
		delete(edit, c.key)
	} else {
		edit[c.key] = !c.on
	}
	return edit
}

func planCostDelta(before, after explorePlan) *flagCostDelta {
	if !before.Verified || !after.Verified || before.deferred || after.deferred {
		return nil
	}
	d := &flagCostDelta{Builds: after.Builds - before.Builds, Removals: after.Removals - before.Removals}
	if before.Sized == before.Builds && after.Sized == after.Builds {
		bytes := after.DownloadBytes - before.DownloadBytes
		d.Download = &bytes
	}
	if before.Timed == before.Builds && after.Timed == after.Builds {
		seconds := after.MergeSeconds - before.MergeSeconds
		d.Serial = &seconds
	}
	return d
}

func (s *exploreSession) flagTrial(ctx context.Context, before explorePlan, draft useDraft, c useChoice) (flagTrial, error) {
	edit := draft.toggle(c)
	enabled, changed := edit[c.key]
	if !changed {
		enabled = c.on
	}
	after := s.solve(ctx, edit)
	if err := ctx.Err(); err != nil {
		return flagTrial{}, err
	}
	return flagTrial{Choice: c.key.atom + ":" + c.key.flag, Enabled: enabled, UseArgs: edit.args(), Preview: after, Delta: planCostDelta(before, after)}, nil
}

func (s *exploreSession) compareFlags(ctx context.Context, groups [][]useChoice, before explorePlan, draft useDraft, flags []string) (flagCostReport, error) {
	r := flagCostReport{Target: s.target, UseArgs: draft.args(), Baseline: before}
	cp, err := explorePackage(s.target)
	if err != nil {
		return r, err
	}
	seen := map[useEdit]bool{}
	var choices []useChoice
	for _, raw := range flags {
		scope, name := cp, raw
		if i := strings.LastIndexByte(raw, ':'); i >= 0 {
			scope, name = raw[:i], raw[i+1:]
		}
		c, err := draftChoice(groups, scope, name, raw)
		if err != nil {
			return r, err
		}
		if seen[c.key] {
			return r, fmt.Errorf("duplicate USE choice %q", raw)
		}
		choices = append(choices, *c)
		seen[c.key] = true
	}
	for _, c := range choices {
		t, err := s.flagTrial(ctx, before, draft, c)
		if err != nil {
			return flagCostReport{}, err
		}
		r.Trials = append(r.Trials, t)
	}
	return r, nil
}

func signedCost(n *int64, format func(int64) string) string {
	switch {
	case n == nil:
		return "unknown"
	case *n < 0:
		return "-" + format(-*n)
	case *n > 0:
		return "+" + format(*n)
	default:
		return format(0)
	}
}

func (t flagTrial) summary() string {
	switch {
	case !t.Preview.Verified:
		return "Blocked  " + reportText(conflictSummary(t.Preview.Problem))
	case t.Preview.deferred:
		return "Updates deferred. No cost comparison."
	case t.Delta == nil:
		return "Verified  " + reportCount(t.Preview.Builds, "build") + "  No comparable baseline"
	}
	return t.Delta.summary(t.Preview.Removals)
}

func (d flagCostDelta) summary(removals int) string {
	actions := fmt.Sprintf("%+d builds", d.Builds)
	if d.Builds == 1 || d.Builds == -1 {
		actions = strings.TrimSuffix(actions, "s")
	}
	if d.Removals != 0 || removals > 0 {
		actions += fmt.Sprintf("   %d removals (%+d)", removals, d.Removals)
	}
	return actions + "   Download " + signedCost(d.Download, formatSize) + "   Serial " + signedCost(d.Serial, compactHistoryDuration)
}

func (r flagCostReport) write(w io.Writer, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	var b strings.Builder
	fmt.Fprintln(&b, "Independent USE toggles for", strings.Join(append([]string{r.Target}, r.UseArgs...), " "))
	for _, line := range r.Baseline.Warnings {
		fmt.Fprintln(&b, "Current draft warning ", reportText(line))
	}
	if !r.Baseline.Verified {
		fmt.Fprintln(&b, "Current draft blocked ", reportText(conflictSummary(r.Baseline.Problem)))
	}
	for _, t := range r.Trials {
		fmt.Fprintln(&b, " ", t.Choice, map[bool]string{true: "on", false: "off"}[t.Enabled], " ", t.summary())
		for _, line := range planChanges(r.Baseline, t.Preview, true) {
			fmt.Fprintln(&b, "   ", reportText(line))
		}
		for _, line := range t.Preview.Warnings {
			if !slices.Contains(r.Baseline.Warnings, line) {
				fmt.Fprintln(&b, "    Warning ", reportText(line))
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
