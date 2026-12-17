package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/airencracken/arise/internal/vdbrepair"
)

func runMaintainVDB(args []string) int {
	flags := flag.NewFlagSet("maintain vdb", flag.ContinueOnError)
	check := flags.Bool("check", false, "check without writing")
	fix := flags.Bool("fix", false, "apply repairs unless --pretend")
	r := vdbrepair.Request{Root: filepath.Clean(commandEnv("ROOT", "/")), VDB: filepath.Clean(*vdbDir), Journal: filepath.Clean(*journalDir)}
	flags.BoolVar(&r.RestoreIUse, "restore-iuse", false, "extend IUSE from a matching repository for exact CPVs")
	flags.StringVar(&r.Backup, "from-vdb", "", "trusted same-build VDB backup")
	flags.StringVar(&r.Repo, "from-repo", "", "trusted repository snapshot for reconstruction")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: arise [global options] maintain vdb --check|--fix (--from-vdb DIR | --from-repo DIR) [--restore-iuse] [category/package-version ...]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *check == *fix || (r.Backup == "") == (r.Repo == "") {
		flags.Usage()
		return 2
	}
	r.Targets = flags.Args()
	for _, p := range []*string{&r.Backup, &r.Repo} {
		if *p != "" {
			path, err := filepath.Abs(*p)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			*p = path
		}
	}
	code, err := maintainVDB(context.Background(), r, *check)
	if err != nil {
		fmt.Fprintf(os.Stderr, "maintain vdb: %v\n", err)
		return 1
	}
	return code
}

func maintainVDB(ctx context.Context, r vdbrepair.Request, check bool) (int, error) {
	if !check && !*pretend {
		if err := r.CheckIdle(); err != nil {
			return 1, err
		}
	}
	doc, err := vdbrepair.Plan(ctx, r)
	if err != nil {
		return 1, err
	}
	if !check && !*pretend && (*approvePlan != "" || *approvePlanSHA256 != "" || r.RestoreIUse && len(doc.Actions) > 0) {
		approved, err := approvedPlanDigest(*approvePlanSHA256, *approvePlan, *planDir)
		if err != nil {
			return 1, err
		}
		if err := validatePlanAuthorization(approved, doc.PlanSHA256); err != nil {
			return 1, err
		}
	}
	if err := emitSavableMutationPlan(doc.Operation, doc); err != nil {
		return 1, err
	}
	if !*jsonOutput {
		fmt.Print(vdbRepairSummary(doc, check, *pretend, *verbose))
	}
	if len(doc.Actions) == 0 {
		return 0, nil
	}
	if check {
		return 1, nil
	}
	if *pretend {
		return 0, nil
	}
	if err := vdbrepair.Apply(ctx, r, doc.PlanSHA256); err != nil {
		return 1, err
	}
	if !*jsonOutput {
		fmt.Printf("\nRepaired metadata for %s. Verify with arise doctor vdb and arise doctor deps.\n", reportCount(len(doc.Actions), "package"))
		for _, action := range doc.Actions {
			if llvmPackage(action.CPV) {
				fmt.Println("Check compiler targets separately with arise doctor llvm. Restoring metadata cannot add missing backends.")
				break
			}
		}
	}
	return 0, nil
}
