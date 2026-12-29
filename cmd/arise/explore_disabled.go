//go:build !tui

package main

import (
	"context"
	"fmt"
	"os"
)

func runExplore(context.Context, []string) int {
	fmt.Fprintln(os.Stderr, "explore requires the optional terminal build. Run 'make tui' and use './arise-tui explore CATEGORY/PACKAGE'.")
	return 2
}
