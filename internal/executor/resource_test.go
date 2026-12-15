package executor

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func TestExecutorResourcesAndCommittedSamples(t *testing.T) {
	a, b, c, d := action(t, "cat/a-1"), action(t, "cat/b-1"), action(t, "cat/c-1"), action(t, "cat/d-1")
	d.Prerequisites = []string{resolve.ActionIdentity(b)}
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{a, b, c, d}}
	big := buildusage.Cost{MemoryMiB: 600, MilliCPU: 100}
	small := buildusage.Cost{MemoryMiB: 200, MilliCPU: 100}
	var order []int
	var saved atomic.Int32
	cfg := Config{Jobs: 3, ReadyRank: []int{1, 2, 3, 0}, Resources: &buildusage.Plan{Budget: buildusage.Cost{MemoryMiB: 800, MilliCPU: 1000}, Costs: []buildusage.Cost{big, big, small, small}},
		Rebuild:       rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight:     func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
		OnActionStart: func(index, total int, a resolve.PkgAction) { order = append(order, index) },
		OnBuildUsage: func(a resolve.PkgAction, c buildusage.Cost) {
			if c != big {
				t.Errorf("wrong sample %+v", c)
			}
			saved.Add(1)
		},
		Runner: func(ctx context.Context, label string, cfg *rebuild.RebuildConfig) error {
			cfg.OnUsage(big)
			cfg.OnUsage(small)
			return cfg.OnTransactionCommit(nil)
		},
	}
	if err := Execute(t.Context(), result, cfg); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []int{1, 3, 2, 4}) || saved.Load() != 4 {
		t.Fatal(order, saved.Load())
	}
	cfg.Runner = func(ctx context.Context, label string, cfg *rebuild.RebuildConfig) error {
		cfg.OnUsage(big)
		return errors.New("build failed")
	}
	if err := Execute(t.Context(), result, cfg); err == nil || saved.Load() != 4 {
		t.Fatal("failed build saved a sample", err)
	}
	order = nil
	cfg.Resources.Costs = nil
	if err := Execute(t.Context(), result, cfg); err == nil || len(order) > 0 {
		t.Fatal("started with missing costs", err)
	}
}
