package clean

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/oplock"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"golang.org/x/sys/unix"
)

type GitSummary struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Head    string `json:"head"`
	Before  int64  `json:"before_bytes"`
	After   int64  `json:"after_bytes"`
	Changed bool   `json:"changed"`
}

func cleanGit(ctx context.Context, o Options) (Report, error) {
	r := Report{Preview: !o.Apply}
	if len(o.Repositories) != 1 || o.Repositories[0] == "" {
		return r, errors.New("select one Git checkout with --repo")
	}
	path, err := filepath.Abs(o.Repositories[0])
	if err != nil {
		return r, err
	}
	if o.Apply {
		if filepath.Clean(o.Root) != "/" {
			return r, errors.New("repository cleanup is preview-only for mounted roots")
		}
		lock, err := oplock.TryAcquireVDBContext(ctx, o.VDB)
		if err != nil {
			return r, err
		}
		defer lock.Release()
		if _, err := o.checkIdle(); err != nil {
			return r, err
		}
	}
	repo, err := oplock.LockRepository(path)
	if err != nil {
		return r, err
	}
	defer repo.Close()
	g := &GitSummary{Path: path}
	if err := g.trim(ctx, o.Apply); err != nil {
		return r, err
	}
	r.Bytes = max(0, g.Before-g.After)
	r.Sections = []Section{{Kind: "git", Git: g, Items: []Item{}, Bytes: r.Bytes}}
	return r, nil
}

// Accept a single synchronized package mirror. Local-only refs, tags, a
// stash, linked worktrees, and other uses of the object store are unsafe.
func (g *GitSummary) checkRefs() error {
	repo, err := git.PlainOpen(g.Path)
	if err != nil {
		return err
	}
	ref, err := repo.Reference(plumbing.HEAD, false)
	if err != nil || ref.Type() != plumbing.SymbolicReference || !ref.Target().IsBranch() || ref.Target().Validate() != nil {
		return errors.New("clean git requires a checked-out branch")
	}
	if err := checkTrackingConfig(repo, ref.Target()); err != nil {
		return err
	}
	g.Branch = ref.Target().Short()
	head, err := repo.Head()
	if err != nil {
		return err
	}
	g.Head = head.Hash().String()
	upstream := plumbing.NewRemoteReferenceName("origin", g.Branch)
	tracking, err := repo.Reference(upstream, false)
	if err != nil || head.Hash() != tracking.Hash() {
		return errors.New("HEAD differs from its origin tracking ref. Preserve local commits before cleaning")
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return err
	}
	if _, err := commit.File("profiles/repo_name"); err != nil {
		return errors.New("clean git requires a Gentoo repository with profiles/repo_name")
	}
	return checkMirrorRefs(repo, ref.Target(), upstream, head.Hash())
}

func checkTrackingConfig(repo *git.Repository, name plumbing.ReferenceName) error {
	cfg, err := repo.Config()
	if err != nil {
		return err
	}
	branch := cfg.Branches[name.Short()]
	if cfg.Core.IsBare || cfg.Core.Worktree != "" || cfg.Remotes["origin"] == nil || branch == nil || branch.Remote != "origin" || branch.Merge != name {
		return errors.New("expected a package checkout tracking the same branch on origin")
	}
	return nil
}

func checkMirrorRefs(repo *git.Repository, branch, upstream plumbing.ReferenceName, head plumbing.Hash) error {
	refs, err := repo.References()
	if err != nil {
		return err
	}
	defer refs.Close()
	return refs.ForEach(func(r *plumbing.Reference) error {
		switch r.Name() {
		case plumbing.HEAD, branch, upstream:
			return nil
		case "refs/remotes/origin/HEAD":
			if r.Target() == upstream || r.Hash() == head {
				return nil
			}
		}
		return fmt.Errorf("preserve additional Git ref %q before trimming this repository", r.Name())
	})
}

var objectFile = regexp.MustCompile(`^objects/([a-f0-9]{2}/[a-f0-9]{38}|pack/(pack-[a-f0-9]{40}\.(pack|idx|rev|bitmap)|multi-pack-index)|info/(packs|commit-graph))$`)

type gitState struct {
	digest   string
	size     int64
	packs    int
	packSize int64
	loose    bool
}

