package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/rescueverify"
)

func verifyRescueProgram(ctx context.Context, args []string, out io.Writer) int {
	const usage = "Usage: arise [--pretend] [--json] rescue verify clang:MAJOR|perl|python-cffi:3.X|rust-bin:X.Y.Z"
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, usage)
		fmt.Fprintln(out, "Runs installed code on the trusted local system. Prefer an unprivileged account. Use --pretend to inspect the test without execution.")
		return 0
	}
	if !localRescueRoot() || commandEnv("EPREFIX", "") != "" || commandEnv("PORTAGE_CONFIGROOT", "/") != "/" {
		fmt.Fprintln(os.Stderr, "rescue verify: requires a trusted local installation. Use doctor rescue on mounted roots.")
		return 1
	}
	report, err := rescueverify.Run(ctx, args[0], *pretend)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rescue verify:", err)
		return 2
	}
	if *jsonOutput {
		err = json.NewEncoder(out).Encode(report)
	} else {
		state := "Passed"
		if report.Preview {
			state = "Preview (no programs executed)"
		} else if !report.Verified {
			state = "Failed during " + report.Stage
		}
		_, err = fmt.Fprintf(out, "%s  |  %s\n  %s\n", state, report.Scope, report.Program)
		if err == nil && report.Problem != "" {
			_, err = fmt.Fprintln(out, " ", reportText(report.Problem))
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "rescue verify:", err)
		return 1
	}
	if !report.Preview && !report.Verified {
		return 1
	}
	return 0
}

// These are opt-in tests, never part of the privileged transaction. Derive
// suggestions from the actual stage actions and allow only known selectors.
func (p rescueApproval) runtimeChecks() []string {
	var checks []string
	for _, stage := range p.Stages {
		for _, a := range stage.Actions {
			cat, name, _, err := atom.SplitCPV(a.CPV)
			if err != nil || a.Action == "uninstall" || a.Domain != "" && a.Domain != "ROOT" {
				continue
			}
			slot, _, _ := strings.Cut(a.Slot, "/")
			switch cat + "/" + name {
			case "llvm-core/clang":
				checks = append(checks, "clang:"+slot)
			case "dev-lang/rust-bin":
				checks = append(checks, "rust-bin:"+slot)
			case "dev-lang/perl", "perl-core/Getopt-Long":
				checks = append(checks, "perl")
			case "dev-python/cffi":
				for _, flag := range a.UseEnabled {
					if minor, ok := strings.CutPrefix(flag, "python_targets_python3_"); ok {
						checks = append(checks, "python-cffi:3."+minor)
					}
				}
			}
		}
	}
	checks = slices.DeleteFunc(checks, func(target string) bool { return !rescueverify.Supported(target) })
	slices.Sort(checks)
	return slices.Compact(checks)
}
