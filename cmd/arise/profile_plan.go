package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/plandiff"
	"github.com/airencracken/arise/internal/portage"
)

type profilePlan struct {
	Schema     string                   `json:"schema"`
	ActivePath string                   `json:"active_path"`
	Candidate  portage.ProfileCandidate `json:"candidate"`
	Review     []string                 `json:"review,omitempty"`
	worldComparison
}

type worldComparison struct {
	Before worldSolve     `json:"before"`
	After  worldSolve     `json:"after"`
	Delta  *flagCostDelta `json:"delta"`
	Diff   *plandiff.Diff `json:"diff"`
}

type worldSolve struct {
	explorePlan
	Forecast      *buildForecast `json:"forecast,omitempty"`
	ActionsSHA256 string         `json:"actions_sha256,omitempty"`
}

func (s *exploreSession) solveWorld(ctx context.Context, policy *portage.Config) (worldSolve, error) {
	cfg := s.cfg
	cfg.PortageConfig = policy
	configureSets(&cfg)
	cfg.AllowWorldHolds = false
	p := worldSolve{explorePlan: s.solveConfig(ctx, []string{s.target}, cfg)}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	if p.Verified && !p.deferred {
		f := forecastBuilds(p.Actions, p.costs, *jobsVal)
		p.Forecast = &f
		// Fingerprint only the exported ordered actions. Never authorize a merge.
		data, err := json.Marshal([][]jsonAction{p.Actions, p.Uninstall})
		if err != nil {
			return p, err
		}
		p.ActionsSHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return p, nil
}

func compareProfilePlans(ctx context.Context, selector string) (profilePlan, error) {
	r := profilePlan{Schema: "arise.profile-plan.v1"}
	start, err := comparisonState()
	if err != nil {
		return r, err
	}
	policy, candidate, err := portage.PreviewProfile(ctx, *portageConfigRoot, selector, os.Environ())
	if err != nil {
		return r, err
	}
	r.Candidate = candidate
	s, err := openExplorer("@world")
	if err != nil {
		return r, err
	}
	active := s.cfg.PortageConfig
	r.ActivePath = active.ProfilePath
	if r.ActivePath == "" || active.MakeConf["ARCH"] != candidate.Arch {
		return r, fmt.Errorf("an active profile with effective ARCH=%s is required", candidate.Arch)
	}
	r.Review = profileReview(active, policy)
	r.Before, err = s.solveWorld(ctx, active)
	if err != nil {
		return r, err
	}
	r.After, err = s.solveWorld(ctx, policy)
	if err != nil {
		return r, err
	}
	// The local configuration fingerprint covers the selection symlink,
	// but inherited repository policy lives outside that directory.
	if s.recheckBuildRoots != nil {
		if err := s.recheckBuildRoots(); err != nil {
			return r, err
		}
	}
	current, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return r, err
	}
	other, latest, err := portage.PreviewProfile(ctx, *portageConfigRoot, selector, os.Environ())
	if err != nil {
		return r, err
	}
	end, err := comparisonState()
	if err != nil {
		return r, err
	}
	if !start.matches(end) || candidate != latest || !reflect.DeepEqual(active, current) || !reflect.DeepEqual(policy, other) {
		return r, fmt.Errorf("system inputs changed during profile comparison. Retry with a stable system")
	}
	err = r.compare()
	return r, err
}

func (r *worldComparison) compare() error {
	var err error
	r.Delta = planCostDelta(r.Before.explorePlan, r.After.explorePlan)
	if r.Delta != nil {
		r.Diff, err = exploreDiff(r.Before.explorePlan, r.After.explorePlan)
	}
	return err
}

func profileReview(active, candidate *portage.Config) []string {
	var review []string
	for _, key := range []string{"CHOST", "ABI", "DEFAULT_ABI", "MULTILIB_ABIS", "ELIBC", "KERNEL"} {
		if a, b := active.MakeConf[key], candidate.MakeConf[key]; a != b {
			review = append(review, fmt.Sprintf("Check %s before migrating   %q → %q", key, a, b))
		}
	}
	for _, flag := range []string{"split-usr", "systemd", "multilib"} {
		if a, b := slices.Contains(active.USE, flag), slices.Contains(candidate.USE, flag); a != b {
			state := map[bool]string{true: "on", false: "off"}
			review = append(review, fmt.Sprintf("Check global USE %s   %s → %s", flag, state[a], state[b]))
		}
	}
	return review
}

func (p worldSolve) summary() string {
	switch {
	case !p.Verified:
		return "Blocked\n  " + strings.ReplaceAll(reportText(conflictSummary(p.Problem)), " | ", "\n  ")
	case p.deferred:
		return "Updates deferred"
	}
	size := "unknown"
	if p.Sized == p.Builds {
		size = formatSize(p.DownloadBytes)
	}
	return fmt.Sprintf("%s   %s   Download %s\n  %s", reportCount(p.Builds, "build"), reportCount(p.Removals, "removal"), size, p.Forecast.text())
}

