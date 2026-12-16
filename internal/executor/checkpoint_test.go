package executor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func checkpointResult(t *testing.T, cpv string) *resolve.ResolveResult {
	t.Helper()
	return &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{action(t, cpv)}}
}

func TestConcurrentExecutorsPreserveDefaultCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	ready, finish := make(chan struct{}), make(chan struct{})
	first := checkpointResult(t, "cat/first-1")
	root := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- Execute(context.Background(), first, Config{
			ResumePath: path, Rebuild: rebuild.RebuildConfig{RootDir: root},
			Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
			Runner: func(_ context.Context, _ string, cfg *rebuild.RebuildConfig) error {
				close(ready)
				<-finish
				return cfg.OnTransactionCommit(nil)
			},
		})
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("first executor did not start")
	}
	err := Execute(context.Background(), checkpointResult(t, "cat/second-1"), Config{
		ResumePath: path, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
		Runner: func(context.Context, string, *rebuild.RebuildConfig) error {
			return errors.New("injected second build failure")
		},
	})
	if err == nil {
		t.Error("second build failure was hidden")
	}
	remaining, readErr := resolve.LoadResume(path)
	if readErr != nil || len(remaining) != 1 || remaining[0] != "cat/first-1" {
		t.Errorf("concurrent transaction overwrote first checkpoint: %v, %v", remaining, readErr)
	}
	close(finish)
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first executor did not finish")
	}
}

