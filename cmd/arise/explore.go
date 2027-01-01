package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/airencracken/arise/internal/atom"
)

func runExplore(ctx context.Context, args []string) int {
	if err := explore(ctx, args); err != nil {
		fmt.Fprintln(os.Stderr, "explore:", reportText(err.Error()))
		return 1
	}
	return 0
}

type exploreOptions struct {
	keywords, fixes, machine, interactive bool
	format, keyword                       string
	flags, costs                          []string
}

func (o *exploreOptions) parse(args []string) error {
	fs := flag.NewFlagSet("explore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.machine, "json", *jsonOutput, "JSON preview")
	fs.BoolVar(&o.keywords, "keywords", false, "compare recipe keywords")
	fs.Func("keyword", "try the testing keyword on one exact recipe", func(value string) error {
		if value == "" || o.keyword != "" {
			return fmt.Errorf("supply one exact recipe")
		}
		o.keyword = value
		return nil
	})
	fs.Func("cost", "compare a USE toggle with the current draft", func(value string) error { o.costs = append(o.costs, value); return nil })
	fs.BoolVar(&o.fixes, "fixes", false, "check USE drafts and testing keyword exceptions")
	plainText := fs.Bool("plain", false, "print a single text preview")
	fs.Func("use", "temporary USE change", func(value string) error { o.flags = append(o.flags, value); return nil })
	fs.StringVar(&o.format, "graph", "", "action order in dot or mermaid")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.keywords && len(o.flags) != 0 {
		return fmt.Errorf("--keywords lists recipe metadata without USE changes")
	}
	modes := 0
	for _, enabled := range []bool{o.keywords, o.keyword != "", o.format != "", o.fixes, len(o.costs) > 0} {
		if enabled {
			modes++
		}
	}
	if modes > 1 {
		return fmt.Errorf("choose one of --cost, --fixes, --keywords, --keyword, or --graph")
	}
	plain := *plainText
	o.machine = o.machine || *jsonOutput
	if plain && (o.machine || o.format != "") {
		return fmt.Errorf("choose one output format")
	}
	if o.format != "" && (o.machine || (o.format != "dot" && o.format != "mermaid")) {
		return fmt.Errorf("choose --json, --graph dot, or --graph mermaid")
	}
	o.interactive = modes == 0 && !plain && !o.machine
	return nil
}

func explore(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("try 'arise explore media-video/ffmpeg' or 'arise explore @world'")
	}
	target := args[0]
	cp, err := explorePackage(target)
	if err != nil {
		return err
	}
	var o exploreOptions
	if err := o.parse(args[1:]); err != nil {
		return err
	}
	if o.interactive {
		if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
			return fmt.Errorf("interactive mode needs a terminal. Use 'arise --json explore %s' for a single preview", target)
		}
		fmt.Fprintln(os.Stderr, "Loading installed packages and resolving the original plan...")
	}
	session, err := openExplorer(target)
	if err != nil {
		return err
	}
	if o.keywords {
		return session.writeKeywords(os.Stdout, o.machine)
	}
	base := session.solve(ctx, nil)
	groups := exploreChoices(base, cp)
	draft := useDraft{}
	for _, value := range o.flags {
		if err := setDraftFlag(groups, cp, draft, value); err != nil {
			return err
		}
	}
	next := base
	if len(draft) > 0 {
		next = session.solve(ctx, draft)
	}
	if o.keyword != "" {
		match, err := session.eligibleKeyword(o.keyword)
		if err != nil {
			return err
		}
		base = next
		next = session.tryKeyword(ctx, draft, match)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(o.costs) > 0 {
		report, err := session.compareFlags(ctx, groups, next, draft, o.costs)
		if err != nil {
			return err
		}
		return report.write(os.Stdout, o.machine)
	}
	if o.fixes {
		report, err := session.checkFixes(ctx, groups, next, draft)
		if err != nil {
			return err
		}
		return report.write(os.Stdout, o.machine)
	}
	if o.interactive {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		return launchExplorer(ctx, session, groups, base, next, draft)
	}
	if o.format != "" {
		return exportOrder(os.Stdout, o.format, next)
	}
	if !o.machine {
		return writeExploreText(os.Stdout, target, base, next, draft)
	}
	return writeExploreJSON(os.Stdout, session, base, next, draft)
}

// Resolve the full constraint, but group USE edits by the package they affect.
func explorePackage(target string) (string, error) {
	if validSetReference(target) {
		return target, nil
	}
	a, err := atom.ParsePackageAtom(target)
	if err == nil && a.Category != "" && (a.Op == atom.OpNone || a.Op == atom.OpEq) {
		selector := a.CP()
		if a.Version != nil {
			selector = "=" + a.CPV()
		}
		if a.Slot != "" {
			selector += ":" + a.Slot
		}
		if a.Repo != "" {
			selector += "::" + a.Repo
		}
		if selector == target {
			return a.CP(), nil
		}
	}
	return "", fmt.Errorf("expected category/package, =category/package-version, or @set")
}

func (d useDraft) lines() []string {
	lines := []string{}
	for _, r := range d.rules() {
		lines = append(lines, r.Atom+" "+strings.Join(r.Flags, " "))
	}
	return lines
}

func setDraftFlag(groups [][]useChoice, target string, d useDraft, raw string) error {
	scope, name := target, raw
	if i := strings.LastIndexByte(raw, ':'); i >= 0 {
		scope, name = raw[:i], raw[i+1:]
	}
	on := !strings.HasPrefix(name, "-")
	name = strings.TrimPrefix(name, "-")
	match, err := draftChoice(groups, scope, name, raw)
	if err != nil {
		return err
	}
	if match.on == on {
		delete(d, match.key)
	} else {
		d[match.key] = on
	}
	return nil
}

