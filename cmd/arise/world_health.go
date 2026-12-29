package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/restartneeded"
)

type worldHealth struct {
	before    cleanupPreview
	err       error
	processes map[int]restartneeded.Process
	stale     []restartneeded.Process
	world     bool
	quiet     bool
}

func beginWorldHealth(ctx context.Context, targets []string, cfg resolve.ResolveConfig, root string) worldHealth {
	h := worldHealth{world: cfg.Update && slices.Contains(targets, "@world") && !cfg.BuildPkgOnly, quiet: cfg.Quiet}
	if h.world {
		h.before, h.err = planDepclean(ctx, nil)
	}
	if filepath.Clean(root) == "/" {
		h.processes = restartneeded.Snapshot("/proc")
	}
	return h
}

func (h *worldHealth) checkProcesses(success bool) {
	if h.processes == nil {
		return
	}
	now := restartneeded.Snapshot("/proc")
	if h.world && success && !h.quiet {
		for pid, p := range now {
			if pid != os.Getpid() && strings.HasSuffix(p.Executable, " (deleted)") {
				h.stale = append(h.stale, p)
			}
		}
		slices.SortFunc(h.stale, func(a, b restartneeded.Process) int { return a.PID - b.PID })
		return
	}
	fmt.Fprint(os.Stderr, restartneeded.Warning(restartneeded.NewlyDeleted(h.processes, now), *verbose))
}

// Match by package and slot. Upgrading an existing orphan does not make
// it newly orphaned. A different slot is a separate installed identity.
func newlyOrphaned(before, after cleanupPreview) []string {
	old := map[string]bool{}
	key := func(i cleanupItem) string {
		a, err := atom.Parse(i.CPV)
		if err != nil {
			return i.CPV
		}
		return a.CP() + ":" + i.Slot
	}
	for _, item := range before.Results {
		old[key(item)] = true
	}
	var added []string
	for _, item := range after.Results {
		if !old[key(item)] {
			added = append(added, item.CPV)
		}
	}
	slices.Sort(added)
	return added
}

func (h worldHealth) report(ctx context.Context, w io.Writer) []string {
	if !h.world {
		return nil
	}
	if h.quiet {
		w = io.Discard
	}
	var added []string
	fmt.Fprintln(w, "\nAfter the world update")
	after, err := planDepclean(ctx, nil)
	if err != nil {
		fmt.Fprintf(w, "  Dependency and orphan checks unavailable. %s. Run arise doctor rescue.\n", reportText(err.Error()))
	} else {
		fmt.Fprintf(w, "  Installed dependency findings %d.", after.Before)
		if after.Before > 0 {
			fmt.Fprint(w, " Review arise doctor deps.")
		}
		fmt.Fprintln(w)
		if h.err != nil {
			fmt.Fprintf(w, "  Cannot identify new orphans. Before the update, %s. Review arise audit cleanup.\n", reportText(h.err.Error()))
		} else {
			added = append([]string{}, newlyOrphaned(h.before, after)...)
			fmt.Fprintf(w, "  Newly orphaned packages %d.\n", len(added))
			if len(added) > 0 {
				fmt.Fprint(w, "  Review with arise --pretend depclean")
				for _, id := range added {
					fmt.Fprint(w, " =", id)
				}
				fmt.Fprintln(w)
			}
		}
	}
	if h.processes != nil {
		if len(h.stale) == 0 {
			fmt.Fprintln(w, "  No replaced executables found among visible processes.")
		} else {
			fmt.Fprint(w, restartneeded.Warning(h.stale, *verbose))
		}
	}
	return added
}
