package resolve

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestBinaryDependencyDrift(t *testing.T) {
	for _, scenario := range []string{"fallback", "only", "older", "conditional"} {
		t.Run(scenario, func(t *testing.T) {
			g := makeGraph()
			demo := pkg(g, "app-misc/demo", "1", "0", "0", false, nil)
			demo.Rdepend = "dev-libs/new"
			pkg(g, "dev-libs/new", "1", "0", "0", true, nil)
			cfg := DefaultResolveConfig()
			cfg.UsePkg, cfg.UsePkgOnly, cfg.BinpkgDir = true, scenario != "fallback", t.TempDir()
			bad := &binpkg.BinPkgInfo{Category: "app-misc", Package: "demo", Version: "1", Slot: "0", Path: "bad", BuildID: "9", RuntimeDeps: binpkg.RuntimeDependencies{RDepend: "dev-libs/old"}}
			cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{bad}
			if scenario == "older" {
				good := *bad
				good.BuildID, good.Path, good.RuntimeDeps.RDepend = "8", "good", " dev-libs/new "
				cfg.RemoteBinpkgs = append(cfg.RemoteBinpkgs, &good)
			}
			if scenario == "conditional" {
				demo.Rdepend = "foo? ( dev-libs/new )"
				demo.IUse = "foo"
				bad.RuntimeDeps.RDepend = demo.Rdepend
				bad.Use = "foo"
			}
			result, err := Resolve(g, []string{"app-misc/demo"}, cfg)
			if scenario == "only" || scenario == "conditional" {
				if err == nil || !strings.Contains(err.Error(), "dependenc") {
					t.Fatalf("unsafe dependencies accepted: %v", err)
				}
				return
			}
			if err != nil || !result.Verified || len(result.Install) != 1 {
				t.Fatalf("plan: %v %v", err, result)
			}
			if scenario == "older" && (result.Install[0].BinaryPath != "good" || result.Install[0].BinaryMetadataSHA256 != cfg.RemoteBinpkgs[1].SelectionSHA256()) || scenario == "fallback" && result.Install[0].MergeType != "source" {
				t.Fatalf("wrong build: %+v", result.Install)
			}
		})
	}
}
