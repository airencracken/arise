// Package worklease distinguishes abandoned scratch directories from live
// jobs and deliberately retained build failures. Never infer ownership from
// a directory name or the age of a log.
package worklease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const failedPrefix = ".arise-failed-"
const prefix = ".arise-work-"

type Lease struct{ f *os.File }
type identity struct {
	Name          string
	Device, Inode uint64
}
type Finding struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Bytes     int64  `json:"bytes"`
	Allocated int64  `json:"-"`
}

func Track(dir string) (*Lease, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a scratch directory: %s", dir)
	}
	stat := info.Sys().(*syscall.Stat_t)
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dir), prefix+filepath.Base(dir)), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	lease := &Lease{f}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
		err = json.NewEncoder(f).Encode(identity{filepath.Base(dir), uint64(stat.Dev), stat.Ino})
	}
	if err != nil {
		lease.Close()
		return nil, err
	}
	return lease, nil
}

func (l *Lease) Close() { _ = os.Remove(l.f.Name()); _ = l.f.Close() }

// RetainFailed transfers a still-locked marker to a separate namespace.
// Old cleaners and ordinary abandoned-work sweeps cannot select it.
func (l *Lease) RetainFailed() error {
	path := l.f.Name()
	dst := filepath.Join(filepath.Dir(path), failedPrefix+strings.TrimPrefix(filepath.Base(path), prefix))
	if err := unix.Futimes(int(l.f.Fd()), nil); err != nil {
		l.Close()
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE); err != nil {
		l.Close()
		return err
	}
	return l.f.Close()
}

func Inspect(ctx context.Context, base string, clean bool, now time.Time) ([]Finding, error) {
	return InspectBefore(ctx, base, clean, now.Add(-24*time.Hour))
}

// InspectBefore supports longer retention periods for tracked work.
func InspectBefore(ctx context.Context, base string, clean bool, before time.Time) ([]Finding, error) {
	return inspectBefore(ctx, base, clean, before, prefix)
}

func InspectFailedBefore(ctx context.Context, base string, clean bool, before time.Time) ([]Finding, error) {
	return inspectBefore(ctx, base, clean, before, failedPrefix)
}

func inspectBefore(ctx context.Context, base string, clean bool, before time.Time, markerPrefix string) ([]Finding, error) {
	tree, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	info, err := tree.Stat(".")
	if err != nil {
		return nil, err
	}
	if !owned(info) || info.Mode().Perm()&0022 != 0 {
		return nil, fmt.Errorf("work directory must be owned by the caller and protected from other writers")
	}
	dirs, err := fs.ReadDir(tree.FS(), ".")
	if err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, d := range dirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(d.Name(), markerPrefix) {
			continue
		}
		record, err := inspectOne(ctx, tree, d.Name(), markerPrefix, clean, before)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Name(), err)
		}
		out = append(out, record)
	}
	return out, nil
}

var generated = regexp.MustCompile(`^[A-Za-z0-9_+.-]+-[0-9]+$`)

func owned(info os.FileInfo) bool { return info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) }

func inspectOne(ctx context.Context, tree *os.Root, marker, markerPrefix string, clean bool, before time.Time) (Finding, error) {
	name := strings.TrimPrefix(marker, markerPrefix)
	r := Finding{Path: name, Status: "unverified"}
	if !generated.MatchString(name) || strings.HasPrefix(name, ".") {
		return r, nil
	}
	f, err := tree.OpenFile(marker, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return r, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return r, err
	}
	if !info.Mode().IsRegular() || !owned(info) || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return r, nil
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			r.Status = "active"
			return r, nil
		}
		return r, err
	}
	var id identity
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || json.Unmarshal(data, &id) != nil || id.Name != name {
		return r, err
	}
	dir, err := tree.Lstat(name)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	st := dir.Sys().(*syscall.Stat_t)
	if !dir.IsDir() || id.Inode != st.Ino || id.Device != uint64(st.Dev) {
		return r, nil
	}
	r.Status = "recent"
	if !info.ModTime().Before(before) {
		return r, nil
	}
	return inspectTree(ctx, tree, r, dir, marker, info, clean, before)
}

// A bind mount can have the same device number. Compare mount IDs before
// descending, and never follow a symlink while measuring or removing files.
func inspectTree(ctx context.Context, tree *os.Root, r Finding, dir os.FileInfo, marker string, info os.FileInfo, clean bool, before time.Time) (Finding, error) {
	base, err := tree.Open(".")
	if err != nil {
		return r, err
	}
	defer base.Close()
	mount := func(path string) (uint64, error) {
		var st unix.Statx_t
		if err := unix.Statx(int(base.Fd()), path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &st); err != nil {
			return 0, err
		}
		if st.Mask&unix.STATX_MNT_ID == 0 {
			return 0, fmt.Errorf("mount identity unavailable")
		}
		return st.Mnt_id, nil
	}
	id, err := mount(".")
	if err != nil {
		return r, err
	}
	recent := false
	err = fs.WalkDir(tree.FS(), r.Path, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, err := mount(path)
		if err != nil {
			return err
		}
		if current != id {
			return fmt.Errorf("refusing to cross mount at %s", path)
		}
		item, err := d.Info()
		if err != nil {
			return err
		}
		if !item.ModTime().Before(before) {
			recent = true
		}
		if item.Mode().IsRegular() {
			r.Bytes += item.Size()
			if st := item.Sys().(*syscall.Stat_t); st.Nlink == 1 {
				r.Allocated += st.Blocks * 512
			}
		}
		return nil
	})
	if err != nil || recent {
		return r, err
	}
	r.Status = "abandoned"
	if !clean {
		return r, nil
	}
	for path, old := range map[string]os.FileInfo{r.Path: dir, marker: info} {
		current, err := tree.Lstat(path)
		if err != nil || !os.SameFile(current, old) || !old.ModTime().Equal(current.ModTime()) {
			return r, fmt.Errorf("identity changed during inspection")
		}
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if err := tree.RemoveAll(r.Path); err != nil {
		return r, err
	}
	if err := tree.Remove(marker); err != nil {
		return r, err
	}
	r.Status = "removed"
	return r, nil
}
