//go:build !tui

package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/airencracken/arise/internal/mergehistory"
)

func runExplore(context.Context, []string) int {
	fmt.Fprintln(os.Stderr, "explore requires the optional terminal build. Run 'make tui' and use './arise-tui explore CATEGORY/PACKAGE'.")
	return 2
}

func runMonitor(_ context.Context, _ io.Writer, diag io.Writer, _ string, _, _ []string, _ mergehistory.EstimateOptions) int {
	fmt.Fprintln(diag, "The live monitor requires 'make tui'. Use './arise-tui history --tui' or 'arise history current' for a single report.")
	return 2
}
