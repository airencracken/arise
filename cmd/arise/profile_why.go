package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/airencracken/arise/internal/portage"
)

func traceValue(v *string) string {
	if v == nil {
		return "(unset)"
	}
	return strconv.Quote(*v)
}

func profileTraceText(t portage.ProfileVariableTrace) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s   %s\nGlobal value   %s\n", reportText(t.Name), reportText(t.Path), traceValue(t.Effective))
	if t.Name == "USE" {
		fmt.Fprintln(&b, "Global USE tokens precede per-package flags and restrictions.")
	}
	for _, step := range t.Steps {
		fmt.Fprintf(&b, "\n%s:%d\n  %s=%q", reportText(step.Source.Path), step.Source.Line, reportText(t.Name), step.Expression)
		if step.Expression != step.Expanded {
			fmt.Fprintf(&b, "   expands to %q", step.Expanded)
		}
		fmt.Fprintf(&b, "\n  %s → %q\n", traceValue(step.Before), step.After)
	}
	fmt.Fprintln(&b, "\nAfter profile     ", traceValue(t.Profile))
	for _, a := range t.User {
		fmt.Fprintf(&b, "  make.conf        %q\n", a)
	}
	fmt.Fprintln(&b, "After local config", traceValue(t.Configured))
	for _, a := range t.Command {
		fmt.Fprintf(&b, "  Environment      %q\n", a)
	}
	return b.String()
}

func runProfileWhy(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("profile why", flag.ContinueOnError)
	flags.SetOutput(stderr)
	machine := flags.Bool("json", *jsonOutput, "emit arise.profile-why.v1")
	flags.Usage = func() { fmt.Fprintln(stderr, "Usage: arise profile why [--json] VARIABLE [REPO:PROFILE]") }
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() < 1 || flags.NArg() > 2 {
		flags.Usage()
		return 2
	}
	selector := "active"
	if flags.NArg() == 2 {
		selector = flags.Arg(1)
	}
	trace, err := portage.ExplainProfileVariable(commandContext, *portageConfigRoot, selector, flags.Arg(0), os.Environ())
	if err != nil {
		fmt.Fprintln(stderr, "profile why:", reportText(err.Error()))
		return 1
	}
	return writeProfileComparisonOutput(stdout, stderr, trace, *machine, func(w io.Writer) {
		fmt.Fprint(w, profileTraceText(trace))
	})
}
