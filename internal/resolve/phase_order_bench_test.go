package resolve

import (
	"fmt"
	"testing"
)

// Exercise per-version metadata and parallel barriers, both of
// which are invisible to a benchmark using package-level edges alone.
func BenchmarkPhaseSchedule(b *testing.B) {
	for _, n := range []int{32, 512} {
		b.Run(fmt.Sprintf("actions=%d", n), func(b *testing.B) {
			g := makeGraph()
			var actions []PkgAction
			for i := 0; i < n; i++ {
				cp := fmt.Sprintf("cat/item%d", i)
				vi := pkg(g, cp, "1", "0", "0", false, nil)
				vi.EAPI, vi.DependencyMetadataKnown = "8", true
				if i > 0 {
					vi.Rdepend = fmt.Sprintf("cat/item%d", i-1)
					vi.Bdepend = fmt.Sprintf("cat/item%d", i/2)
				}
				actions = append(actions, PkgAction{Atom: mustParse(cp + "-1"), Slot: "0", EAPI: "8"})
			}
			r := &resolver{graph: g, config: DefaultResolveConfig()}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				sorted := r.sortPlannedActions(actions)
				r.validatePlanOrder(sorted)
				if len(r.conflicts) != 0 || len(sorted) != n || len(sorted[n-1].Prerequisites) != 2 {
					b.Fatal("incomplete schedule", r.conflicts)
				}
			}
		})
	}
}

// Request the oldest provider first, so rescanning every pending consumer
// after each decision would take a quadratic number of dependency checks.
func BenchmarkUnmergeChain(b *testing.B) {
	for _, n := range []int{32, 512, 2048} {
		b.Run(fmt.Sprintf("actions=%d", n), func(b *testing.B) {
			g := makeGraph()
			var actions []PkgAction
			for i := range n {
				cp := fmt.Sprintf("cat/item%d", i)
				v := pkg(g, cp, "1", "0", "0", true, nil)
				v.InstalledEAPI, v.InstalledDepsKnown = "9", true
				if i > 0 {
					v.InstalledRdepend = fmt.Sprintf("cat/item%d", i-1)
				}
				actions = append(actions, PkgAction{Atom: mustParse(cp + "-1"), Action: "uninstall"})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				order, err := OrderUninstalls(g, actions, nil)
				if err != nil || len(order) != n || order[0].Atom != actions[n-1].Atom || order[n-1].Atom != actions[0].Atom {
					b.Fatalf("missing or unsafe chain: %v", err)
				}
			}
		})
	}
}
