package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

// A transaction commit is durable progress. A failed lifecycle hook
// still leaves dependent jobs without a proven working prerequisite.
func TestPostCommitBarrier(t *testing.T) {
	for _, jobs := range []int{1, 3} {
		t.Run(fmt.Sprintf("jobs=%d", jobs), func(t *testing.T) {
			tool := action(t, "cat/tool-1")
			client := action(t, "cat/client-1")
			client.Prerequisites = []string{resolve.ActionIdentity(tool)}
			child := action(t, "cat/child-1")
			child.Prerequisites = []string{resolve.ActionIdentity(client)}
			peer := action(t, "cat/peer-1")
			other := action(t, "cat/other-1")
			other.Prerequisites = []string{resolve.ActionIdentity(peer)}
			plan := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{tool, client, child, peer, other}}
			resume := filepath.Join(t.TempDir(), "resume.json")
			failure := errors.New("pkg_postinst failed")
			finished := false
			starts := map[string]int{}
			err := Execute(t.Context(), plan, Config{
				Jobs: jobs, ResumePath: resume, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
				Preflight:     func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
				OnActionStart: func(_, _ int, a resolve.PkgAction) { starts[a.Atom.CP()]++ },
				Runner: func(_ context.Context, label string, cfg *rebuild.RebuildConfig) error {
					if err := cfg.OnTransactionCommit(nil); err != nil {
						return err
					}
					if strings.HasPrefix(label, "cat/tool-") {
						return &merge.PostCommitError{Err: failure}
					}
					return nil
				},
				FinishTransaction: func() error { finished = true; return nil },
			})
			var committed *merge.PostCommitError
			var failed *ActionError
			if !errors.Is(err, failure) || !errors.As(err, &committed) || !errors.As(err, &failed) || failed.Package != "cat/tool-1" || finished {
				t.Errorf("committed failure: %v, finalized=%t", err, finished)
			}
			if len(starts) != 3 || starts["cat/tool"] != 1 || starts["cat/peer"] != 1 || starts["cat/other"] != 1 {
				t.Errorf("started %v", starts)
			}
			remaining, _, _, err := resolve.LoadResumeSnapshot(resume)
			if err != nil || len(remaining) != 2 || !strings.HasPrefix(remaining[0], "cat/client-1") || !strings.HasPrefix(remaining[1], "cat/child-1") {
				t.Errorf("remaining %v: %v", remaining, err)
			}
		})
	}
}
