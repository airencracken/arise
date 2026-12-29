//go:build !tui

package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/airencracken/arise/internal/mergehistory"
)

func runDashboard(context.Context, string, []string) int {
	fmt.Fprintln(os.Stderr, "The dashboard requires USE=tui. For a local build run 'make tui' and './arise-tui tui'.")
	return 2
}

func runExplore(context.Context, []string) int {
	fmt.Fprintln(os.Stderr, "explore requires the optional terminal build. Enable USE=tui on a supported source ebuild or run 'make tui' and use './arise-tui explore CATEGORY/PACKAGE'.")
	return 2
}

func runMonitor(_ context.Context, _ io.Writer, diag io.Writer, _ string, _, _ []string, _ mergehistory.EstimateOptions) int {
	fmt.Fprintln(diag, "Enable USE=tui on a supported source ebuild or run 'make tui'. Use './arise-tui history --tui' or 'arise history current' for a single report.")
	return 2
}