func TestCheckpointLeaseCoversFinalBookkeeping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	finishing, finish := make(chan struct{}), make(chan struct{})
	root := t.TempDir()
	first := checkpointResult(t, "cat/first-1")
	done := make(chan error, 1)
	go func() {
		done <- Execute(context.Background(), first, Config{
			ResumePath: path, Rebuild: rebuild.RebuildConfig{RootDir: root},
			Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
			Runner: func(_ context.Context, _ string, cfg *rebuild.RebuildConfig) error {
				return cfg.OnTransactionCommit(nil)
			},
			FinishTransaction: func() error { close(finishing); <-finish; return nil },
		})
	}()
	select {
	case <-finishing:
	case <-time.After(5 * time.Second):
		t.Fatal("first transaction did not reach bookkeeping")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		close(finish)
		<-done
		t.Fatal(err)
	}
	private := ""
	err = Execute(context.Background(), checkpointResult(t, "cat/second-1"), Config{
		ResumePath: path, OnResumePath: func(path string) { private = path }, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
		Runner: func(_ context.Context, _ string, cfg *rebuild.RebuildConfig) error {
			return cfg.OnTransactionCommit(nil)
		},
	})
	if err != nil {
		t.Error(err)
	}
	if private == "" || private == path {
		t.Error("concurrent transaction did not receive its own checkpoint")
	}
	if _, err := os.Stat(private); !os.IsNotExist(err) {
		t.Errorf("completed private checkpoint was retained: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Error("finalizing transaction lost its checkpoint ownership")
	}
	runs := 0
	err = Execute(context.Background(), first, Config{
		ResumePath: path, Resume: true, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error {
			t.Error("rejected resume reached package preflight")
			return nil
		},
		Runner: func(context.Context, string, *rebuild.RebuildConfig) error { runs++; return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "active transaction") || runs != 0 {
		t.Errorf("active checkpoint was resumed: runs=%d err=%v", runs, err)
	}
	close(finish)
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first transaction did not finish")
	}
}

func TestCheckpointLeaseProcess(t *testing.T) {
	path := os.Getenv("ARISE_TEST_CHECKPOINT_LEASE")
	if path == "" {
		return
	}
	release, err := tryResumeLease(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.WriteFile(path+".ready", nil, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCheckpointLeaseSurvivesProcessDeath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCheckpointLeaseProcess$")
	command.Env = append(os.Environ(), "ARISE_TEST_CHECKPOINT_LEASE="+path)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(path + ".ready"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("lease subprocess did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	private, err := reserveResumeCheckpoint(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if !private.private || private.path == path {
		t.Error("cross-process lease did not isolate checkpoint")
	}
	if err := private.release(); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(private.path) // this reservation never received progress
	if _, err := reserveResumeCheckpoint(path, true); err == nil {
		t.Fatal("resumed another process's active transaction")
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	resumed, err := reserveResumeCheckpoint(path, true)
	if err != nil {
		t.Fatalf("dead transaction retained a lease: %v", err)
	}
	if err := resumed.release(); err != nil {
		t.Fatal(err)
	}
}

func TestResumeRejectsCheckpointAdvancedDuringPlanning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	plan := checkpointResult(t, "cat/first-1")
	if err := resolve.SaveResume(path, plan); err != nil {
		t.Fatal(err)
	}
	_, _, digest, err := resolve.LoadResumeSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := resolve.MarkResumeComplete(path, "cat/first-1"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	err = Execute(context.Background(), plan, Config{
		ResumePath: path, Resume: true, ResumeSHA256: digest, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error {
			t.Error("rejected resume reached package preflight")
			return nil
		},
		Runner: func(context.Context, string, *rebuild.RebuildConfig) error { runs++; return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "checkpoint changed while planning") || runs != 0 {
		t.Fatalf("stale resume executed: runs=%d err=%v", runs, err)
	}
	finalized := false
	if err := FinalizeResumeCheckpoint(path, digest, func() error { finalized = true; return nil }); err == nil || finalized {
		t.Fatal("stale completed resume changed bookkeeping")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("stale resume replaced newer progress")
	}
}

func TestEmptyResumeCannotFinalizeActiveCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	if err := resolve.SaveResume(path, checkpointResult(t, "cat/first-1")); err != nil {
		t.Fatal(err)
	}
	if err := resolve.MarkResumeComplete(path, "cat/first-1"); err != nil {
		t.Fatal(err)
	}
	_, _, digest, err := resolve.LoadResumeSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinalizeResumeCheckpoint(path, digest, func() error {
		called := false
		err := FinalizeResumeCheckpoint(path, digest, func() error { called = true; return nil })
		if err == nil || called || !strings.Contains(err.Error(), "active transaction") {
			t.Errorf("active completed checkpoint was retired: called=%t err=%v", called, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointFollowsFinalBookkeeping(t *testing.T) {
	for _, mode := range []string{"success", "world-failed", "interrupted", "build-only", "new-alongside-interrupted", "other-cleaner"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "resume")
			previous := path
			if mode == "other-cleaner" {
				previous += ".python-cleaner"
			}
			occupied := mode == "new-alongside-interrupted" || mode == "other-cleaner"
			if occupied {
				if err := os.WriteFile(previous, []byte("preserve"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			actual := path
			err := Execute(t.Context(), checkpointResult(t, "cat/demo-1"), Config{
				ResumePath: path, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir(), BuildOnly: mode == "build-only"},
				Preflight:    func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
				OnResumePath: func(p string) { actual = p },
				Runner: func(_ context.Context, _ string, cfg *rebuild.RebuildConfig) error {
					if mode == "interrupted" {
						return context.Canceled
					}
					if cfg.BuildOnly {
						return nil
					}
					return cfg.OnTransactionCommit(nil)
				},
				FinishTransaction: func() error {
					if _, err := os.Stat(actual); err != nil {
						t.Fatal("checkpoint removed before final bookkeeping", err)
					}
					if mode == "world-failed" {
						return errors.New("failed world write")
					}
					return nil
				},
			})
			wantFailure := mode == "interrupted" || mode == "world-failed"
			if (err != nil) != wantFailure {
				t.Fatalf("unexpected result: %v", err)
			}
			if occupied {
				if b, err := os.ReadFile(previous); err != nil || string(b) != "preserve" || actual == path {
					t.Fatalf("lost previous transaction: %q %s %v", b, actual, err)
				}
			}
			_, statErr := os.Stat(actual)
			if wantFailure && statErr != nil || !wantFailure && !os.IsNotExist(statErr) {
				t.Fatalf("checkpoint after transaction: %v", statErr)
			}
		})
	}
}

func TestCleanerRequiresCompanionPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	if err := os.WriteFile(path+".python-cleaner", []byte("companion"), 0600); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := reserveProgress(path, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint.path != path {
		t.Fatalf("incorrect path %s", checkpoint.path)
	}
	if _, err := reserveProgress(path, false, true); err == nil {
		t.Fatal("accepted a second cleaner")
	}
	if err := checkpoint.release(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reserveProgress(path, false, true); err == nil {
		t.Fatal("accepted an occupied checkpoint")
	}
}

// The child dies while a second runner is still in flight. Each new process
// must use the digest of the checkpoint it actually resumed.
func TestParallelResumeKilledTwice(t *testing.T) {
	all := []string{"cat/first-1", "cat/second-1", "cat/third-1"}
	root := os.Getenv("ARISE_TEST_PARALLEL_ROOT")
	child := root != ""
	if !child {
		root = t.TempDir()
	}
	path := filepath.Join(root, "resume")
	options := resolve.ResumeOptions{Version: 1, Root: root, VDB: root + "/vdb", ConfigRoot: root + "/config", WorldFile: root + "/world", BinpkgDir: root + "/binpkg", Jobs: 2, SpaceReserve: 1}
	selections := []string{"cat/third"}
	if !child {
		for i := 1; i <= 2; i++ {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestParallelResumeKilledTwice$")
			cmd.Env = append(os.Environ(), "ARISE_TEST_PARALLEL_ROOT="+root)
			output, err := cmd.CombinedOutput()
			cancel()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || ctx.Err() == context.DeadlineExceeded {
				t.Fatalf("expected interrupted executor: %v %s", err, output)
			}
			pending, world, digest, saved, err := resolve.LoadResumeOptionsSnapshot(path)
			if err != nil || !slices.Equal(pending, all[i:]) || !slices.Equal(world, selections) || digest == "" || saved == nil || *saved != options {
				t.Fatalf("after interruption %d: %v %v %+v %v", i, pending, world, saved, err)
			}
		}
	}
	pending, _, digest, _, err := resolve.LoadResumeOptionsSnapshot(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		pending = all
	}
	if len(pending) == 0 && digest == "" {
		pending = all
	}
	plan := checkpointResult(t, pending[0])
	for _, cpv := range pending[1:] {
		plan.Install = append(plan.Install, action(t, cpv))
	}
	started := make(chan struct{})
	var once sync.Once
	err = Execute(t.Context(), plan, Config{ResumePath: path, Resume: digest != "", ResumeSHA256: digest, ResumeOptions: &options, Jobs: 2, WorldSelections: selections,
		FinishTransaction: func() error { return os.WriteFile(options.WorldFile, []byte(selections[0]+"\n"), 0600) },
		Rebuild:           rebuild.RebuildConfig{RootDir: root},
		Preflight:         func(resolve.PkgAction, *rebuild.RebuildConfig) error { return nil },
		Runner: func(ctx context.Context, label string, cfg *rebuild.RebuildConfig) error {
			if !child {
				return cfg.OnTransactionCommit(nil)
			}
			if !strings.Contains(label, pending[0]) {
				once.Do(func() { close(started) })
				<-ctx.Done()
				return ctx.Err()
			}
			select {
			case <-started:
			case <-time.After(4 * time.Second):
				return errors.New("second build never started")
			}
			if err := cfg.OnTransactionCommit(nil); err != nil {
				return err
			}
			return syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("completed resume left a checkpoint: %v", err)
	}
	if world, err := os.ReadFile(options.WorldFile); err != nil || string(world) != "cat/third\n" {
		t.Fatalf("world after final retry: %q %v", world, err)
	}
}

func TestResumeLeaseCoversPreflight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	plan := checkpointResult(t, "cat/first-1")
	if err := resolve.SaveResume(path, plan); err != nil {
		t.Fatal(err)
	}
	_, _, digest, err := resolve.LoadResumeSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("preflight refusal")
	calls := 0
	cfg := Config{ResumePath: path, Resume: true, ResumeSHA256: digest, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error {
			calls++
			other, err := reserveResumeCheckpoint(path, true)
			if err == nil {
				t.Error("another resume could start during pkg_pretend")
				if err := other.release(); err != nil {
					t.Error(err)
				}
			} else if !strings.Contains(err.Error(), "active transaction") {
				t.Error(err)
			}
			return refused
		},
		Runner: func(context.Context, string, *rebuild.RebuildConfig) error { t.Error("ran after refusal"); return nil },
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := Execute(t.Context(), plan, cfg); !errors.Is(err, refused) || calls != attempt {
			t.Fatalf("attempt %d calls %d error %v", attempt, calls, err)
		}
		if err := checkResumeSnapshot(path, digest); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResumeRechecksAfterPreflight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	plan := checkpointResult(t, "cat/first-1")
	if err := resolve.SaveResume(path, plan); err != nil {
		t.Fatal(err)
	}
	_, _, digest, err := resolve.LoadResumeSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	err = Execute(t.Context(), plan, Config{
		ResumePath: path, Resume: true, ResumeSHA256: digest, Rebuild: rebuild.RebuildConfig{RootDir: t.TempDir()},
		Preflight: func(resolve.PkgAction, *rebuild.RebuildConfig) error {
			return resolve.MarkResumeComplete(path, "cat/first-1")
		},
		Runner: func(context.Context, string, *rebuild.RebuildConfig) error {
			t.Error("ran after external progress")
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "checkpoint changed while planning") {
		t.Fatalf("unexpected result: %v", err)
	}
	if pending, err := resolve.LoadResume(path); err != nil || len(pending) != 0 {
		t.Fatalf("lost progress: %v, %v", pending, err)
	}
}