func checkGitDirectory(name string) error {
	switch name {
	case ".", "objects", "refs", "logs", "info", "hooks", "branches":
		return nil
	}
	if strings.HasPrefix(name, "objects/") || strings.HasPrefix(name, "refs/") || strings.HasPrefix(name, "logs/") {
		return nil
	}
	return fmt.Errorf("unsupported Git state %q. Finish pending operations and check for linked worktrees", name)
}

func (s *gitState) recordObject(name string, info os.FileInfo, st *syscall.Stat_t) error {
	if st.Nlink != 1 {
		return fmt.Errorf("shared object file %q. Use a dedicated mirror", name)
	}
	s.size += st.Blocks * 512
	if strings.HasSuffix(name, ".pack") {
		s.packs++
		s.packSize = info.Size()
	}
	if !strings.HasPrefix(name, "objects/pack/") && !strings.HasPrefix(name, "objects/info/") {
		s.loose = true
	}
	return nil
}

// Snapshot metadata and the identity of every object file without reading
// gigabytes of packs. An unfamiliar repository layout fails closed.
func inspectGit(ctx context.Context, dir string) (gitState, error) {
	var s gitState
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		st := info.Sys().(*syscall.Stat_t)
		fmt.Fprintf(sum, "%q %d %d %d %d %d\n", name, st.Dev, st.Ino, info.Mode(), info.Size(), info.ModTime().UnixNano())
		if d.IsDir() {
			return checkGitDirectory(name)
		}
		if !info.Mode().IsRegular() || strings.HasSuffix(name, ".lock") {
			return fmt.Errorf("unsafe Git entry or active lock %q", name)
		}
		if objectFile.MatchString(name) {
			return s.recordObject(name, info, st)
		}

		switch name {
		case "HEAD", "COMMIT_EDITMSG", "config", "index", "description", "packed-refs", "shallow", "FETCH_HEAD", "ORIG_HEAD", "info/exclude", "info/refs":
		default:
			if !strings.HasPrefix(name, "hooks/") && !strings.HasPrefix(name, "logs/") && !strings.HasPrefix(name, "refs/") {
				return fmt.Errorf("unsupported Git metadata %q. Use a standalone idle mirror", name)
			}
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(sum, f)
		return err
	})
	s.digest = fmt.Sprintf("%x", sum.Sum(nil))
	return s, err
}

// Run Git's streaming pack and verification tools against synthetic metadata.
// Do not load the checkout's config, hooks, external filters, or maintenance.
func (g *GitSummary) git(ctx context.Context, stage string, source bool, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "--git-dir=" + stage, "--work-tree=" + g.Path}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	if source {
		cmd.Env = append(cmd.Env, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+strconv.Quote(filepath.Join(g.Path, ".git", "objects")), "GIT_INDEX_FILE="+filepath.Join(g.Path, ".git", "index"))
	}
	cmd.Dir = stage
	cmd.Stdin = strings.NewReader(g.Head + "\n")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s failed during isolated repository cleanup: %w", args[0], err)
	}
	return strings.TrimSpace(out.String()), nil
}

func (g *GitSummary) checkClean(ctx context.Context, stage string) error {
	status, err := g.git(ctx, stage, true, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if status != "" {
		return errors.New("checkout has local changes. Preserve them before trimming Git history")
	}
	return nil
}

func (g *GitSummary) trim(ctx context.Context, apply bool) error {
	dir := filepath.Join(g.Path, ".git")
	before, err := inspectGit(ctx, dir)
	if err != nil {
		return err
	}
	if err := g.checkRefs(); err != nil {
		return err
	}
	parent := ""
	if apply {
		parent = filepath.Dir(g.Path)
	}
	tmp, err := os.MkdirTemp(parent, ".arise-trim-")
	if err != nil {
		return err
	}
	preserve := false
	defer func() {
		if !preserve {
			os.RemoveAll(tmp)
		}
	}()
	stage := filepath.Join(tmp, "git")
	if err := g.initStage(stage); err != nil {
		return err
	}
	if err := g.estimate(ctx, dir, stage, before); err != nil {
		return err
	}
	if !apply || !g.Changed {
		return nil
	}
	if err := g.buildPack(ctx, stage); err != nil {
		return err
	}
	if err := g.prepare(dir, stage); err != nil {
		return err
	}
	after, err := inspectGit(ctx, stage)
	if err != nil {
		return err
	}
	g.After = after.size
	if err := unchangedGit(ctx, dir, before); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, dir, unix.AT_FDCWD, stage, unix.RENAME_EXCHANGE); err != nil {
		return err
	}
	preserve = true
	if err := syncGitPath(g.Path); err != nil {
		return fmt.Errorf("published shallow Git metadata, original retained at %q: %w", stage, err)
	}
	if err := unchangedGit(ctx, stage, before); err != nil {
		return fmt.Errorf("original metadata changed during publication, retained at %q: %w", stage, err)
	}
	return os.RemoveAll(tmp)
}