func (r profilePlan) overview() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Active     %s\nCandidate  %s (%s)\n", reportText(r.ActivePath), reportText(r.Candidate.Selector), reportText(r.Candidate.Status))
	if r.Candidate.Deprecated {
		fmt.Fprintln(&b, "Warning   The candidate profile is deprecated.")
	}
	for _, note := range r.Review {
		fmt.Fprintln(&b, reportText(note))
	}
	r.writeSummary(&b, "Source preview only. Check migration steps and filesystem layout separately.")
	return b.String()
}

func (r worldComparison) writeSummary(b *strings.Builder, caveat string) {
	fmt.Fprintf(b, "\nActive     %s\nCandidate  %s\n", r.Before.summary(), r.After.summary())
	if r.Delta == nil {
		fmt.Fprintln(b, "\nComparison withheld until both update plans resolve in full.")
	} else {
		fmt.Fprintln(b, "\nChange    ", r.Delta.summary(r.After.Removals))
		if len(r.Diff.Changes) == 0 {
			fmt.Fprintln(b, "No action changes")
		} else {
			fmt.Fprintln(b, "Dropped means an action left the plan. Only unmerge removes a package.")
		}
	}
	fmt.Fprintln(b, caveat)
	for _, w := range r.Before.Warnings {
		label := "Active"
		if slices.Contains(r.After.Warnings, w) {
			label = "Both"
		}
		fmt.Fprintln(b, label+" warning  ", reportText(w))
	}
	for _, w := range r.After.Warnings {
		if !slices.Contains(r.Before.Warnings, w) {
			fmt.Fprintln(b, "Candidate warning  ", reportText(w))
		}
	}
}

type worldActionRow struct{ name, kind, detail string }

func (r worldComparison) changes() []worldActionRow {
	if r.Diff == nil {
		return nil
	}
	// Diff identities are the resolver IDs. Preserve the reason from the
	// side that actually selected the action, including dropped builds.
	actions := make(map[string]jsonAction)
	for _, side := range []worldSolve{r.Before, r.After} {
		for _, a := range side.Actions {
			actions[a.ID] = a
		}
	}
	rows := make([]worldActionRow, 0, len(r.Diff.Changes))
	for _, c := range r.Diff.Changes {
		name, kind, detail := profileChange(c)
		if a, ok := actions[c.Identity]; ok && c.Kind != "changed" {
			detail = strings.TrimSpace(a.Action + "   " + a.Reason)
		}
		if c.Kind == "changed" && slices.Contains(c.Fields, "prerequisites") {
			detail += profilePrerequisites(c, actions)
		}
		rows = append(rows, worldActionRow{name, kind, detail})
	}
	return rows
}

func profilePrerequisites(c plandiff.Change, actions map[string]jsonAction) string {
	before, after := c.Before.Prerequisites, c.After.Prerequisites
	var changes []string
	appendNames := func(sign string, ids []string) {
		for _, id := range ids {
			name := actions[id].CPV
			if name == "" {
				name = id
			}
			changes = append(changes, sign+name)
		}
	}
	appendNames("-", profileSetDifference(before, after))
	appendNames("+", profileSetDifference(after, before))
	if len(changes) == 0 {
		return " reordered"
	}
	return "   " + strings.Join(changes, " ")
}

func profileChange(c plandiff.Change) (name, kind, detail string) {
	a := c.After
	if a == nil {
		a = c.Before
	}
	name = a.Package.CPV
	if a.Kind == "remove" {
		name = "unmerge " + name
	}
	switch c.Kind {
	case "added":
		return name, "+ Added", ""
	case "removed":
		return name, "- Dropped", ""
	}
	if c.Before.Package.CPV != c.After.Package.CPV {
		name = c.Before.Package.CPV + " → " + name
	}
	var flags []string
	for flag, on := range c.After.Package.Use {
		if on && !c.Before.Package.Use[flag] {
			flags = append(flags, "+"+flag)
		}
	}
	for flag, on := range c.Before.Package.Use {
		if on && !c.After.Package.Use[flag] {
			flags = append(flags, "-"+flag)
		}
	}
	slices.Sort(flags)
	detail = strings.Join(c.Fields, ", ")
	if len(flags) > 0 {
		detail += "   USE " + strings.Join(flags, " ")
	}
	return name, "~ Changed", detail
}

func runProfilePlan(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("profile plan", flag.ContinueOnError)
	flags.SetOutput(stderr)
	machine := flags.Bool("json", *jsonOutput, "emit arise.profile-plan.v1")
	flags.Usage = func() { fmt.Fprintln(stderr, "Usage: arise profile plan [--json] REPO:PROFILE") }
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	r, err := compareProfilePlans(commandContext, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "profile plan:", reportText(err.Error()))
		return 1
	}
	code := writeProfileComparisonOutput(stdout, stderr, r, *machine, func(w io.Writer) {
		fmt.Fprintln(w, "@world source plans   update, deep, new USE, complete graph")
		fmt.Fprint(w, r.overview())
		for _, row := range r.changes() {
			fmt.Fprintln(w, reportText(strings.TrimSpace(row.kind+"  "+row.name+"  "+row.detail)))
		}
	})
	if r.Delta == nil {
		return 1
	}
	return code
}
