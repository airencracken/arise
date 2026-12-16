package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func binaryRepairPlan(ctx context.Context, pkgs []vdb.Package, targets []string, cfg resolve.ResolveConfig, p repairPlan) (repairPlan, error) {
	policy := binpkg.SignaturePolicy(*binpkgRequireSignature, *binpkgTrustedKeyring)
	cfg.SignedBinaryHooks = policy.RequireSignature && *binpkgTrustedKeyring != ""
	items, skipped, err := binpkg.RescueInventory(ctx, cfg.BinpkgDir, policy)
	if err != nil {
		return p, err
	}
	if skipped > 0 {
		p.Limits = append(p.Limits, fmt.Sprintf("%d unreadable or untrusted archives excluded.", skipped))
	}
	if !policy.RequireSignature {
		p.Limits = append(p.Limits, "Signature verification was not requested.")
	}
	return planBinarySnapshot(ctx, pkgs, items, targets, cfg, p)
}

// A source-free graph uses recorded USE and runtime dependencies. Never
// substitute a host ebuild or add its historical build-time dependencies.
func planBinarySnapshot(ctx context.Context, pkgs []vdb.Package, items []*binpkg.BinPkgInfo, targets []string, cfg resolve.ResolveConfig, p repairPlan) (repairPlan, error) {
	nodes := graph.ResolverNodes{}
	for _, pkg := range pkgs {
		cp := pkg.CP()
		if nodes[cp] == nil {
			nodes[cp] = &graph.PkgNode{}
		}
		nodes[cp].InstalledVersions = append(nodes[cp].InstalledVersions, pkg)
	}
	g := nodes.ToResolveGraph()
	cfg.UsePkgOnly = true
	cfg.BinpkgRespectUse = true
	cfg.BinaryInventory = map[string][]*binpkg.BinPkgInfo{}
	installedSlots := make(map[string]string, len(pkgs))
	for _, pkg := range pkgs {
		installedSlots[pkg.CPV()+"::"+pkg.Repository] = pkg.Slot
	}
	newest := map[string]*binpkg.BinPkgInfo{}
	for _, info := range items {
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		a, err := atom.Parse(info.CPV())
		if err != nil || a.Version == nil || info.Slot == "" || info.Repository == "" || binpkg.BinaryExecutionABIError(info.PhaseEnvABI) != nil || info.CheckLifecycle(cfg.SignedBinaryHooks) != nil {
			continue
		}
		id := info.CPV() + "::" + info.Repository
		if slot, ok := installedSlots[id]; ok && slot != info.Slot {
			p.Limits = append(p.Limits, "Excluded "+id+" because its slot differs from the installed record.")
			continue
		}
		if old := newest[id]; old != nil {
			x, _ := strconv.ParseUint(info.BuildID, 10, 64)
			y, _ := strconv.ParseUint(old.BuildID, 10, 64)
			if x < y || x == y && info.BuildTime <= old.BuildTime {
				continue
			}
		}
		newest[id] = info
	}
	for _, info := range items {
		if newest[info.CPV()+"::"+info.Repository] != info {
			continue
		}
		cp := info.Category + "/" + info.Package
		cfg.BinaryInventory[cp] = append(cfg.BinaryInventory[cp], info)
		flags := map[string]bool{}
		for _, f := range strings.Fields(info.Use) {
			flags[strings.TrimPrefix(f, "-")] = !strings.HasPrefix(f, "-")
		}
		vi := g.AddVersionFromRepository(cp, info.Version, info.Slot, info.EffectiveSubslot(), false, flags, "", info.Repository)
		vi.IUse, vi.UseFlags, vi.EAPI = info.IUse, flags, info.EAPI
		vi.Rdepend, vi.Idepend, vi.Pdepend = info.RuntimeDeps.RDepend, info.RuntimeDeps.IDepend, info.RuntimeDeps.PDepend
		vi.DependencyMetadataKnown = true
	}
	p.Limits = append(p.Limits, "Dependency preview from the newest usable builds. Check architecture, target profile and trust before recovery. No source policy was loaded.")
	p.Attempts++
	r, _, err := checkedStage(ctx, g, targets, cfg)
	if err != nil {
		p.Problems = append(p.Problems, err.Error())
		return p, ctx.Err()
	}
	for _, action := range r.Install {
		if action.MergeType != "binary" || action.BinaryMetadataSHA256 == "" {
			return p, fmt.Errorf("missing binary evidence for %s", action.Atom)
		}
	}
	p.Verified = true
	p.Stages = append(p.Stages, rescueStage{sources: nil, Targets: targets, Actions: jsonActions(r.Install)})
	return p, nil
}

