package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

type cleanupCost struct {
	CPV     string        `json:"cpv"`
	Slot    string        `json:"slot"`
	Status  string        `json:"status"`
	Bytes   int64         `json:"logical_bytes"`
	Skipped int           `json:"unmeasured_files"`
	Compile worldEstimate `json:"compile"`
	Rebuild worldEstimate `json:"rebuild"`
	Binary  string        `json:"local_binary"`
}
type cleanupImpact struct {
	Bytes    int64         `json:"logical_bytes"`
	Skipped  int           `json:"unmeasured_files"`
	Compile  worldEstimate `json:"compile"`
	Rebuild  worldEstimate `json:"rebuild"`
	Cached   int           `json:"matching_local_binaries"`
	Unknown  int           `json:"unknown_local_binaries"`
	Rows     []cleanupCost `json:"packages"`
	Warnings []string      `json:"warnings,omitempty"`
}

func measureCleanup(ctx context.Context, pkgs []vdb.Package, cfg *portage.Config, items []cleanupItem) (*cleanupImpact, error) {
	out := &cleanupImpact{Rows: []cleanupCost{}}
	if len(items) == 0 {
		return out, nil
	}
	installed := map[string]vdb.Package{}
	for _, p := range pkgs {
		installed[p.CPV()] = p
	}
	var r worldAuditReport
	o := worldAuditOptions{sort: "compile", now: time.Now()}
	times, err := r.readTimes(ctx, o, installed)
	if err != nil {
		return nil, err
	}
	compile, err := r.readCompile(ctx, o, installed)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		r.Rows = append(r.Rows, worldRow(item.CPV, nil, times, compile))
	}
	if err := r.measureFiles(ctx, installed, map[[2]uint64]bool{}); err != nil {
		return nil, err
	}
	db, err := os.OpenRoot(*vdbDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	lookup := binpkg.NewLocalLookupWithPolicy(ctx, *binpkgDir, binpkg.SignaturePolicy(*binpkgRequireSignature, *binpkgTrustedKeyring))
	for i, row := range r.Rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := installed[row.CPV]
		cost := cleanupCost{row.CPV, p.Slot, items[i].Reason, row.Bytes, row.Skipped, row.Compile, row.Rebuild, "none"}
		binaries, err := lookup(p.CP())
		if err != nil {
			cost.Binary = "unknown"
		} else {
			cost.Binary = cleanupBinary(db, cfg, p, binaries)
		}
		switch cost.Binary {
		case "unknown":
			out.Unknown++
		case "candidate":
			out.Cached++
		}
		out.Rows = append(out.Rows, cost)
		out.Bytes += row.Bytes
		out.Skipped += row.Skipped
		if row.Compile.Packages > 0 {
			out.Compile.add(row.Compile.Seconds, false)
		}
		if row.Rebuild.Packages > 0 {
			out.Rebuild.add(row.Rebuild.Seconds, false)
		}
	}
	for _, msg := range r.Warnings {
		// These commands use the configured log, without a --log option.
		msg, _, _ = strings.Cut(msg, " Use --log FILE")
		out.Warnings = append(out.Warnings, msg)
	}
	return out, ctx.Err()
}

// Even an exact archive with matching USE can differ in compiler settings
// or payload. Never substitute it for a pre-removal recovery artifact.
func cleanupBinary(db *os.Root, cfg *portage.Config, p vdb.Package, items []*binpkg.BinPkgInfo) string {
	state := "none"
	for _, info := range items {
		if info.CPV() != p.CPV() || info.Slot != p.Slot {
			continue
		}
		settings, err := localSettings(db, cfg, p)
		if err != nil {
			return "unknown"
		}
		b := compareBuild(p, info, settings)
		if len(b.Blockers) == 0 && len(b.USE) == 0 {
			blocker, err := installedHookBlocker(db, p)
			if err != nil {
				return "unknown"
			}
			if blocker == "" {
				return "candidate"
			}
		}
		state = "mismatch"
	}
	return state
}

func (c cleanupImpact) print() {
	n := len(c.Rows)
	fmt.Printf("Installed files %s logical (%d unmeasured). Historical compile %s, estimated remerge %s.\n", formatSize(c.Bytes), c.Skipped, c.Compile.display(n), c.Rebuild.display(n))
	fmt.Printf("Local binary candidates %d/%d (%d unknown). Cleanup saves a separate recovery set before removal. Net free space may be lower.\n", c.Cached, n, c.Unknown)
	for _, msg := range c.Warnings {
		fmt.Println(reportText(msg))
	}
}

func (c *cleanupImpact) rank() {
	slices.SortFunc(c.Rows, func(a, b cleanupCost) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(b.Compile.score(), a.Compile.score()), cmp.Compare(b.Rebuild.score(), a.Rebuild.score()), cmp.Compare(a.CPV, b.CPV))
	})
}
