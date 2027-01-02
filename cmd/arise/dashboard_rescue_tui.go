//go:build tui

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/airencracken/arise/internal/perlcleaner"
	"github.com/airencracken/arise/internal/pythoncleaner"
)

func deskRescue() deskPage {
	p := deskPage{title: "RESCUE", summary: "Choose a check. Nothing here applies a repair."}
	for _, v := range []struct{ name, title, check, why string }{
		{"doctor", "System health", "arise doctor health", "Start with the installed database, runtime linkage, and dependency checks."},
		{"recover", "Recovery journals", "arise recover status", "Review interrupted work before attempting another merge."},
		{"python-cleaner", "Python cleaner", "arise python-cleaner --check", "Compare interpreters with policy and python-exec. Inspect affected scripts and extensions without importing them."},
		{"perl-cleaner", "Perl cleaner", "arise --pretend perl-cleaner --all", "Compare the active Perl ABI with installed modules and libperl consumers. Review leftovers separately."},
		{"libraries", "Shared libraries", "arise libraries", "Look up a missing library, its recorded providers, and the programs that need it."},
		{"commands", "Commands", "arise commands", "Find the package that supplied a missing command."},
	} {
		p.add(v.title, "inspect", v.why+"\n\n# Same check in the shell\n"+v.check, screenRequest{name: v.name})
	}
	for _, area := range systemAreas {
		p.add(area, "OS checks", "Inspect target "+area+" configuration without a resolver index.\n\n# Same check in the shell\narise doctor "+area, screenRequest{name: "doctor", arg: area})
	}
	p.add("World bootstrap", "simulate", "Check whether a temporary USE change can break a build cycle and be restored.\n\n# Same check in the shell\narise rescue bootstrap-plan @world", screenRequest{name: "bootstrap-plan"})
	return p
}

func pythonReview(r pythoncleaner.Report, plan pythoncleaner.Plan) deskPage {
	p := deskPage{title: "RESCUE  /  PYTHON", column: "Review", summary: fmt.Sprintf("%d missing   %d broken   %d consumers   No probes or writes", len(r.Missing), len(r.Broken), len(r.Consumers))}
	text := "# Interpreter policy\nTargets   " + strings.Join(r.Policy.Targets, "  ") + "\nSingle   " + r.Policy.SingleTarget + "\npython-exec   " + strings.Join(r.Policy.Preference, "  ") + "\n\n# Installed\n"
	for _, i := range r.Interpreters {
		text += i.Target + "   " + i.CPV + "\n"
	}
	p.add("Interpreter policy", "inspect", text+"\n# Same check in the shell\narise python-cleaner --check")
	for _, issue := range r.InventoryIssues {
		p.add("Incomplete inventory", "blocked", "! "+issue+"\n\nRepair plan withheld. Run arise doctor vdb.")
	}
	if len(r.InventoryIssues) > 0 {
		p.summary = "Incomplete inventory. Repair plan withheld."
		return p
	}
	for _, target := range r.Missing {
		p.add(target, "missing", "! No installed interpreter for this policy target.\n"+target)
	}
	for _, b := range r.Broken {
		p.add(b.Target, "broken", "! "+b.Detail+"\n"+b.Path)
	}
	for _, c := range r.Consumers {
		var reasons strings.Builder
		fmt.Fprintf(&reasons, "# Rebuild candidate\n%s\nEnabled   %s\nSupported   %s\n", c.Atom, strings.Join(c.EnabledTargets, " "), strings.Join(c.SupportedTargets, " "))
		for _, reason := range c.Reasons {
			fmt.Fprintf(&reasons, "\n# %s   %s\n%s\n", reason.Kind, reason.Target, reason.Evidence)
		}
		row := p.add(c.CPV, "rebuild", reasons.String())
		row.action("w", "why", screenRequest{name: "why", arg: "=" + c.CPV})
	}
	for _, rm := range r.Removals {
		tag := "blocked"
		if rm.Safe {
			tag = "review"
		}
		p.add(rm.Interpreter.CPV, tag, "# Possible retirement after validation\n"+strings.Join(rm.Blockers, "\n"))
	}
	for _, o := range r.Orphans {
		p.add(o.Path, "orphan", "Unowned path for "+o.Target+"\n"+o.Path)
	}
	if r.OmittedOrphans > 0 {
		p.add("More orphans", "omitted", reportCount(r.OmittedOrphans, "omitted path"))
	}
	for i, s := range plan.Stages {
		tag := "proposed"
		if s.Name == "unavailable-consumers" {
			tag = "blocked"
		}
		p.add(fmt.Sprintf("%02d  %s", i+1, strings.ReplaceAll(s.Name, "-", " ")), tag, "# Proposed stage\n"+strings.Join(s.Targets, "\n")+"\n\n# Checks still required\n"+strings.Join(s.Checks, "\n")+"\n\nDependency resolution has not run.")
	}
	return p
}

func deskPerl(ctx context.Context) (deskPage, error) {
	r, err := perlcleaner.Check(*vdbDir, perlcleaner.AllMode())
	if err != nil {
		return deskPage{}, err
	}
	if ctx.Err() != nil {
		return deskPage{}, ctx.Err()
	}
	leftovers, err := perlcleaner.FindLeftovers(commandEnv("ROOT", "/"), r.ABI)
	if err != nil {
		return deskPage{}, err
	}
	return perlReview(r, leftovers), ctx.Err()
}

func perlReview(r perlcleaner.Report, leftovers []perlcleaner.Leftover) deskPage {
	p := deskPage{title: "RESCUE  /  PERL", column: "Review", summary: fmt.Sprintf("ABI %s   %d rebuilds   %d leftovers   No writes", r.ABI.Version, len(r.Actions), len(leftovers))}
	p.add("Active Perl ABI", "inspect", fmt.Sprintf("# %s\n%s   %s\n%s\n\n# Same check in the shell\narise --pretend perl-cleaner --all", r.ABI.SourceCPV, r.ABI.Version, r.ABI.Arch, strings.Join(r.ABI.LibPerlSONames, "  ")))
	for _, a := range r.Actions {
		var reasons strings.Builder
		fmt.Fprintln(&reasons, "# Rebuild candidate\n"+a.Atom)
		for _, reason := range a.Reasons {
			fmt.Fprintf(&reasons, "\n# %s\n%s\n", reason.Kind, reason.Evidence)
		}
		row := p.add(a.CPV, "rebuild", reasons.String())
		row.action("w", "why", screenRequest{name: "why", arg: "=" + a.CPV})
	}
	for _, name := range r.Preclean.PerlCore {
		p.add(name, "core", "Review the Perl core selection before cleanup.\n"+name)
	}
	for _, name := range r.Preclean.Virtuals {
		p.add(name, "virtual", "Review virtual package before cleanup.\n"+name)
	}
	for _, l := range leftovers {
		tag := "unknown"
		if l.Known {
			tag = "known"
		}
		p.add(l.Path, tag, "# Leftover file\n"+l.Path+"\nInspect before cleanup. No file has been removed.")
	}
	return p
}
