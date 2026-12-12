package vdb

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/airencracken/gentooling"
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
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	type category struct {
		pkgs []Package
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
					groups[i].pkgs, groups[i].err = categoryIdentities(ctx, root, dirs[i].Name())
				}
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var result []Package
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
	var snapshots [4]os.FileInfo
	paths := [4]string{dir + "/CONTENTS", dir + "/EAPI", dir + "/SLOT", dir + "/repository"}
	var repo string
	for i, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", false
		}
		snapshots[i] = info
		if i == 0 {
			continue
		}
		value, ok := readIdentityField(path, info)
		if !ok {
			return "", false
		}
		repo = value
	}
	for i, path := range paths {
		now, err := os.Lstat(path)
		prev := snapshots[i]
		if err != nil || !os.SameFile(prev, now) || now.Mode() != prev.Mode() || now.Size() != prev.Size() || !now.ModTime().Equal(prev.ModTime()) {
			return "", false
		}
	}
	return repo, true
}

func readIdentityField(path string, info os.FileInfo) (string, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer f.Close()
	var b [256]byte
	if size := info.Size(); size > 0 && size <= int64(len(b)) {
		_, err = io.ReadFull(f, b[:size])
		value := strings.TrimSpace(string(b[:size]))
		return value, err == nil && value != ""
	}
	if info.Size() <= 0 || info.Size() > 65536 {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(f, info.Size()))
	value := strings.TrimSpace(string(data))
	return value, err == nil && value != ""
}
