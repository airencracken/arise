package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"
)

// Diagnose before opening the repository. A Portage-only system may have
// neither a working Python interpreter nor an Arise index.
func guideRescue(ctx context.Context) error {
	if *approvePlan != "" || *approvePlanSHA256 != "" || *savePlan != "" {
		return fmt.Errorf("use rescue apply for saved plans and digest approvals")
	}
	opts, err := rescueOptions()
	if err != nil {
		return err
	}
	root := commandRootPath("/")
	report, err := diagnoseRescue(ctx, root, *vdbDir)
	if err != nil {
		return err
	}
	fmt.Print(report.summary(*verbose, false))
	if !report.DependenciesChecked {
		return fmt.Errorf("check the installed database with arise doctor vdb before repairing packages")
	}
	if err := checkRescueQueues(root); err != nil {
		return err
	}
	// ROOT redirects the installed records but does not isolate programs,
	// the repository index or the build environment.
	if !localRescueRoot() {
		return fmt.Errorf("diagnosis only for alternate roots or databases. Run arise rescue inside a prepared target chroot")
	}
	if len(report.Findings) == 0 {
		fmt.Println("No repairs indicated by static checks. Installed programs were not run. If an update is blocked, try arise solve @world with a current index.")
		return nil
	}
	if report.manualOnly() {
		return errManualRescueReview
	}
	if err := ensureRescueIndex(ctx); err != nil {
		return err
	}
	fmt.Println("\nChecking for a repair without changing packages or policy...")
	p, before, err := prepareRescue(ctx, nil, opts)
	if err != nil {
		if p.Attempts > 0 && (!p.Verified || len(p.Changes) > 0 || p.interrupted()) {
			printRepairPlan(p.repairPlan)
		}
		return fmt.Errorf("no package changes made. %w", err)
	}
	if !p.Complete {
		return fmt.Errorf("no repair actions available. Recheck with arise doctor rescue")
	}
	if err := p.confirmRescue(os.Stdin, os.Stdout); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// runApproved rechecks queues and the reviewed snapshot under the VDB
	// lock before publishing a backup. Every stage checks its own actions.
	return p.runApproved(ctx, before)
}

func localRescueRoot() bool {
	return commandRootPath("/") == "/" && *vdbDir == "/var/db/pkg" && *portageConfigRoot == "/etc/portage"
}

func ensureRescueIndex(ctx context.Context) error {
	if _, err := os.Lstat(*dbPath); !os.IsNotExist(err) {
		return err
	}
	if err := indexPrivilegeError(os.Geteuid(), *dbPath); err != nil {
		return err
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !stdoutIsTerminal() {
		return fmt.Errorf("no index at %q. Run arise index with trusted repositories before planning", *dbPath)
	}
	fmt.Printf("No Arise index at %q. Indexing may evaluate ebuilds. Check that you trust the configured repositories.\n", *dbPath)
	if !confirmOperation(os.Stdin, os.Stdout, "Build the local index now? [y/N] ") {
		return fmt.Errorf("index declined. No packages changed")
	}
	cmd := exec.CommandContext(ctx, "/proc/self/exe", "--db="+*dbPath, "--repo="+*repoPath, "--portage-config-root="+*portageConfigRoot, "index")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("index failed: %w", err)
	}
	return nil
}

func (p rescueApproval) confirmRescue(in, out *os.File) error {
	if _, err := io.WriteString(out, p.reviewSummary()); err != nil {
		return err
	}
	if !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return fmt.Errorf("no packages changed. Run arise rescue in a terminal or use --pretend rescue apply to preview")
	}
	if !confirmOperation(in, out, "Back up and apply this repair? [y/N] ") {
		return fmt.Errorf("repair declined. No packages changed")
	}
	return nil
}

func (p rescueApproval) reviewSummary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nProposed repair for %q\n", p.Root)
	p.printSearch(&b)
	for i, step := range p.steps() {
		fmt.Fprintf(&b, "\nStage %d  |  %s  |  %s\n", i+1, step.operation, reportCount(len(step.Actions), "package"))
		printStageWarnings(&b, step.Warnings)
		for j, a := range step.Actions {
			fmt.Fprintf(&b, "  %s  %s:%s::%s\n", reportText(a.Action), reportText(a.CPV), reportText(a.Slot), reportText(a.Repository))
			reason := a.Reason
			if step.operation == "uninstall" {
				reason = p.Cleanup.Results[j].Reason
			}
			if reason != "" {
				fmt.Fprintln(&b, "   ", reportText(reason))
			}
		}
	}
	for _, limit := range p.Limits {
		fmt.Fprintln(&b, reportText(limit))
	}
	if p.Cleanup != nil {
		fmt.Fprintln(&b, "Check the removals against local services, scripts and private binaries.")
	}
	fmt.Fprintf(&b, "\nArise will back up %s first. Rollback is manual. Keep a separate backup of application data.\n", reportCount(len(p.Recovery), "installed package"))
	return b.String()
}
