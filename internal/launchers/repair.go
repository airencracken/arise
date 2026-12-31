package launchers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/vdb"
)

type Action struct {
	Package string `json:"package"`
	Path    string `json:"path"`
	Target  string `json:"link_target,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Mtime   int64  `json:"mtime"`
	data    []byte
}

type Plan struct {
	Schema      int           `json:"schema"`
	Operation   string        `json:"operation"`
	Root        string        `json:"root"`
	Source      string        `json:"from_root,omitempty"`
	Directories []DirectoryID `json:"target_directories,omitempty"`
	Actions     []Action      `json:"actions"`
	Blocked     []string      `json:"blocked,omitempty"`
	Digest      string        `json:"plan_sha256,omitempty"`
	Restored    int           `json:"restored,omitempty"`
}

func Build(tree *os.Root, source string, pkgs []vdb.Package) (Plan, error) {
	entries := inventory(pkgs)
	if len(entries) == 0 {
		return Plan{}, fmt.Errorf("no Python or Portage launchers recorded in the installed database")
	}
	if err := checkOwners(tree, pkgs, entries); err != nil {
		return Plan{}, err
	}
	return buildPlan(tree, source, "rescue-launchers", entries)
}

func buildPlan(tree *os.Root, source, operation string, entries map[string]record) (Plan, error) {
	p := Plan{Schema: 1, Operation: operation, Root: tree.Name(), Source: source, Actions: []Action{}}
	var donor *os.Root
	if source != "" {
		var err error
		donor, err = os.OpenRoot(source)
		if err != nil {
			return p, err
		}
		defer donor.Close()
	}
	remaining := 64 << 20
	for _, issue := range inspect(tree, entries) {
		r := entries[issue.Path]
		if !issue.missing {
			p.Blocked = append(p.Blocked, issue.Problem+". Existing paths are never replaced")
			continue
		}
		a, err := prepare(tree, donor, r, entries)
		if err != nil {
			p.Blocked = append(p.Blocked, fmt.Sprintf("%s %s: %v", r.owner, r.Path, err))
			continue
		}
		remaining -= len(a.data)
		if remaining < 0 {
			return Plan{}, fmt.Errorf("launcher repair exceeds 64 MiB")
		}
		p.Actions = append(p.Actions, a)
	}
	// Install programs before their aliases. The per-slot python link
	// points at python3, which itself points at the versioned executable.
	slices.SortStableFunc(p.Actions, func(a, b Action) int { return a.order() - b.order() })
	if len(p.Blocked) == 0 && len(p.Actions) > 0 {
		ids, err := targetDirectories(tree, p.Actions)
		if err != nil {
			return p, err
		}
		p.Directories = ids
		b, err := json.Marshal(p)
		if err != nil {
			return p, err
		}
		p.Digest = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	return p, nil
}

func (a Action) order() int {
	switch a.Target {
	case "":
		return 0
	case "python3":
		return 2
	default:
		return 1
	}
}

func prepare(tree, donor *os.Root, r record, entries map[string]record) (Action, error) {
	a := Action{Package: r.owner, Path: r.Path, Mtime: r.Mtime}
	if err := checkParents(tree, r.Path); err != nil {
		return a, err
	}
	if r.Type == "sym" {
		dest, ok := linkDestination(r)
		if !ok || entries[dest].owner == "" {
			return a, fmt.Errorf("unrecognized link or unrecorded destination")
		}
		a.Target = r.LinkTarget
		return a, nil
	}
	if r.Type != "obj" || !contents.ValidDigest(r.MD5) {
		return a, fmt.Errorf("missing installed file checksum")
	}
	if donor == nil {
		return a, fmt.Errorf("supply a trusted matching backup with --from-root DIR")
	}
	if err := checkParents(donor, r.Path); err != nil {
		return a, fmt.Errorf("backup: %w", err)
	}
	data, err := readProgram(donor, r)
	if err != nil {
		return a, fmt.Errorf("backup: %w", err)
	}
	a.data = data
	a.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	return a, nil
}

// Refuse redirected parents even if they point somewhere inside the root.
func checkParents(tree *os.Root, path string) error {
	for dir := filepath.Dir(strings.TrimPrefix(path, "/")); dir != "."; dir = filepath.Dir(dir) {
		info, err := tree.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected a physical directory at /%s", dir)
		}
	}
	return nil
}

// Restore derives the entire approved action list again while the caller
// holds the VDB lock. It only publishes files that were absent on entry.
// A crash between publications leaves complete files and permits a fresh plan.
func Restore(ctx context.Context, tree *os.Root, source string, pkgs []vdb.Package, approved string) (p Plan, err error) {
	p, err = Build(tree, source, pkgs)
	if err != nil {
		return p, err
	}
	return restorePlan(ctx, tree, p, inventory(pkgs), approved)
}

func restorePlan(ctx context.Context, tree *os.Root, p Plan, entries map[string]record, approved string) (out Plan, err error) {
	if p.Digest == "" || approved != p.Digest {
		return p, fmt.Errorf("repair plan or target changed, or the plan is incomplete. Check the mounted filesystems and preview again before approving")
	}
	var staged []string
	defer func() {
		for _, name := range staged {
			err = errors.Join(err, tree.Remove(name))
		}
	}()
	for _, a := range p.Actions {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		name, err := stage(tree, a)
		if err != nil {
			return p, err
		}
		staged = append(staged, name)
	}
	current, err := targetDirectories(tree, p.Actions)
	if err != nil {
		return p, err
	}
	if !slices.Equal(current, p.Directories) {
		return p, fmt.Errorf("target directories changed while staging. Check mounts and preview again")
	}
	// Keep the staging links until verification succeeds. On failure, undo
	// only our own publications, never an intervening replacement.
	defer func() {
		if err == nil {
			return
		}
		for i := p.Restored - 1; i >= 0; i-- {
			name := strings.TrimPrefix(p.Actions[i].Path, "/")
			st, stErr := tree.Lstat(staged[i])
			installed, readErr := tree.Lstat(name)
			if stErr != nil || readErr != nil || !os.SameFile(st, installed) {
				err = errors.Join(err, fmt.Errorf("cannot safely undo %q. Inspect it before retrying", name))
				continue
			}
			if undo := tree.Remove(name); undo != nil {
				err = errors.Join(err, undo)
				continue
			}
			out.Restored--
			if dir, e := tree.Open(filepath.Dir(name)); e != nil {
				err = errors.Join(err, e)
			} else {
				err = errors.Join(err, dir.Sync(), dir.Close())
			}
		}
	}()
	for i, a := range p.Actions {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if err := checkParents(tree, a.Path); err != nil {
			return p, err
		}
		name := strings.TrimPrefix(a.Path, "/")
		if err := tree.Link(staged[i], name); err != nil {
			return p, err
		}
		p.Restored++
		dir, err := tree.Open(filepath.Dir(name))
		if err != nil {
			return p, err
		}
		if err = errors.Join(dir.Sync(), dir.Close()); err != nil {
			return p, err
		}
	}
	if issues := inspect(tree, entries); len(issues) > 0 {
		return p, fmt.Errorf("launcher verification failed: %s", issues[0].Problem)
	}
	return p, nil
}

func stage(tree *os.Root, a Action) (string, error) {
	dir := filepath.Dir(strings.TrimPrefix(a.Path, "/"))
	name := filepath.Join(dir, ".arise-launcher-"+rand.Text())
	if a.Target != "" {
		return name, tree.Symlink(a.Target, name)
	}
	file, err := tree.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = file.Write(a.data)
	if err == nil {
		err = file.Chmod(0755)
	}
	if err == nil {
		t := time.Unix(a.Mtime, 0)
		err = tree.Chtimes(name, t, t)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return "", errors.Join(err, tree.Remove(name))
	}
	return name, nil
}
