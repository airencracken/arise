//go:build !tui

package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/airencracken/arise/internal/mergehistory"
)

const dashboardStatus = "Dashboard disabled. Build sys-apps/arise with USE=tui."

func runDashboard(context.Context, string, []string) int {
	fmt.Fprintln(os.Stderr, dashboardStatus, "For a local build run 'make tui' and './arise-tui tui'.")
	return 2
}

func runMonitor(_ context.Context, _ io.Writer, diag io.Writer, _ string, _, _ []string, _ mergehistory.EstimateOptions) int {
	fmt.Fprintln(diag, "Enable USE=tui on a supported source ebuild or run 'make tui'. Use './arise-tui history --tui' or 'arise history current' for a single report.")
	return 2
}
func launchExplorer(context.Context, *exploreSession, [][]useChoice, explorePlan, explorePlan, useDraft) error {
	return fmt.Errorf("use --plain, --json or --graph for a single preview, or enable USE=tui for interactive editing")
}
