package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/vdb"
)

const noCleanupProtection = "no targeted cleanup protection found"

type keepReview struct {
	NewRuntime int            `json:"new_runtime_findings"`
	NewBuild   int            `json:"new_build_findings"`
	CPV        string         `json:"cpv"`
	Protection string         `json:"protection"`
	Consumers  []keepConsumer `json:"consumers"`
}

type keepConsumer struct {
	CPV       string `json:"cpv"`
	Runtime   bool   `json:"runtime_breakage,omitempty"`
	Build     bool   `json:"build_breakage,omitempty"`
	ELF       bool   `json:"elf,omitempty"`
	Candidate string `json:"recipe_candidate,omitempty"`
}

func (r *whyReport) reviewRetention(ctx context.Context, pkgs []vdb.Package, cfg *portage.Config, state []planvalidate.Package) error {
	var nodes graph.ResolverNodes
	var err error
	if cfg != nil {
		nodes, err = installedRecipeSnapshot(pkgs)
		if err != nil {
			r.Limits = append(r.Limits, "Recipe comparison unavailable. Run arise index.")
		}
	}
	for _, x := range r.Results {
		if err := ctx.Err(); err != nil {
			return err
		}
		review := keepReview{CPV: x.CPV, Consumers: []keepConsumer{}, Protection: "unknown"}
		if cfg != nil {
			p, err := selectCleanup(ctx, []string{"=" + x.CPV}, pkgs, cfg)
			if err != nil {
				r.Limits = append(r.Limits, err.Error())
			} else if len(p.Protected) > 0 {
				review.Protection = p.Protected[0].Reason
			} else {
				review.Protection = noCleanupProtection
			}
		}
		after := slices.DeleteFunc(slices.Clone(state), func(p planvalidate.Package) bool { return p.CPV == x.CPV })
		check := planvalidate.DependencyProbe(after)
		var s simulation
		s.Scenario = "remove"
		s.project(state, []string{x.CPV})
		review.NewRuntime, review.NewBuild = len(s.New), len(s.Build)
		if review.NewRuntime+review.NewBuild == 0 && strings.HasPrefix(review.Protection, "required by ") {
			review.Protection = "conservative dependency protection for " + strings.TrimPrefix(review.Protection, "required by ")
		}
		consumers := map[string]*keepConsumer{}
		for _, edges := range [][]planvalidate.Edge{x.Runtime, x.Build, x.ELF} {
			for _, e := range edges {
				if consumers[e.From] == nil {
					consumers[e.From] = &keepConsumer{CPV: e.From}
				}
				if e.Class == "ELF" {
					consumers[e.From].ELF = true
				}
			}
		}
		for _, v := range s.New {
			if c := consumers[v.Package]; c != nil {
				c.Runtime = true
			}
		}
		for _, v := range s.Build {
			if c := consumers[v.Package]; c != nil {
				c.Build = true
			}
		}
		for _, p := range pkgs {
			c := consumers[p.CPV()]
			if c == nil {
				continue
			}
			if c.Runtime || c.Build || c.ELF {
				c.Candidate = alternativeRecipe(p, nodes[p.CP()], cfg, check)
			}
			review.Consumers = append(review.Consumers, *c)
		}
		r.Keep = append(r.Keep, review)
	}
	return nil
}

func alternativeRecipe(p vdb.Package, node *graph.PkgNode, cfg *portage.Config, check func(planvalidate.Package) bool) string {
	if node == nil || cfg == nil {
		return ""
	}
	best, version := "", ""
	for _, m := range node.AvailableVersions {
		if m == nil || m.Repository != p.Repository || strings.SplitN(m.SLOT, "/", 2)[0] != p.Slot || compareSearchVersions(m.Version, p.Version) < 0 {
			continue
		}
		if version != "" && compareSearchVersions(m.Version, version) <= 0 {
			continue
		}
		if !repositoryquery.SourceVisible(m, cfg, cfg.MakeConf["ARCH"]) {
			continue
		}
		enabled, declared := repositoryquery.SourceFlags(m, cfg)
		candidate := planvalidate.Package{CPV: m.CPV(), Slot: p.Slot, Repository: m.Repository, EAPI: m.EAPI, Use: enabled, IUse: declared, Dependencies: map[string]string{
			"BDEPEND": m.BDEPEND, "DEPEND": m.DEPEND, "RDEPEND": m.RDEPEND, "IDEPEND": m.IDEPEND, "PDEPEND": m.PDEPEND,
		}}
		if check(candidate) {
			best, version = m.CPV(), m.Version
		}
	}
	return best
}

func (r keepReview) print() {
	fmt.Printf("\n%s  |  %s\n", r.CPV, reportText(r.Protection))
	fmt.Printf("  Removing this version adds %d runtime and %d build or install findings.\n", r.NewRuntime, r.NewBuild)
	if r.NewRuntime+r.NewBuild == 0 && strings.HasPrefix(r.Protection, "conservative") {
		fmt.Println("  Cleanup also protects possible providers of already unsatisfied dependencies.")
	}
	for _, c := range r.Consumers {
		reasons := c.reasons()
		if len(reasons) == 0 {
			continue
		}
		fmt.Printf("  %s  %s\n", c.CPV, strings.Join(reasons, ", "))
		if c.Candidate != "" {
			fmt.Printf("    Recipe dependencies can be satisfied without %s. Preview arise --pretend --oneshot =%s\n", r.CPV, c.Candidate)
		}
	}
	fmt.Println("Each slot was checked separately. A recipe match cannot predict rebuilt ELF links. Repeat the cleanup preview after rebuilding.")
}

func (c keepConsumer) reasons() []string {
	var reasons []string
	if c.Runtime {
		reasons = append(reasons, "runtime dependency breaks")
	}
	if c.Build {
		reasons = append(reasons, "recorded build dependency breaks")
	}
	if c.ELF {
		reasons = append(reasons, "verify linkage after rebuild")
	}
	return reasons
}