func rescueCache(ctx context.Context, args []string) error {
	fetch := len(args) > 0 && args[0] == "--fetch"
	if fetch {
		args = args[1:]
	}
	if len(args) < 2 {
		return fmt.Errorf("expected rescue cache [--fetch] HTTPS-URL ATOM ...")
	}
	host := args[0]
	u, err := url.Parse(host)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("use an HTTPS binhost URL without credentials, query or fragment")
	}
	for _, target := range args[1:] {
		a, err := atom.ParsePackageAtom(target)
		if err != nil || a.Category == "" {
			return fmt.Errorf("invalid cache target %q", target)
		}
	}
	if fetch && !*pretend && !filepath.IsAbs(*binpkgTrustedKeyring) {
		return fmt.Errorf("fetch requires --binpkg-trusted-keyring with an absolute path")
	}
	idx, err := binpkg.FetchBinhostIndex(ctx, host)
	if err != nil {
		return err
	}
	entries := map[string]binpkg.PackageIndexEntry{}
	var items []*binpkg.BinPkgInfo
	for _, entry := range idx.Packages {
		info, err := binpkg.PackageInfoFromIndex(entry, *binpkgDir)
		if err != nil {
			continue
		}
		if entries[info.Path] != nil {
			return fmt.Errorf("duplicate advertised archive %s", info.Path)
		}
		entries[info.Path] = entry
		items = append(items, info)
	}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, true)
	if err != nil {
		return err
	}
	if len(issues) > 0 {
		return fmt.Errorf("incomplete installed inventory. Run arise doctor vdb")
	}
	report, err := validateVDBRecords(ctx, *vdbDir, pkgs)
	if err != nil {
		return err
	}
	if len(report.Findings) > 0 {
		return fmt.Errorf("invalid installed metadata at %s. Run arise doctor vdb before planning", report.Findings[0].Path)
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.SignedBinaryHooks = *binpkgTrustedKeyring != ""
	cfg.BinpkgDir = *binpkgDir
	cfg.Pretend = true
	cfg.CompleteGraph = true
	cfg.ExplicitReinstall = true
	cfg.Oneshot = true
	p, err := planBinarySnapshot(ctx, pkgs, items, args[1:], cfg, repairPlan{Schema: 1, Source: "binhost", Stages: []rescueStage{}})
	if err != nil {
		return err
	}
	if p.Verified && fetch && !*pretend {
		for _, action := range p.Stages[0].Actions {
			entry := entries[action.BinaryPath]
			if _, err := binpkg.AcquireIndexedPackage(ctx, host, *binpkgDir, entry, binpkg.SignaturePolicy(true, *binpkgTrustedKeyring)); err != nil {
				return err
			}
		}
		p.Limits = append(p.Limits, "Selected archives downloaded and signatures verified. No packages installed.")
	} else {
		p.Limits = append(p.Limits, "Index preview only. No payloads or signatures verified.")
	}
	if *jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(p); err != nil {
			return err
		}
	} else {
		printRepairPlan(p)
	}
	if !p.Verified {
		return fmt.Errorf("no verified binary dependency closure")
	}
	return nil
}
