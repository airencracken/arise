// Package retry_test exercises interrupted replacements in disposable roots.
package retry_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/gentooling/pmscheck"
)

func fixture(base string) executor.Config {
	root := filepath.Join(base, "root")
	return executor.Config{Jobs: 2, ResumePath: filepath.Join(base, "resume"), Rebuild: rebuild.RebuildConfig{
		RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), BrootDir: filepath.Join(base, "host"), SysrootDir: filepath.Join(base, "sdk"),
		WorkDirBase: filepath.Join(base, "work"), PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journal"),
		PhaseProtocol: true, Repositories: []portage.RepoEntry{{Name: "test", Location: filepath.Join(base, "repo")}},
		PortageConfig: &portage.Config{MakeConf: map[string]string{"FEATURES": "test -userpriv -sandbox -network-sandbox"}},
	}}
}

func plan(t *testing.T, cfg executor.Config, api, version string) *resolve.ResolveResult {
	t.Helper()
	a, err := atom.Parse("app-misc/pms-retry-" + version)
	if err != nil {
		t.Fatal(err)
	}
	action := resolve.PkgAction{Atom: a, Action: "install", EAPI: api, Slot: "0", Repository: "test", RepositoryPath: cfg.Rebuild.Repositories[0].Location, MergeType: "source", Domain: resolve.DomainROOT, UseFlags: map[string]bool{"test": true}}
	if version == "2" {
		action.Action, action.InstalledVersion = "update", "1"
	}
	return &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{action}}
}

// The parent kills this process while the executor still owns every lock.
// The pipe is signalled after the real shell worker has returned.
func TestRetryChild(t *testing.T) {
	base := os.Getenv("ARISE_RETRY_TEST_ROOT")
	if base == "" {
		return
	}
	api, stop := os.Getenv("ARISE_RETRY_TEST_API"), os.Getenv("ARISE_RETRY_TEST_PHASE")
	cfg := fixture(base)
	ready := os.NewFile(3, "ready")
	stopAt := func(phase string, err error) {
		if err == nil && phase == stop {
			if _, err := ready.Write([]byte{1}); err != nil {
				panic(err)
			}
			_, _ = io.Copy(io.Discard, os.Stdin)
			panic("parent disconnected")
		}
	}
	cfg.Rebuild.OnPhaseEnd = stopAt
	cfg.OnActionStage = func(_, _ int, _ resolve.PkgAction, stage string) { stopAt(stage, nil) }
	if err := executor.Execute(t.Context(), plan(t, cfg, api, "2"), cfg); err != nil {
		t.Fatal(err)
	}
	t.Fatalf("missed %s", stop)
}

func interrupt(t *testing.T, base string, tc pmscheck.RetryCase, cfg executor.Config) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestRetryChild$")
	cmd.Env = append(os.Environ(), "ARISE_RETRY_TEST_ROOT="+base, "ARISE_RETRY_TEST_API="+tc.EAPI, "ARISE_RETRY_TEST_PHASE="+tc.StopAfter)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	cmd.ExtraFiles = []*os.File{write}
	err = cmd.Start()
	write.Close()
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := io.ReadFull(read, b[:]); err != nil {
		t.Fatalf("no signal: %v: %v\n%s", err, cmd.Wait(), output.String())
	}
	checkWriters(t, cfg, true)
	if err := cmd.Process.Kill(); err != nil {
		t.Error(err)
	}
	if err := cmd.Wait(); err == nil || ctx.Err() != nil {
		t.Fatalf("expected interrupted worker: %v %v", err, ctx.Err())
	}
	checkWriters(t, cfg, false)
}

func checkWriters(t *testing.T, cfg executor.Config, held bool) {
	t.Helper()
	r := cfg.Rebuild
	for _, p := range []string{r.RootDir, r.BrootDir, r.SysrootDir, filepath.Join(filepath.Dir(r.RootDir), "other")} {
		lock, err := oplock.TryAcquireVDB(filepath.Join(p, "var/db/pkg"))
		if err == nil {
			if e := lock.Release(); e != nil {
				t.Error(e)
			}
		}
		if held && filepath.Base(p) != "other" {
			if !errors.Is(err, oplock.ErrBusy) {
				t.Errorf("competing writer on %s: %v", p, err)
			}
		} else if err != nil {
			t.Errorf("independent writer on %s: %v", p, err)
		}
	}
}

func TestPMSInterruptedUpgrade(t *testing.T) {
	for _, tc := range pmscheck.RetryCases() {
		t.Run(tc.EAPI+"/"+tc.StopAfter, func(t *testing.T) {
			t.Parallel()
			checkInterruption(t, tc)
		})
	}
}

