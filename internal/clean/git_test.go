package clean

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/githistory"
	"github.com/airencracken/arise/internal/oplock"
	reposync "github.com/airencracken/arise/internal/sync"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.org"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func gitOptions(t *testing.T) (Options, string, string) {
	t.Helper()
	o := fixture(t)
	o.Target = "git"
	o.Apply = true
	o.Root = "/"
	upstream := o.Repositories[0]
	runGit(t, upstream, "init", "-q", "-b", "stable")
	put(t, upstream+"/profiles/repo_name", "test\n")
	put(t, upstream+"/retired", strings.Repeat("old\n", 25000))
	runGit(t, upstream, "add", "-A")
	runGit(t, upstream, "commit", "-qm", "first")
	old := runGit(t, upstream, "rev-parse", "HEAD")
	runGit(t, upstream, "rm", "retired")
	runGit(t, upstream, "commit", "-qm", "next")
	path := filepath.Join(filepath.Dir(upstream), "active repo")
	runGit(t, upstream, "clone", "-q", "--no-local", upstream, path)
	o.Repositories = []string{path}
	return o, path, old
}

func TestCleanGitRoundTrip(t *testing.T) {
	o, path, old := gitOptions(t)
	head := runGit(t, path, "rev-parse", "HEAD")
	put(t, path+"/.git/hooks/pre-commit", "preserve me")
	before, err := inspectGit(t.Context(), path+"/.git")
	if err != nil {
		t.Fatal(err)
	}
	o.Apply = false
	p, err := Run(t.Context(), o, time.Now())
	if err != nil || !p.Preview || p.Sections[0].Git.Head != head || !p.Sections[0].Git.Changed {
		t.Fatal(p, err)
	}
	if err := unchangedGit(t.Context(), path+"/.git", before); err != nil {
		t.Fatal(err)
	}
	o.Apply = true
	r, err := Run(t.Context(), o, time.Now())
	if err != nil || r.Preview || !r.Sections[0].Git.Changed {
		t.Fatal(r, err)
	}
	if runGit(t, path, "rev-parse", "HEAD") != head || runGit(t, path, "rev-list", "--count", "HEAD") != "1" || runGit(t, path, "status", "--porcelain") != "" || runGit(t, path, "branch", "--show-current") != "stable" || runGit(t, path, "rev-parse", "@{u}") != head {
		t.Fatal("wrong retained state")
	}
	runGit(t, path, "fsck", "--full")
	if data, err := os.ReadFile(path + "/.git/hooks/pre-commit"); err != nil || string(data) != "preserve me" {
		t.Fatal(err)
	}
	search := githistory.Search{Limit: 10}
	var commits []string
	err = search.Walk(t.Context(), path, &githistory.FetchOptions{}, func(r githistory.Revision) (bool, error) {
		commits = append(commits, r.Commit)
		return false, nil
	})
	if err != nil || len(commits) != 2 || commits[1] != old || search.Fetch == nil || search.Fetch.Anchor != head {
		t.Fatal(search, commits, err)
	}
	if r, err := Run(t.Context(), o, time.Now()); err != nil || r.Sections[0].Git.Changed || r.Bytes != 0 {
		t.Fatal("repeat", r, err)
	}
	upstream := runGit(t, path, "remote", "get-url", "origin")
	put(t, upstream+"/profiles/categories", "app-test\n")
	runGit(t, upstream, "add", "profiles/categories")
	runGit(t, upstream, "commit", "-qm", "next update")
	if err := reposync.Sync(t.Context(), reposync.SyncConfig{TargetDir: path, RepoURL: upstream, Depth: 1}); err != nil {
		t.Fatal(err)
	}
	if runGit(t, path, "rev-parse", "HEAD") != runGit(t, upstream, "rev-parse", "HEAD") {
		t.Fatal("sync did not advance the trimmed branch")
	}
}

func TestCleanGitVerificationFailurePreservesOriginal(t *testing.T) {
	o, path, _ := gitOptions(t)
	before, err := inspectGit(t.Context(), path+"/.git")
	if err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(real, dir+"/real-git"); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nfor arg do\n if [ \"$arg\" = fsck ]; then exit 7; fi\ndone\nexec real-git \"$@\"\n"
	if err := os.WriteFile(dir+"/git", []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if _, err := Run(t.Context(), o, time.Now()); err == nil || !strings.Contains(err.Error(), "fsck") {
		t.Fatal(err)
	}
	if err := unchangedGit(t.Context(), path+"/.git", before); err != nil {
		t.Fatal(err)
	}
}

func TestCleanGitRefusals(t *testing.T) {
	for name, change := range map[string]func(*testing.T, string){
		"edits":     func(t *testing.T, p string) { put(t, p+"/profiles/repo_name", "modified") },
		"untracked": func(t *testing.T, p string) { put(t, p+"/notes", "untracked") },
		"branch":    func(t *testing.T, p string) { runGit(t, p, "branch", "other", "HEAD^") },
		"stash":     func(t *testing.T, p string) { put(t, p+"/profiles/repo_name", "edit"); runGit(t, p, "stash") },
		"detached":  func(t *testing.T, p string) { runGit(t, p, "checkout", "--detach", "-q") },
		"unpushed":  func(t *testing.T, p string) { runGit(t, p, "commit", "-qm", "mine", "--allow-empty") },
		"lock":      func(t *testing.T, p string) { put(t, p+"/.git/index.lock", "") },
		"alternate": func(t *testing.T, p string) { put(t, p+"/.git/objects/info/alternates", "/missing") },
		"linked": func(t *testing.T, p string) {
			runGit(t, p, "worktree", "add", "--detach", "-q", filepath.Join(t.TempDir(), "other"))
		},
		"busy": func(t *testing.T, p string) {
			lock, err := oplock.LockRepository(p)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { lock.Close() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			o, path, _ := gitOptions(t)
			change(t, path)
			if _, err := Run(t.Context(), o, time.Now()); err == nil {
				t.Fatal("cleaned unsafe checkout")
			}
			if _, err := os.Stat(path + "/.git/shallow"); !os.IsNotExist(err) {
				t.Fatal("changed repository", err)
			}
		})
	}
}

func TestCleanGitAlreadyShallowWithStaleObjects(t *testing.T) {
	o, path, old := gitOptions(t)
	head := runGit(t, path, "rev-parse", "HEAD")
	put(t, path+"/.git/shallow", head+"\n"+old+"\n")
	if runGit(t, path, "rev-list", "--count", "HEAD") != "1" {
		t.Fatal("expected a shallow checkout with stale history")
	}
	r, err := Run(t.Context(), o, time.Now())
	if err != nil || !r.Sections[0].Git.Changed {
		t.Fatal(r, err)
	}
	if data, err := os.ReadFile(path + "/.git/shallow"); err != nil || string(data) != head+"\n" {
		t.Fatal("stale shallow boundaries", err, string(data))
	}
	if out := runGit(t, path, "fsck", "--full", "--unreachable"); out != "" {
		t.Fatal(out)
	}
}

func TestCleanGitRevalidation(t *testing.T) {
	o, path, _ := gitOptions(t)
	before, err := inspectGit(t.Context(), path+"/.git")
	if err != nil {
		t.Fatal(err)
	}
	put(t, path+"/.git/description", "different")
	if err := unchangedGit(t.Context(), path+"/.git", before); err == nil {
		t.Fatal("missed concurrent change")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, o, time.Now()); err == nil {
		t.Fatal("ignored cancellation")
	}
}
