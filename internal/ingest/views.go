package ingest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var viewID = regexp.MustCompile("^[0-9a-f]{24}$")
var viewFile = regexp.MustCompile(`^(DISCARD|[0-9]+\.vlog|\.complete)$`)

func tempViewRoot() string {
	return filepath.Join(os.TempDir(), "arise-badger-readonly-"+strconv.Itoa(os.Geteuid()))
}

// ViewRoots includes both the usual location and the fallback for read-only homes.
func ViewRoots() []string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return []string{filepath.Join(base, "arise", "badger-readonly"), tempViewRoot()}
}

// A home directory can become read-only after a view has been published.
// Badger opens DISCARD read/write even for readers and can terminate the
// process if that fails. Probe the private copy before handing it to Badger.
func checkCachedView(target string) error {
	marker, err := os.Lstat(filepath.Join(target, ".complete"))
	if err != nil {
		return err
	}
	if !marker.Mode().IsRegular() {
		return fmt.Errorf("invalid cache marker in %q", target)
	}
	f, err := os.OpenFile(filepath.Join(target, "DISCARD"), os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("unusable cached DISCARD: %w", err)
	}
	return f.Close()
}

// locateView returns a completed view or a private staging directory for
// creating it. Only fall back before starting a potentially large copy.
func locateView(id string) (string, string, error) {
	var failures []error
	for _, root := range ViewRoots() {
		target := filepath.Join(root, id)
		temporary, err := stageView(root, target)
		if err == nil {
			return target, temporary, nil
		}
		failures = append(failures, err)
	}
	return "", "", fmt.Errorf("prepare index cache: %w", errors.Join(failures...))
}

func stageView(root, target string) (string, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	for _, dir := range []string{root, target} {
		info, err := os.Lstat(dir)
		if dir == target && os.IsNotExist(err) {
			return os.MkdirTemp(root, ".build-")
		}
		if err != nil {
			return "", err
		}
		if !privateDir(info) {
			return "", fmt.Errorf("unsafe index cache %q", dir)
		}
	}
	return "", checkCachedView(target)
}

type View struct {
	Path    string
	Bytes   int64
	Removed bool
}

// InspectViews considers only complete, private, disposable Badger value-log
// copies. Badger holds a shared flock on ValueDir for the lifetime of a reader.
func InspectViews(ctx context.Context, root string, before time.Time, keep int, apply bool) ([]View, error) {
	return inspectViews(ctx, root, before, keep, apply, "")
}

func inspectViews(ctx context.Context, root string, before time.Time, keep int, apply bool, current string) ([]View, error) {
	st, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !privateDir(st) {
		return nil, fmt.Errorf("unsafe index cache %q", root)
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	dir, err := tree.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	// Do no per-entry work on the normal publication path. On overflow,
	// trim in batches, never removing the copy we just published.
	if current != "" && len(entries) <= 32 {
		return nil, nil
	}
	var candidates []os.FileInfo
	for _, entry := range entries {
		if !entry.IsDir() || !viewID.MatchString(entry.Name()) || entry.Name() == current {
			continue
		}
		info, err := tree.Lstat(entry.Name())
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if privateDir(info) {
			candidates = append(candidates, info)
		}
	}
	slices.SortFunc(candidates, func(a, b os.FileInfo) int {
		if c := b.ModTime().Compare(a.ModTime()); c != 0 {
			return c
		}
		return strings.Compare(a.Name(), b.Name())
	})
	var rows []View
	for i, info := range candidates {
		if err := ctx.Err(); err != nil {
			return rows, err
		}
		if i < keep || !info.ModTime().Before(before) {
			continue
		}
		view, err := inspectView(tree, info, before, apply)
		if err != nil && !os.IsNotExist(err) {
			return rows, err
		}
		if view.Path != "" {
			rows = append(rows, view)
		}
	}
	return rows, nil
}

func privateDir(info os.FileInfo) bool {
	return info.IsDir() && info.Mode().Perm()&0077 == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

func inspectView(parent *os.Root, info os.FileInfo, before time.Time, apply bool) (View, error) {
	name := info.Name()
	var empty View
	f, err := parent.OpenFile(name, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return empty, nil
		}
		return empty, err
	}
	locked, err := f.Stat()
	if err != nil || !os.SameFile(info, locked) || !privateDir(locked) || !locked.ModTime().Before(before) {
		return empty, err
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return empty, err
	}
	defer child.Close()
	if actual, err := child.Stat("."); err != nil || !os.SameFile(actual, locked) {
		return empty, err
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return empty, err
	}
	complete := false
	var size int64
	for _, entry := range entries {
		if !viewFile.MatchString(entry.Name()) {
			return empty, nil
		}
		file, err := child.Lstat(entry.Name())
		if err != nil {
			return empty, err
		}
		st := file.Sys().(*syscall.Stat_t)
		if !file.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || !file.ModTime().Before(before) {
			return empty, nil
		}
		if entry.Name() == ".complete" {
			complete = file.Size() == 0
		}
		size += st.Blocks * 512
	}
	if !complete {
		return empty, nil
	}
	row := View{Path: filepath.Join(parent.Name(), name), Bytes: size}
	if apply {
		if err := child.Remove(".complete"); err != nil {
			return empty, err
		}
		for _, entry := range entries {
			if entry.Name() != ".complete" {
				if err := child.Remove(entry.Name()); err != nil {
					return empty, err
				}
			}
		}
		if same, err := parent.Lstat(name); err != nil || !os.SameFile(same, locked) {
			return empty, fmt.Errorf("index view changed: %s", name)
		}
		if err := parent.Remove(name); err != nil {
			return empty, err
		}
		row.Removed = true
	}
	return row, nil
}

// Bridge the gap between locating a completed copy and Badger taking its
// own shared directory lock. Retry if a concurrent trim won that race.
func pinView(path string) (*os.File, error) {
	for range 3 {
		dir, err := prepareReadOnlyValueDir(path)
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(dir, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, unix.EWOULDBLOCK) {
				continue
			}
			return nil, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		current, err := os.Lstat(dir)
		if err == nil && os.SameFile(st, current) {
			marker, err := os.Lstat(filepath.Join(dir, ".complete"))
			if err == nil && marker.Mode().IsRegular() {
				return f, nil
			}
		}
		f.Close()
	}
	return nil, fmt.Errorf("index view changed during open")
}