func draftChoice(groups [][]useChoice, scope, name, raw string) (*useChoice, error) {
	var match *useChoice
	for _, group := range groups {
		for i := range group {
			c := &group[i]
			if c.key.flag != name {
				continue
			}
			cp, _, _ := strings.Cut(c.key.atom, ":")
			if scope != cp && scope != c.key.atom {
				continue
			}
			if match != nil {
				return nil, fmt.Errorf("ambiguous flag %q. Specify category/package:slot:flag", raw)
			}
			match = c
		}
	}
	if match == nil {
		return nil, fmt.Errorf("unknown USE choice %q in original plan. Try category/package:slot:flag", raw)
	}
	if match.lock != "" {
		return nil, fmt.Errorf("%s is %s by the profile", raw, match.lock)
	}
	return match, nil
}

// The scheduler's edges express ordering, including cycle serialization.
// They do not describe every dependency satisfied by an installed package.
func exportOrder(w io.Writer, format string, p explorePlan) error {
	if !p.Verified {
		return fmt.Errorf("cannot export an unverified plan: %s", p.Problem)
	}
	if p.Removals != 0 {
		return fmt.Errorf("export for plans with removals is unavailable. Review the full --json preview")
	}
	var b strings.Builder
	dot := format == "dot"
	if dot {
		b.WriteString("digraph plan {\n  rankdir=LR;\n")
	} else {
		b.WriteString("flowchart LR\n")
	}
	ids := map[string]int{}
	for i, a := range p.plan.Actions {
		ids[a.ID] = i
		label := a.Kind + " " + a.Package.CPV + ":" + a.Package.Slot
		label = safeOrderLabel(label)
		if dot {
			fmt.Fprintf(&b, "  n%d [label=%q];\n", i, label)
		} else {
			fmt.Fprintf(&b, "  n%d[%q]\n", i, label)
		}
	}
	for i, a := range p.plan.Actions {
		for _, id := range a.Prerequisites {
			from, ok := ids[id]
			if !ok {
				return fmt.Errorf("missing prerequisite for %s", a.Package.CPV)
			}
			if dot {
				fmt.Fprintf(&b, "  n%d -> n%d;\n", from, i)
			} else {
				fmt.Fprintf(&b, "  n%d --> n%d\n", from, i)
			}
		}
	}
	if dot {
		b.WriteString("}\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeExploreJSON(w io.Writer, session *exploreSession, base, next explorePlan, draft useDraft) error {
	diff, err := exploreDiff(base, next)
	if err != nil {
		return err
	}
	// The preview already includes both action lists.
	if diff != nil {
		for i := range diff.Changes {
			diff.Changes[i].Before, diff.Changes[i].After = nil, nil
		}
	}
	return json.NewEncoder(w).Encode(map[string]any{
		"target": session.target, "baseline": base, "preview": next, "diff": diff, "package_use": draft.lines(), "cflags": session.cfg.PortageConfig.CFLAGS,
	})
}

func safeOrderLabel(label string) string {
	// Labels are data. Keep graph syntax, HTML, and directives out.
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune(" /_+.:~-", r) {
			return r
		}
		return '_'
	}, label)
}

func planChanges(base, p explorePlan, edited bool) []string {
	var lines []string
	diff, err := exploreDiff(base, p)
	if err != nil {
		lines = append(lines, err.Error())
	} else if diff != nil {
		for _, c := range diff.Changes {
			a := c.After
			if a == nil {
				a = c.Before
			}
			label := map[string]string{"added": "+ Added", "removed": "- Dropped", "changed": "~ Changed"}[c.Kind]
			subject := a.Package.CPV
			if a.Kind == "remove" {
				subject = "unmerge " + subject
			}
			lines = append(lines, strings.TrimSpace(label+"  "+subject+"  "+strings.Join(c.Fields, ", ")))
		}
		if len(diff.Changes) == 0 && edited {
			lines = append(lines, "No action changes")
		}
	}
	return lines
}

func writeExploreText(w io.Writer, target string, base, next explorePlan, draft useDraft) error {
	out := bufio.NewWriter(w)
	fmt.Fprintf(out, "%s   Original %d builds, %d removals   Preview %d builds, %d removals\n", target, base.Builds, base.Removals, next.Builds, next.Removals)
	for _, line := range draft.lines() {
		fmt.Fprintln(out, "  USE", reportText(line))
	}
	if next.Keyword != "" {
		fmt.Fprintln(out, "  Trial package.accept_keywords", reportText(next.Keyword))
		if !base.Verified {
			fmt.Fprintln(out, "  Original blocked", reportText(base.Problem))
		} else if next.Verified {
			for _, line := range planChanges(base, next, true) {
				fmt.Fprintln(out, " ", reportText(line))
			}
		}
	}
	if !next.Verified {
		if err := out.Flush(); err != nil {
			return err
		}
		return fmt.Errorf("preview blocked: %s", next.Problem)
	}
	for _, a := range next.plan.Actions {
		fmt.Fprintln(out, " ", a.Kind, reportText(a.Package.CPV+":"+a.Package.Slot))
	}
	for _, warning := range next.Warnings {
		fmt.Fprintln(out, "  Warning", reportText(warning))
	}
	return out.Flush()
}
