package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/clean"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/snapshotstore"
)

type storageUsage struct {
	Role        string `json:"role"`
	Path        string `json:"path"`
	Bytes       int64  `json:"allocated_bytes"`
	FirstEmpty  string `json:"first_empty_table,omitempty"`
	EmptyTables int    `json:"empty_index_tables,omitempty"`
	Error       string `json:"error,omitempty"`
}

type storageFootprint struct {
	Usage           []storageUsage `json:"usage"`
	Total           int64          `json:"allocated_bytes"`
	Partial         bool           `json:"partial"`
	CacheBytes      int64          `json:"cache_reclaimable_bytes"`
	CacheWithoutAge int64          `json:"cache_reclaimable_without_age_bytes,omitempty"`
	CacheError      string         `json:"cache_error,omitempty"`
	KeepVerified    int            `json:"keep_verified"`
	RetentionError  string         `json:"retention_error,omitempty"`
}

type storageInode struct{ dev, ino uint64 }

// Charge shared files to the first path that references them. In particular,
// visit the active generation before the archive and objects before sets.
func measureStorage(ctx context.Context, rows []storageUsage) storageFootprint {
	r := storageFootprint{Usage: rows}
	seen := map[storageInode]bool{}
	for i := range rows {
		row := &rows[i]
		if row.Error != "" {
			r.Partial = true
			continue
		}
		err := filepath.WalkDir(row.Path, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if os.IsNotExist(err) && path == row.Path {
					return nil
				}
				if row.Error == "" {
					row.Error = err.Error()
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			st := info.Sys().(*syscall.Stat_t)
			if info.IsDir() || st.Nlink > 1 {
				id := storageInode{uint64(st.Dev), st.Ino}
				if seen[id] {
					if info.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				seen[id] = true
			}
			if info.Mode().IsRegular() && info.Size() == 0 && strings.HasSuffix(path, ".sst") && (row.Role == "active index" || row.Role == "other index generations") {
				if row.EmptyTables == 0 {
					row.FirstEmpty = path
				}
				row.EmptyTables++
			}
			row.Bytes += st.Blocks * 512
			return nil
		})
		if err != nil {
			row.Error = err.Error()
		}
		r.Total += row.Bytes
		r.Partial = r.Partial || row.Error != ""
	}
	return r
}

func inspectFootprint(ctx context.Context, db, store, journals string) storageFootprint {
	active := storageUsage{Role: "active index", Path: db}
	if resolved, err := filepath.EvalSymlinks(db); err == nil {
		active.Path = resolved
	} else if !os.IsNotExist(err) {
		active.Error = err.Error()
	}
	rows := []storageUsage{active, {Role: "other index generations", Path: snapshotstore.GenerationRoot(db)}}
	for _, root := range ingest.ViewRoots() {
		rows = append(rows, storageUsage{Role: "private index cache", Path: root})
	}
	rows = append(rows, storageUsage{Role: "recovery objects", Path: filepath.Join(store, "objects")}, storageUsage{Role: "recovery sets", Path: filepath.Join(store, "sets")}, storageUsage{Role: "journals", Path: journals})
	r := measureStorage(ctx, rows)
	// Use the same age, keep count, and live-reader locks as clean cache.
	opts, _, err := cleanOptions([]string{"cache"})
	if err == nil {
		var plan clean.Report
		now := time.Now()
		plan, err = clean.Run(ctx, opts, now)
		if err == nil {
			r.CacheBytes = plan.Bytes
			if opts.Age > 0 {
				opts.Age = 0
				if recent, e := clean.Run(ctx, opts, now); e == nil && recent.Bytes > r.CacheBytes {
					r.CacheWithoutAge = recent.Bytes
				}
			}
		}
	}
	if err != nil {
		r.CacheError = err.Error()
	}
	r.KeepVerified, err = recoveryRetention("configured")
	if err != nil {
		r.RetentionError = err.Error()
	}
	return r
}

func (r storageFootprint) print(w io.Writer) {
	qualifier := ""
	if r.Partial {
		qualifier = "at least "
	}
	fmt.Fprintf(w, "\nArise data in the paths below  |  %s%s allocated, hard links counted once\n", qualifier, formatSize(r.Total))
	for _, row := range r.Usage {
		fmt.Fprintf(w, "  %10s  %-24s %q\n", formatSize(row.Bytes), row.Role, row.Path)
		if row.Error != "" {
			fmt.Fprintln(w, "              Partial count.", reportText(row.Error))
		}
		if row.Role == "journals" && row.Bytes > 0 {
			fmt.Fprintln(w, "              Preview old committed backups with arise clean journals. Recovery history stays available.")
		}
		if row.EmptyTables != 0 {
			fmt.Fprintf(w, "              Found %s, including %q. ", reportCount(row.EmptyTables, "empty database table"), row.FirstEmpty)
			if row.Role == "active index" {
				fmt.Fprintln(w, "Rebuild the index from a clean database before relying on it.")
			} else {
				fmt.Fprintln(w, "Do not rely on the affected generation for rollback. Run arise index with an updated Arise to rotate it out.")
			}
		}
	}
	if r.CacheError != "" {
		fmt.Fprintln(w, "Cache preview unavailable.", reportText(r.CacheError))
	} else {
		fmt.Fprintf(w, "Unused cache eligible for cleanup under current settings: %s. Review with arise --pretend clean cache.\n", formatSize(r.CacheBytes))
		if r.CacheWithoutAge > 0 {
			fmt.Fprintf(w, "Including recent unused copies, %s total. Preview with arise --pretend clean cache --older-than 0d.\n", formatSize(r.CacheWithoutAge))
		}
	}
	if r.RetentionError != "" {
		fmt.Fprintln(w, "Recovery retention unavailable.", reportText(r.RetentionError))
	} else {
		fmt.Fprintf(w, "Recovery backups support rollback. Configured pruning keeps %d recent verified sets plus pinned and unverified sets.\n", r.KeepVerified)
		fmt.Fprintln(w, "Review with arise --pretend recover prune-sets configured.")
	}
}
