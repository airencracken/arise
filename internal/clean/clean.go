package clean

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/resumemaint"
	"github.com/airencracken/arise/internal/worklease"
)

type Options struct {
	Target, Distdir, Pkgdir, Workdir, VDB, Resume, Journal, Root string
	Repositories, Caches                                         []string
	Age                                                          time.Duration
	Keep                                                         int
	KeepVersions                                                 int
	Deep, Apply                                                  bool
}

type Item struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	Reason string `json:"reason"`
}

type Section struct {
	Git   *GitSummary `json:"git,omitempty"`
	Error string      `json:"error,omitempty"`
	Kind  string      `json:"kind"`
	Items []Item      `json:"items"`
	Bytes int64       `json:"bytes"`
}

type Report struct {
	Preview  bool      `json:"preview"`
	Sections []Section `json:"sections"`
	Bytes    int64     `json:"bytes"`
}

type candidate struct {
	item Item
	info os.FileInfo
}

type plan struct {
	issue string
	kind  string
	items []candidate
	index *binpkg.IndexSet
}

func (p *plan) add(path, reason string, info os.FileInfo) {
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink == 1 {
		p.items = append(p.items, candidate{Item{path, st.Blocks * 512, reason}, info})
	}
}

func (o Options) checkIdle() ([]resumemaint.PortageTask, error) {
	if err := journal.CheckIdle(o.Journal, o.Root); err != nil {
		return nil, err
	}
	return o.checkQueues()
}

func (o Options) checkQueues() ([]resumemaint.PortageTask, error) {
	entries, err := os.ReadDir(filepath.Dir(o.Resume))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() == filepath.Base(o.Resume) || strings.HasPrefix(entry.Name(), filepath.Base(o.Resume)+".") {
			return nil, fmt.Errorf("pending Arise state %q, inspect arise maintain resume --check", entry.Name())
		}
	}
	tree, err := os.OpenRoot(o.Root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	queue, err := resumemaint.InspectPortage(tree)
	if err != nil {
		return nil, err
	}
	if len(queue.Active) > 0 {
		return nil, fmt.Errorf("pending Portage queue, inspect arise maintain resume --check")
	}
	return queue.Backup, nil
}

func Run(ctx context.Context, o Options, now time.Time) (Report, error) {
	r := Report{Preview: !o.Apply}
	if o.Target == "git" {
		return cleanGit(ctx, o)
	}
	if o.Age < 0 || o.Keep < 0 || o.KeepVersions < 0 {
		return r, fmt.Errorf("negative retention")
	}
	if o.Target == "journals" {
		return cleanJournals(ctx, o, now)
	}
	targets := []string{"distfiles", "binpkgs", "builds", "cache"}
	if o.Target != "all" {
		if o.Target != "failed-builds" && !slices.Contains(targets, o.Target) {
			return r, fmt.Errorf("expected distfiles, binpkgs, builds, cache or all")
		}
		targets = []string{o.Target}
	}
	archives := slices.Contains(targets, "distfiles") || slices.Contains(targets, "binpkgs")
	var backup []resumemaint.PortageTask
	if archives {
		if o.Apply {
			if _, err := os.Stat(o.VDB); err != nil {
				return r, err
			}
			lock, err := oplock.TryAcquireVDBContext(ctx, o.VDB)
			if err != nil {
				return r, err
			}
			defer lock.Release()
		}
		var err error
		backup, err = o.checkIdle()
		if err != nil {
			return r, err
		}
	}
	cutoff := now.Add(-o.Age)
	var local map[string]bool
	var files []os.DirEntry
	if slices.Contains(targets, "distfiles") {
		var err error
		files, err = os.ReadDir(o.Distdir)
		if err != nil && !os.IsNotExist(err) {
			return r, err
		}
		local = map[string]bool{}
		for _, f := range files {
			local[f.Name()] = true
		}
	}
	var inv *inventory
	if archives {
		var err error
		inv, err = inventoryFor(ctx, o, local, backup)
		if err != nil {
			return r, err
		}
	}
	var plans []plan
	for _, kind := range targets {
		p := plan{kind: kind}
		if err := ctx.Err(); err != nil {
			return r, err
		}
		var err error
		switch kind {
		case "distfiles":
			err = p.distfiles(o, files, inv, cutoff)
		case "binpkgs":
			err = p.packages(ctx, o, inv, cutoff)
			if p.index != nil {
				defer p.index.Close()
			}
		case "cache", "builds", "failed-builds":
			err = p.scratch(ctx, o, now, false)
		}
		if err != nil {
			if o.Apply || o.Target != "all" || ctx.Err() != nil {
				return r, fmt.Errorf("%s: %w", kind, err)
			}
			p = plan{kind: kind, issue: err.Error()}
		}
		plans = append(plans, p)
	}
	// Validate every target before touching any of them. Never apply a saved
	// listing: active locks, age and identity must be checked again.
	if o.Apply && archives {
		current, err := o.checkIdle()
		if !slices.Equal(backup, current) {
			return r, fmt.Errorf("Portage resume state changed")
		}
		if err != nil {
			return r, err
		}
	}
	for _, p := range plans {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		if o.Apply && len(p.items) > 0 {
			var err error
			if p.kind == "cache" || p.kind == "builds" || p.kind == "failed-builds" {
				p.items = nil
				err = p.scratch(ctx, o, now, true)
			} else {
				err = p.remove(ctx, o, now)
			}
			if err != nil {
				return r, fmt.Errorf("%s: %w", p.kind, err)
			}
		}
		s := Section{Kind: p.kind, Items: []Item{}, Error: p.issue}
		for _, c := range p.items {
			s.Items = append(s.Items, c.item)
			s.Bytes += c.item.Bytes
		}
		r.Sections = append(r.Sections, s)
		r.Bytes += s.Bytes
	}
	return r, nil
}

func (p *plan) scratch(ctx context.Context, o Options, now time.Time, apply bool) error {
	if p.kind == "builds" || p.kind == "failed-builds" {
		if _, err := os.Lstat(o.Workdir); os.IsNotExist(err) {
			return nil
		}
		inspect, reason := worklease.InspectBefore, "abandoned build"
		if p.kind == "failed-builds" {
			inspect, reason = worklease.InspectFailedBefore, "retained failed build"
		}
		rows, err := inspect(ctx, o.Workdir, apply, now.Add(-max(o.Age, 24*time.Hour)))
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Status == "removed" || row.Status == "abandoned" {
				p.items = append(p.items, candidate{item: Item{filepath.Join(o.Workdir, row.Path), row.Allocated, reason}})
			}
		}
		return nil
	}
	for _, root := range o.Caches {
		rows, err := ingest.InspectViews(ctx, root, now.Add(-o.Age), o.Keep, apply)
		if err != nil {
			return err
		}
		for _, row := range rows {
			p.items = append(p.items, candidate{item: Item{row.Path, row.Bytes, "unused index copy"}})
		}
	}
	return nil
}
