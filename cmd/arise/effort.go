package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// Attempt ceilings include direct solves, simulated stages and policy trials.
// A grouped USE repair can cover more packages than the independent edit depth.
type effortBudget struct {
	name                                                     string
	attempts, intermediate, stages, edits, grouped, versions int
}

var (
	quickSearch      = effortBudget{"quick", 5, 0, 1, 1, 0, 1}
	normalSearch     = effortBudget{"normal", 40, 6, 2, 3, 0, 4}
	deepSearch       = effortBudget{"deep", 120, 12, 3, 5, 128, 8}
	exhaustiveSearch = effortBudget{"exhaustive", 400, 24, 5, 8, 256, 16}
)

type effortKey struct{}
type effortSettings struct {
	budget   effortBudget
	progress io.Writer
	adaptive bool
}

func effortFor(ctx context.Context) effortSettings {
	if e, ok := ctx.Value(effortKey{}).(effortSettings); ok {
		return e
	}
	return effortSettings{budget: normalSearch, adaptive: true}
}

func rescueEffort(value string) (effortBudget, error) {
	switch value {
	case "auto":
		return normalSearch, nil
	case "quick":
		return quickSearch, nil
	case "normal":
		return normalSearch, nil
	case "deep":
		return deepSearch, nil
	case "exhaustive":
		return exhaustiveSearch, nil
	}
	return effortBudget{}, fmt.Errorf("expected auto, quick, normal, deep, or exhaustive")
}

func parseEffort(args []string) (string, []string, error) {
	var level string
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg != "--effort" && !strings.HasPrefix(arg, "--effort=") {
			rest = append(rest, arg)
			continue
		}
		if level != "" {
			return "", nil, fmt.Errorf("specify --effort only once")
		}
		value := strings.TrimPrefix(arg, "--effort=")
		if arg == "--effort" && i+1 < len(args) {
			i++
			value = args[i]
		}
		if value == "" || value == "--effort" {
			return "", nil, fmt.Errorf("--effort requires a level")
		}
		level = value
	}
	return level, rest, nil
}

func commandEffort(ctx context.Context, cmd string, args []string) (context.Context, []string, error) {
	switch cmd {
	case "rescue", "solve", "install", "update":
	default:
		return ctx, args, nil
	}
	level, rest, err := parseEffort(args)
	if err != nil {
		return ctx, nil, err
	}
	if cmd == "rescue" && unsupportedEffort(rest) {
		if level != "" {
			return ctx, nil, fmt.Errorf("--effort applies to source repairs only")
		}
		return ctx, rest, nil
	}
	if level == "auto" && cmd != "rescue" {
		return ctx, nil, fmt.Errorf("--effort auto applies to rescue only")
	}
	if level == "" {
		level = "normal"
		if cmd == "rescue" {
			level = "auto"
			if len(rest) == 0 || rest[0] == "plan" || rest[0] == "apply" || rest[0] == "history" || rest[0] == "bootstrap-plan" {
				rows, err := loadPreferences(effortPref)
				if err != nil {
					return ctx, nil, err
				}
				level = rows[0].Value
			}
		}
	}
	budget, err := rescueEffort(level)
	if err != nil {
		return ctx, nil, fmt.Errorf("--effort: %w", err)
	}
	e := effortSettings{budget: budget, adaptive: level == "auto"}
	if *progressMode != "off" && !*quiet && !*jsonOutput && (*verbose || term.IsTerminal(int(os.Stderr.Fd()))) {
		e.progress = os.Stderr
	}
	return context.WithValue(ctx, effortKey{}, e), rest, nil
}

func unsupportedEffort(args []string) bool {
	if len(args) == 0 {
		return false
	}
	return args[0] == "bootstrap" || args[0] == "tools" || args[0] == "launchers" || args[0] == "work" || args[0] == "cache" || args[0] == "plan" && len(args) > 1 && args[1] == "--binary"
}

// Keep normal failed-install diagnostics unchanged. Effort never alters
// the actual installation request, backtracking policy or verification.
func (b effortBudget) previewPasses() int {
	switch b {
	case quickSearch:
		return 2
	case deepSearch:
		return 8
	case exhaustiveSearch:
		return 12
	default:
		return 4
	}
}

func (b effortBudget) holdTrials() int {
	switch b {
	case quickSearch:
		return 0
	case deepSearch:
		return 18
	case exhaustiveSearch:
		return 48
	default:
		return 6
	}
}
