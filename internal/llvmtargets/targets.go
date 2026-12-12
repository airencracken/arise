// Package llvmtargets checks Gentoo LLVM target selection without executing
// an installed or newly built toolchain.
package llvmtargets

import (
	"fmt"
	"slices"
	"strings"
)

const prefix = "llvm_targets_"

func Applies(category, name string) bool {
	return category == "llvm-core" && (name == "llvm" || name == "clang")
}

// ApplySelection keeps the resolver's package-local targets authoritative
// even when the profile omits USE_EXPAND or global USE enables extra targets.
func ApplySelection(env map[string]string, selected map[string]bool) error {
	var targets []string
	declared := false
	for flag, enabled := range selected {
		if target, ok := strings.CutPrefix(flag, prefix); ok && target != "" {
			declared = true
			if enabled {
				targets = append(targets, target)
			}
		}
	}
	if !declared {
		return nil
	}
	if len(targets) == 0 {
		return fmt.Errorf("select at least one LLVM_TARGETS backend before building LLVM or Clang")
	}
	slices.Sort(targets)
	flags := slices.DeleteFunc(strings.Fields(env["USE"]), func(flag string) bool {
		return strings.HasPrefix(strings.TrimPrefix(flag, "-"), prefix)
	})
	for _, target := range targets {
		flags = append(flags, prefix+target)
	}
	env["USE"] = strings.Join(flags, " ")
	env["LLVM_TARGETS"] = strings.Join(targets, " ")
	return nil
}
