package resolve

import (
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestPortageBinaryRuntimeReduction(t *testing.T) {
	flags := map[string]bool{"unicode": true}
	const source = "sys-libs/ncurses:0=[unicode(+)?] bfd? ( dev-libs/extra ) !bfd? ( sys-libs/libcap )"
	const reduced = "sys-libs/ncurses:0/6=[unicode(+)] sys-libs/libcap"
	for _, tc := range []struct {
		want  bool
		built string
	}{
		{true, reduced},
		{true, reduced + " >=sys-libs/glibc-2.43-r2"},
		{true, reduced + " >=sys-libs/musl-1.2"},
		{false, reduced + " >=dev-libs/other-2"},
		{false, reduced + " >=sys-libs/glibc-2.43-r2 !sys-apps/foo"},
		{false, "sys-libs/ncurses:0/6="},
		{false, "sys-libs/ncurses:0/6=[-unicode(+)] sys-libs/libcap"},
		{false, "sys-libs/ncurses:1/6=[unicode(+)] sys-libs/libcap"},
		{false, "sys-libs/ncurses:0/6=[unicode(+)] dev-libs/extra"},
		{false, "|| ( " + reduced + " )"},
	} {
		if got := matchesBuiltField(source, tc.built, "8", flags, flags, DepTypeRuntime); got != tc.want {
			t.Errorf("match %q = %v", tc.built, got)
		}
	}
	for _, source := range []string{"|| ( sys-libs/libcap dev-libs/b )", "!sys-libs/libcap", "sys-libs/libcap (", "sys-libs/libcap:0/3="} {
		if matchesBuiltField(source, "sys-libs/libcap", "8", flags, flags, DepTypeRuntime) {
			t.Errorf("unsafe reduction of %q", source)
		}
	}
	if matchesBuiltField("kernel_linux? ( sys-libs/libcap )", "", "8", flags, map[string]bool{"kernel_linux": true}, DepTypeRuntime) {
		t.Fatal("dropped dependency guarded by a mismatched implicit flag")
	}
}

func TestPortageBinaryRuntimePlan(t *testing.T) {
	for _, scenario := range []string{"ok", "different ABI", "old libc", "missing install dependency", "unsigned", "different USE", "different EAPI"} {
		t.Run(scenario, func(t *testing.T) {
			g := makeGraph()
			demo := pkg(g, "app-misc/demo", "1", "0", "0", false, map[string]bool{"foo": true})
			demo.IUse, demo.EAPI, demo.DependencyMetadataKnown = "+foo", "8", true
			demo.Rdepend = "dev-libs/provider:="
			demo.Idepend = "foo? ( sys-libs/libcap )"
			pkg(g, "dev-libs/provider", "1", "0", "6", true, nil)
			pkg(g, "sys-libs/glibc", "2.43", "0", "0", true, nil)
			if scenario != "missing install dependency" {
				pkg(g, "sys-libs/libcap", "1", "0", "0", true, nil)
			}
			cfg := DefaultResolveConfig()
			cfg.SignedBinaryHooks, cfg.UsePkgOnly, cfg.BinpkgDir = scenario != "unsigned", true, t.TempDir()
			info := &binpkg.BinPkgInfo{Category: "app-misc", Package: "demo", Version: "1", Slot: "0", Path: "/cache/demo-1-1.gpkg.tar", EAPI: "8", Use: "foo",
				RuntimeDeps: binpkg.RuntimeDependencies{RDepend: "dev-libs/provider:0/6= >=sys-libs/glibc-2.43", IDepend: "sys-libs/libcap"}}
			switch scenario {
			case "different ABI":
				info.RuntimeDeps.RDepend = "dev-libs/provider:0/7= >=sys-libs/glibc-2.43"
			case "old libc":
				info.RuntimeDeps.RDepend = "dev-libs/provider:0/6= >=sys-libs/glibc-2.44"
			case "different USE":
				info.Use = ""
			case "different EAPI":
				info.EAPI = "9"
			}
			cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{info}
			result, err := Resolve(g, []string{"app-misc/demo"}, cfg)
			if scenario != "ok" {
				if err == nil && result.Verified {
					t.Fatalf("unsafe binary plan %+v", result.Install)
				}
				return
			}
			if err != nil || !result.Verified || len(result.Install) != 1 {
				t.Fatalf("plan %v: %+v", err, result)
			}
			a := result.Install[0]
			if !a.RemoteBinary || a.BinaryRuntime == nil || *a.BinaryRuntime != info.RuntimeDeps || a.BinaryMetadataSHA256 != info.SelectionSHA256() {
				t.Fatal("binary constraints lost", a)
			}
		})
	}
}