func TestInterruptedCommit(t *testing.T) {
	for _, tc := range pmscheck.RetryCases() {
		if tc.StopAfter != "pkg_postinst" {
			continue
		}
		for _, stage := range []string{"commit", "finalize", "missing-checkpoint"} {
			t.Run(tc.EAPI+"/"+stage, func(t *testing.T) {
				t.Parallel()
				c := tc
				c.StopAfter = stage
				checkInterruption(t, c)
			})
		}
	}
}

func checkInterruption(t *testing.T, tc pmscheck.RetryCase) {
	t.Helper()
	base := t.TempDir()
	cfg := fixture(base)
	r := cfg.Rebuild
	repo := r.Repositories[0].Location
	recipes := filepath.Join(repo, "app-misc/pms-retry")
	for _, dir := range []string{recipes, filepath.Join(repo, "eclass"), filepath.Join(r.RootDir, "var/tmp"), r.VdbDir, filepath.Join(r.BrootDir, "var/db/pkg"), filepath.Join(r.SysrootDir, "var/db/pkg"), filepath.Join(base, "other/var/db/pkg")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for version, body := range map[string]string{"1": tc.Previous, "2": tc.Incoming} {
		if err := os.WriteFile(filepath.Join(recipes, "pms-retry-"+version+".ebuild"), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	initial := cfg
	initial.ResumePath = ""
	if err := executor.Execute(t.Context(), plan(t, initial, tc.EAPI, "1"), initial); err != nil {
		t.Fatal(err)
	}
	if tc.StopAfter == "missing-checkpoint" {
		cfg.OnActionStage = func(_, _ int, _ resolve.PkgAction, stage string) {
			if stage == "sync" {
				if err := os.Remove(cfg.ResumePath); err != nil {
					t.Error(err)
				}
			}
		}
		if err := executor.Execute(t.Context(), plan(t, cfg, tc.EAPI, "2"), cfg); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected checkpoint failure, got %v", err)
		}
	} else {
		interrupt(t, base, tc, cfg)
	}
	trace := func(want []string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(r.RootDir, tc.TracePath))
		if err != nil || !slices.Equal(strings.Fields(string(data)), want) {
			t.Fatalf("trace %q want %v: %v", data, want, err)
		}
	}
	end := slices.Index(tc.Phases, tc.StopAfter) + 1
	if end == 0 {
		end = len(tc.Phases) - 1
	} // journal boundary, before postinst
	prefix := tc.Phases[:end]
	trace(prefix)
	if _, err := journal.RecoverActive(r.JournalDir, r.RootDir); err != nil {
		t.Fatal(err)
	}
	checkVersion := func(want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(r.RootDir, "usr/share/pms-retry/version"))
		if err != nil || string(data) != want+"\n" {
			t.Fatalf("payload %q want %q: %v", data, want, err)
		}
		for _, v := range []string{"1", "2"} {
			_, err := os.Stat(filepath.Join(r.VdbDir, "app-misc/pms-retry-"+v))
			if v == want && err != nil || v != want && !os.IsNotExist(err) {
				t.Fatalf("version %s unexpected: %v", v, err)
			}
		}
	}
	pending, _, digest, err := resolve.LoadResumeSnapshot(cfg.ResumePath)
	switch tc.StopAfter {
	case "missing-checkpoint":
		checkVersion("1")
		return
	case "commit", "finalize", "pkg_postinst":
		if tc.StopAfter == "commit" {
			checkVersion("1")
		} else {
			checkVersion("2")
		}
		if !errors.Is(err, resolve.ErrResumeFinalizing) || len(pending) != 0 {
			t.Fatalf("uncertain package offered for replay: %v %v", pending, err)
		}
		cfg.Resume = true
		if err := executor.Execute(t.Context(), plan(t, cfg, tc.EAPI, "2"), cfg); !errors.Is(err, resolve.ErrResumeFinalizing) {
			t.Fatalf("resume without digest: %v", err)
		}
		trace(prefix)
		return
	case "pkg_pretend":
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("early checkpoint: %v %v", pending, err)
		}
	default:
		if err != nil || !slices.Equal(pending, []string{"app-misc/pms-retry-2"}) {
			t.Fatalf("pending: %v %v", pending, err)
		}
		cfg.Resume, cfg.ResumeSHA256 = true, digest
	}
	checkVersion("1")
	if err := executor.Execute(t.Context(), plan(t, cfg, tc.EAPI, "2"), cfg); err != nil {
		t.Fatal(err)
	}
	checkVersion("2")
	trace(append(slices.Clone(prefix), tc.Phases...))
	if pending, err := resolve.LoadResume(cfg.ResumePath); err != nil || len(pending) != 0 {
		t.Fatalf("after retry: %v %v", pending, err)
	}
}
