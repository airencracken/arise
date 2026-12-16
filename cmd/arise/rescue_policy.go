package main

import (
	"context"
	"fmt"
	"strings"
)

type recoveryPolicyKey struct{}

const targetedRepair = "targeted"

// Keep the policy local to a single rescue request. Never propagate it to
// subprocesses, normal plans, automatic cleanup or binary recovery.
func recoveryOptions(ctx context.Context, cmd string, args []string) (context.Context, []string, error) {
	var policy string
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg != "--recovery-policy" && !strings.HasPrefix(arg, "--recovery-policy=") {
			rest = append(rest, arg)
			continue
		}
		if cmd != "rescue" {
			return ctx, nil, fmt.Errorf("--recovery-policy applies only to rescue plan and rescue apply")
		}
		if policy != "" {
			return ctx, nil, fmt.Errorf("specify --recovery-policy only once")
		}
		value := strings.TrimPrefix(arg, "--recovery-policy=")
		if arg == "--recovery-policy" && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch value {
		case "strict", targetedRepair:
			policy = value
		default:
			return ctx, nil, fmt.Errorf("--recovery-policy requires strict or targeted")
		}
	}
	if policy == "" {
		return ctx, args, nil
	}
	if len(rest) < 2 || rest[0] != "plan" && rest[0] != "apply" {
		return ctx, nil, fmt.Errorf("--recovery-policy requires rescue plan or apply with explicit source targets")
	}
	for _, target := range rest[1:] {
		if strings.HasPrefix(target, "-") || strings.HasPrefix(target, "@") {
			return ctx, nil, fmt.Errorf("--recovery-policy requires explicit source package atoms")
		}
	}
	return context.WithValue(ctx, recoveryPolicyKey{}, policy), rest, nil
}
