package githistory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func gitCommand(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()
	c := exec.CommandContext(t.Context(), "git", args...)
	c.Dir = dir
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.org"}
	return c
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitCommand(t, dir, args...).CombinedOutput()
	if err != nil {
		t.Fatal(args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func shallowFixture(t *testing.T) (string, string, []string) {
	t.Helper()
	remote := t.TempDir()
	gitRun(t, remote, "init", "-q", "-b", "stable")
	var ids []string
	for i := 0; i < 4; i++ {
		if err := os.WriteFile(filepath.Join(remote, "common"), []byte("unchanged"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(remote, "version"), []byte(fmt.Sprint(i)), 0644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, remote, "add", "-A")
		gitRun(t, remote, "commit", "-qm", fmt.Sprint(i))
		ids = append(ids, gitRun(t, remote, "rev-parse", "HEAD"))
	}
	local := t.TempDir()
	gitRun(t, local, "clone", "-q", "--depth=1", "file://"+remote, ".")
	return local, remote, ids
}

func TestFetchHTTPS(t *testing.T) {
	local, remote, ids := shallowFixture(t)
	// The server has already moved on. The client must ask for its own pin.
	gitRun(t, remote, "commit", "--allow-empty", "-qm", "later")
	gitRun(t, remote, "config", "uploadpack.allowReachableSHA1InWant", "true")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		args := []string{"upload-pack", "--stateless-rpc"}
		var input []byte
		switch r.URL.Path {
		case "/repo/info/refs":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			fmt.Fprint(w, "001e# service=git-upload-pack\n0000")
			args = append(args, "--advertise-refs")
		case "/repo/git-upload-pack":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			input, _ = io.ReadAll(r.Body)
			for _, part := range []string{"want " + ids[3], "have " + ids[3], "shallow " + ids[3], "deepen 3\n"} {
				if !bytes.Contains(input, []byte(part)) {
					t.Errorf("missing %q in %q", part, input)
				}
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		cmd := gitCommand(t, remote, append(args, ".")...)
		cmd.Stdin = bytes.NewReader(input)
		cmd.Stdout = w
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	gitRun(t, local, "remote", "set-url", "origin", server.URL+"/repo")
	search := Search{Limit: 3}
	var seen []string
	err := search.Walk(t.Context(), local, &FetchOptions{client: server.Client()}, func(r Revision) (bool, error) {
		seen = append(seen, r.Commit)
		for name, want := range map[string]string{"common": "unchanged", "version": fmt.Sprint(4 - len(seen))} {
			b, err := r.read(name)
			if err != nil || string(b) != want {
				return false, fmt.Errorf("%s %q %v", name, b, err)
			}
		}
		return false, nil
	})
	if err != nil || !slices.Equal(seen, []string{ids[3], ids[2], ids[1]}) || search.Stop != "commit-limit" || search.Fetch == nil || search.Fetch.Bytes == 0 {
		t.Fatal(err, seen, search)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	if gitRun(t, local, "rev-list", "--count", "HEAD") != "1" || gitRun(t, local, "rev-parse", "HEAD") != ids[3] || gitCommand(t, local, "cat-file", "-e", ids[2]).Run() == nil {
		t.Fatal("history was written to the active repository")
	}
}

func TestFetchErrors(t *testing.T) {
	local, _, _ := shallowFixture(t)
	visit := func(Revision) (bool, error) { return false, nil }
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	for _, u := range []string{"https://secret@host/test", "http://host/secret", "ssh://host/secret", "https://host/git?token=secret", "file://secret/tmp", "ext::secret"} {
		search := Search{Limit: 5}
		err := search.Walk(t.Context(), local, &FetchOptions{URL: u}, visit)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	search := Search{Limit: 5}
	err := search.Walk(ctx, local, &FetchOptions{URL: server.URL, client: server.Client()}, visit)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}