func unchangedGit(ctx context.Context, dir string, expected gitState) error {
	actual, err := inspectGit(ctx, dir)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.New("Git repository changed during cleanup")
	}
	return ctx.Err()
}

func syncGitPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (g *GitSummary) prepare(dir, stage string) error {
	if err := preserveMetadata(dir, stage); err != nil {
		return err
	}
	if err := g.writeRefs(stage); err != nil {
		return err
	}
	return syncGitStage(dir, stage)
}

func preserveMetadata(dir, stage string) error {
	for _, name := range []string{"COMMIT_EDITMSG", "config", "index", "description", "info/exclude", "refs/remotes/origin/HEAD"} {
		if err := linkMetadata(dir, stage, name); err != nil {
			return err
		}
	}
	hooks, err := os.ReadDir(filepath.Join(dir, "hooks"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, hook := range hooks {
		if err := linkMetadata(dir, stage, "hooks/"+hook.Name()); err != nil {
			return err
		}
	}
	return nil
}

func (g *GitSummary) writeRefs(stage string) error {
	for _, ref := range []string{"refs/heads/" + g.Branch, "refs/remotes/origin/" + g.Branch} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(stage, ref)), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, ref), []byte(g.Head+"\n"), 0644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "HEAD"), []byte("ref: refs/heads/"+g.Branch+"\n"), 0644); err != nil {
		return err
	}
	return nil
}

func syncGitStage(dir, stage string) error {
	original, err := os.Stat(dir)
	if err != nil {
		return err
	}
	st := original.Sys().(*syscall.Stat_t)
	return filepath.WalkDir(stage, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink > 1 {
			return nil
		}
		if os.Geteuid() == 0 {
			if err := os.Chown(path, int(st.Uid), int(st.Gid)); err != nil {
				return err
			}
		}
		if path == stage {
			if err := os.Chmod(path, original.Mode().Perm()); err != nil {
				return err
			}
		}
		return syncGitPath(path)
	})
}

func linkMetadata(dir, stage, name string) error {
	src, dest := filepath.Join(dir, name), filepath.Join(stage, name)
	if _, err := os.Lstat(src); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return os.Link(src, dest)
}

func (g *GitSummary) initStage(stage string) error {
	for _, name := range []string{"refs/heads", "refs/remotes/origin", "objects/pack"} {
		if err := os.MkdirAll(filepath.Join(stage, name), 0755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "HEAD"), []byte(g.Head+"\n"), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "shallow"), []byte(g.Head+"\n"), 0644); err != nil {
		return err
	}
	return nil
}

func (g *GitSummary) estimate(ctx context.Context, dir, stage string, before gitState) error {
	if err := g.checkClean(ctx, stage); err != nil {
		return err
	}
	size, err := g.git(ctx, stage, true, "rev-list", "--disk-usage", "--objects", g.Head)
	if err != nil {
		return err
	}
	g.After, err = strconv.ParseInt(size, 10, 64)
	if err != nil {
		return err
	}
	g.Before = before.size

	shallow, err := os.ReadFile(filepath.Join(dir, "shallow"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// A single pack adds a 12-byte header and a 20-byte trailer.
	if string(shallow) == g.Head+"\n" && !before.loose && before.packs == 1 && before.packSize == g.After+32 {
		g.After = g.Before
		return nil
	}
	g.Changed = true
	return nil
}

func (g *GitSummary) buildPack(ctx context.Context, stage string) error {
	// Keep the active object store read-only, even for Git's temporary files.
	if _, err := g.git(ctx, stage, true, "pack-objects", "--revs", "--quiet", "--threads=1", "--window=0", filepath.Join(stage, "objects/pack/pack")); err != nil {
		return err
	}
	if _, err := g.git(ctx, stage, false, "fsck", "--full", "--no-reflogs"); err != nil {
		return err
	}
	if err := g.checkClean(ctx, stage); err != nil {
		return err
	}
	return nil
}
