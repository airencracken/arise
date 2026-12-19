// Package githistory inspects pinned local Git trees without checking out,
// fetching, or executing repository contents.
package githistory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

type Search struct {
	Head    string `json:"head"`
	Limit   int    `json:"commit_limit"`
	Visited int    `json:"commits_examined"`
	Shallow bool   `json:"shallow"`
	Stop    string `json:"stop"`
}

type Revision struct {
	Commit string
	tree   *object.Tree
	repo   *git.Repository
}

// Walk visits HEAD first. Never walk through a shallow boundary even if
// another local branch happens to have objects beyond it.
func (s *Search) Walk(ctx context.Context, path string, visit func(Revision) (bool, error)) error {
	*s = Search{Limit: s.Limit}
	if s.Limit < 1 {
		return errors.New("positive commit limit required")
	}
	repo, err := git.PlainOpenWithOptions(path, &git.PlainOpenOptions{EnableDotGitCommonDir: true})
	if err != nil {
		return fmt.Errorf("open local Git repository: %w", err)
	}
	head, err := repo.Head()
	if err != nil {
		return err
	}
	id := head.Hash()
	s.Head = id.String()
	boundary, err := repo.Storer.Shallow()
	if err != nil {
		return err
	}
	s.Shallow = len(boundary) > 0
	for s.Visited < s.Limit {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, err := repo.CommitObject(id)
		if err != nil {
			return fmt.Errorf("read commit %s: %w", id, err)
		}
		tree, err := c.Tree()
		if err != nil {
			return err
		}
		s.Visited++
		done, err := visit(Revision{Commit: id.String(), tree: tree, repo: repo})
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if done {
			s.Stop = "found"
			break
		}
		if slices.Contains(boundary, id) {
			s.Stop = "shallow"
			break
		}
		if len(c.ParentHashes) == 0 {
			s.Stop = "root"
			break
		}
		id = c.ParentHashes[0]
	}
	if s.Stop == "" {
		s.Stop = "commit-limit"
	}
	current, err := repo.Head()
	if err != nil {
		return err
	}
	if current.Hash() != head.Hash() {
		return errors.New("repository HEAD changed during the preview")
	}
	return ctx.Err()
}

func (r Revision) directory(path string) (plumbing.Hash, error) {
	entry, err := r.tree.FindEntry(path)
	if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
		return plumbing.ZeroHash, nil
	}
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if entry.Mode != filemode.Dir {
		return plumbing.ZeroHash, fmt.Errorf("%s is not a tree", path)
	}
	return entry.Hash, nil
}

// SnapshotKey skips commits that cannot change a recipe's inputs. Profile
// policy always comes from today's configuration, even for older commits.
func (r Revision) SnapshotKey(target *atom.Atom) (string, error) {
	var b strings.Builder
	for _, path := range []string{target.CP(), "metadata/md5-cache/" + target.Category, "eclass", "profiles"} {
		id, err := r.directory(path)
		if err != nil {
			return "", err
		}
		b.WriteString(id.String())
		if path == target.CP() && id.IsZero() {
			break
		}
	}
	return b.String(), nil
}

func (r Revision) Versions(target *atom.Atom) ([]*atom.Version, error) {
	id, err := r.directory(target.CP())
	if err != nil || id.IsZero() {
		return nil, err
	}
	pkg, err := r.repo.TreeObject(id)
	if err != nil {
		return nil, err
	}
	var versions []*atom.Version
	for _, entry := range pkg.Entries {
		name, ok := strings.CutPrefix(entry.Name, target.Package+"-")
		if !ok {
			continue
		}
		raw, ok := strings.CutSuffix(name, ".ebuild")
		if !ok {
			continue
		}
		if v, err := atom.ParseVersion(raw); err == nil {
			versions = append(versions, v)
		}
	}
	slices.SortFunc(versions, func(a, b *atom.Version) int { return b.Compare(a) })
	return versions, nil
}

const maxBlob = 4 << 20

func (r Revision) read(path string) ([]byte, error) {
	entry, err := r.tree.FindEntry(path)
	if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
		return nil, fmt.Errorf("%s: %w", path, os.ErrNotExist)
	}
	if err != nil {
		return nil, err
	}
	if entry.Mode != filemode.Regular && entry.Mode != filemode.Executable {
		return nil, fmt.Errorf("%s must be a regular blob", path)
	}
	blob, err := r.repo.BlobObject(entry.Hash)
	if err != nil {
		return nil, err
	}
	if blob.Size < 0 || blob.Size > maxBlob {
		return nil, fmt.Errorf("%s exceeds metadata size limit", path)
	}
	f, err := blob.Reader()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBlob+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != blob.Size {
		return nil, fmt.Errorf("invalid size for %s", path)
	}
	return data, nil
}
