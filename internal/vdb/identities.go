package vdb

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/gentooling"
	"golang.org/x/sys/unix"
)

// InstalledIdentities projects just the four committed fields for read-only
// listings. Keep the full evidence scan for resolution, mutation and diagnosis.
func InstalledIdentities(ctx context.Context, root string) ([]Package, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not an installed database directory: %s", root)
	}
	return collectCategories(ctx, root, categoryIdentities)
}

// ProjectKnown runs project concurrently across categories for read-only
// listings. A missing legacy EAPI defaults to 0. Leave damaged and unknown
// records to doctor vdb. Mutation and resolution require a full inventory.
func ProjectKnown[T any](root string, project func(dir, cpv string) (T, bool)) ([]T, error) {
	return collectCategories(context.Background(), root, func(_ context.Context, root, category string) ([]T, error) {
		dir := filepath.Join(root, category)
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rows := make([]T, 0, len(entries))
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if _, ok := readIdentityField(unix.AT_FDCWD, path+"/EAPI", "EAPI", nil); !ok {
				continue
			}
			if row, ok := project(path, category+"/"+entry.Name()); ok {
				rows = append(rows, row)
			}
		}
		return rows, nil
	})
}

func KnownCPVs(root string) ([]string, error) {
	return ProjectKnown(root, func(_, cpv string) (string, bool) { return cpv, true })
}

// Read independent categories concurrently, keeping ReadDir ordering.
func collectCategories[T any](ctx context.Context, root string, read func(context.Context, string, string) ([]T, error)) ([]T, error) {
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	type category struct {
		pkgs []T
		err  error
	}
	groups := make([]category, len(dirs))
	var next atomic.Int64
	var workers sync.WaitGroup
	for range min(len(dirs), runtime.GOMAXPROCS(0), 12) {
		workers.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(dirs) {
					return
				}
				if dirs[i].IsDir() {
					groups[i].pkgs, groups[i].err = read(ctx, root, dirs[i].Name())
				}
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var result []T
	for _, group := range groups {
		if group.err != nil {
			return nil, group.err
		}
		result = append(result, group.pkgs...)
	}
	return result, nil
}

func categoryIdentities(ctx context.Context, root, category string) ([]Package, error) {
	dir := filepath.Join(root, category)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var result []Package
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		id, err := gentooling.ParsePackageID(category + "/" + entry.Name())
		if err != nil {
			continue
		}
		repo, ok := committedIdentity(filepath.Join(dir, entry.Name()))
		if ok {
			result = append(result, Package{Category: id.Category, Package: id.Name, Version: id.Version, Repository: repo})
		}
	}
	return result, nil
}

// Exclude interrupted records and metadata redirects. Recheck the selected
// files together so a replacement during the read can't mix two instances.
func committedIdentity(dir string) (string, bool) {
	fd, err := unix.Open(dir, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	defer unix.Close(fd)
	fields := [...]string{"CONTENTS", "EAPI", "SLOT", "repository"}
	var snapshots [len(fields)]unix.Stat_t
	var repo string
	for i, name := range fields {
		if i == 0 {
			if unix.Fstatat(fd, name, &snapshots[i], unix.AT_SYMLINK_NOFOLLOW) != nil || snapshots[i].Mode&unix.S_IFMT != unix.S_IFREG {
				return "", false
			}
			continue
		}
		value, ok := readIdentityField(fd, name, name, &snapshots[i])
		if !ok {
			return "", false
		}
		repo = value
	}
	for i, name := range fields {
		prev := &snapshots[i]
		var now unix.Stat_t
		if unix.Fstatat(fd, name, &now, unix.AT_SYMLINK_NOFOLLOW) != nil || now.Ino != prev.Ino || now.Dev != prev.Dev || now.Mode != prev.Mode || now.Size != prev.Size || now.Mtim != prev.Mtim || now.Ctim != prev.Ctim {
			return "", false
		}
	}
	// A rename can leave all fields on the open directory unchanged.
	// Only publish a record that still names the same directory.
	var opened, current unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || unix.Lstat(dir, &current) != nil || opened.Ino != current.Ino || opened.Dev != current.Dev {
		return "", false
	}
	return repo, true
}

// Committed identities require every field and retain its stat for a
// second check. A name-only listing can also inspect legacy packages.
func readIdentityField(dir int, path, name string, st *unix.Stat_t) (string, bool) {
	fd, err := unix.Openat(dir, path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", st == nil && name == "EAPI" && err == unix.ENOENT
	}
	defer unix.Close(fd)
	if st == nil {
		st = &unix.Stat_t{}
	}
	if unix.Fstat(fd, st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size <= 0 {
		return "", false
	}
	// PMS 3.1 has no name length limit. Grow as data arrives instead of
	// allocating from an untrusted file size. Sparse holes are invalid in
	// every identity field, so stop at the first NUL.
	var small [256]byte
	buf := small[:0]
	for int64(len(buf)) < st.Size {
		remaining := st.Size - int64(len(buf))
		if len(buf) == cap(buf) {
			buf = slices.Grow(buf, int(min(remaining, 32<<10)))
		}
		chunk := buf[len(buf):min(st.Size, int64(cap(buf)))]
		n, err := unix.Read(fd, chunk)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 || bytes.IndexByte(chunk[:n], 0) >= 0 {
			return "", false
		}
		buf = buf[:len(buf)+n]
	}
	if name == "EAPI" {
		return "", eapi.Lookup(string(bytes.TrimSuffix(buf, []byte("\n")))).Known
	}
	value := string(bytes.TrimSpace(buf))
	if name == "SLOT" {
		return "", atom.ValidateSlot(value) == nil
	}
	return value, gentooling.ValidRepositoryName(value)
}
