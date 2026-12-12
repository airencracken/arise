package resolve

import (
	"fmt"
	"strings"
	"testing"
)

func pinnedWorld(n int) (*DepGraph, ResolveConfig) {
	g := makeGraph()
	root := pkg(g, "app-misc/client", "1", "0", "0", false, nil)
	cfg := DefaultResolveConfig()
	cfg.Update, cfg.Deep, cfg.CompleteGraph = true, true, true
	cfg.WorldSet = &WorldSet{Entries: []string{"app-misc/client"}}
	for i := range n {
		first, second := fmt.Sprintf("app-misc/first%d", i), fmt.Sprintf("app-misc/second%d", i)
		cp := fmt.Sprintf("dev-libs/shared%d", i)
		pkg(g, first, "1", "0", "0", false, nil).Rdepend = "=" + cp + "-1"
		pkg(g, second, "1", "0", "0", false, nil).Rdepend = "=" + cp + "-2"
		pkg(g, cp, "1", "0", "0", false, nil)
		pkg(g, cp, "2", "0", "0", false, nil)
		root.Rdepend += " || ( " + first + " " + second + " )"
		cfg.WorldSet.Entries = append(cfg.WorldSet.Entries, "="+cp+"-2")
	}
	return g, cfg
}

func TestWorldPinsGuideIndependentAlternatives(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		g, cfg := pinnedWorld(20)
		if reverse {
			cfg.WorldSet.Entries = append(cfg.WorldSet.Entries[1:], "app-misc/client")
		}
		cfg.Backtrack = 1
		result, err := Resolve(g, []string{"@world"}, cfg)
		if err != nil || !result.Verified || len(result.Install) != 41 || result.BacktrackLevel != 0 || len(result.Uninstall) != 0 {
			t.Fatalf("pins first=%t: %v retries=%d conflicts=%v", reverse, err, result.BacktrackLevel, result.Conflicts)
		}
		for _, action := range result.Install {
			cp := action.Atom.CP()
			if strings.HasPrefix(cp, "app-misc/first") || strings.HasPrefix(cp, "dev-libs/") && action.Atom.Version.Raw != "2" {
				t.Fatalf("unexpected action %s", action.Atom)
			}
		}
	}
}

func TestWorldPinsPreserveValidFirstChoice(t *testing.T) {
	for _, dep := range []string{"unused? ( =dev-libs/shared0-1 )", "|| ( =dev-libs/shared0-2 =dev-libs/shared0-1 )", "!=dev-libs/shared0-1", "=dev-libs/shared0-1:1"} {
		g, cfg := pinnedWorld(1)
		g.Packages["app-misc/first0"].GetVersion("1").Rdepend = dep
		if strings.HasSuffix(dep, ":1") {
			g.Packages["dev-libs/shared0"].GetVersion("1").Slot = "1"
		}
		result, err := Resolve(g, []string{"@world"}, cfg)
		if err != nil || !result.Verified || !strings.Contains(fmt.Sprint(collectCPV(result.Install)), "app-misc/first0-1") {
			t.Errorf("%s: %v plan=%v", dep, err, collectCPV(result.Install))
		}
	}
}

func BenchmarkPinnedWorld(b *testing.B) {
	g, cfg := pinnedWorld(20)
	cfg.Backtrack = 50
	b.ReportAllocs()
	for b.Loop() {
		result, err := Resolve(g, []string{"@world"}, cfg)
		if err != nil || !result.Verified || len(result.Install) != 41 {
			b.Fatalf("invalid plan %v", err)
		}
		b.ReportMetric(float64(result.BacktrackLevel), "retries/op")
	}
}

func bridgePins(n int) (*DepGraph, ResolveConfig) {
	g, cfg := pinnedWorld(n)
	for i := range n {
		bridge := fmt.Sprintf("dev-libs/bridge%d", i)
		first := g.Packages[fmt.Sprintf("app-misc/first%d", i)].GetVersion("1")
		pkg(g, bridge, "1", "0", "0", false, nil).Rdepend = first.Rdepend
		first.Rdepend = bridge
	}
	return g, cfg
}

func TestRepairsRespectDirectAndTransitivePins(t *testing.T) {
	for _, mode := range []string{"world", "direct", "range", "slot"} {
		t.Run(mode, func(t *testing.T) {
			g, cfg := bridgePins(10)
			targets := []string{"@world"}
			if mode == "direct" {
				targets = cfg.WorldSet.Entries
				cfg.WorldSet = nil
			}
			for i := range 10 {
				if mode == "range" {
					cfg.WorldSet.Entries[i+1] = ">" + cfg.WorldSet.Entries[i+1]
				}
				if mode == "slot" {
					cp := fmt.Sprintf("dev-libs/shared%d", i)
					pkg(g, cp, "3", "3", "3", false, nil)
					cfg.WorldSet.Entries[i+1] += ":0"
					g.Packages[fmt.Sprintf("dev-libs/bridge%d", i)].GetVersion("1").Rdepend += ":0"
				}
			}
			cfg.Backtrack = 1
			result, err := Resolve(g, targets, cfg)
			if err != nil || !result.Verified || len(result.Install) != 21 || len(result.Uninstall) != 0 || result.BacktrackLevel != 0 {
				t.Fatalf("verified=%t retries=%d install=%d err=%v", result.Verified, result.BacktrackLevel, len(result.Install), err)
			}
		})
	}
}

func BenchmarkBridgeRepair(b *testing.B) {
	g, cfg := bridgePins(6)
	cfg.Backtrack = 128
	b.ReportAllocs()
	for b.Loop() {
		result, err := Resolve(g, []string{"@world"}, cfg)
		if err != nil || !result.Verified || len(result.Install) != 13 {
			b.Fatalf("bad result %v retries=%d", err, result.BacktrackLevel)
		}
		b.ReportMetric(float64(result.BacktrackLevel), "retries/op")
	}
}
func TestMalformedWorldEntryBlocksPartialPlan(t *testing.T) {
	g, cfg := pinnedWorld(1)
	cfg.WorldSet.Entries = append(cfg.WorldSet.Entries, "$invalid")
	result, err := Resolve(g, []string{"@world"}, cfg)
	if err == nil || !strings.Contains(err.Error(), "arise maintain world --check") || result != nil && (result.Verified || len(result.Install) != 0) {
		t.Fatalf("unsafe partial plan: %+v, %v", result, err)
	}
}

func TestRetainedAlternativeSharedByTwoWorldConsumers(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-libs/shared", "1", "0", "0", false, nil)
	pkg(g, "dev-libs/shared", "2", "0", "0", true, nil)
	pkg(g, "app-misc/first", "1", "0", "0", false, nil).Rdepend = "=dev-libs/shared-1"
	pkg(g, "app-misc/second", "1", "0", "0", true, nil).Rdepend = "=dev-libs/shared-2"
	pkg(g, "app-misc/client", "1", "0", "0", true, nil).Rdepend = "|| ( app-misc/first app-misc/second )"
	pkg(g, "app-misc/other", "1", "0", "0", true, nil).Rdepend = "app-misc/second"
	cfg := DefaultResolveConfig()
	cfg.Update, cfg.Deep, cfg.CompleteGraph = true, true, true
	cfg.WorldSet = &WorldSet{Entries: []string{"app-misc/client", "app-misc/other"}}
	result, err := Resolve(g, []string{"@world"}, cfg)
	if err != nil || !result.Verified || len(result.Install)+len(result.Uninstall) != 0 {
		t.Fatalf("unnecessary change: %+v %v", result, err)
	}
}
