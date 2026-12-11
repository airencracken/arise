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
		fmt.Printf("Dependency repair plan %s (%d packages)\n", doc.PlanSHA256, len(doc.Actions))
		for _, action := range doc.Actions {
			for _, reason := range action.Reasons {
				fmt.Printf("  %s %s\n", action.CPV, reason)
			}
		}
		if doc.Warning != "" {
			fmt.Println(doc.Warning)
		}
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
		fmt.Printf("Repaired installed dependencies for %d packages. Run arise doctor vdb to verify.\n", len(doc.Actions))
	}
	return 0, nil
}
