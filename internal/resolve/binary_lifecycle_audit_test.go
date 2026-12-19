package resolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestBinaryLifecycleCandidateFallsBackOrRejects(t *testing.T) {
	for _, only := range []bool{false, true} {
		g := makeGraph()
		pkg(g, "app-misc/demo", "1", "0", "0", false, nil)
		cfg := DefaultResolveConfig()
		cfg.UsePkg, cfg.UsePkgOnly, cfg.BinpkgDir = true, only, t.TempDir()
		cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "0", DefinedPhases: "postinst", Path: "/unused"}}
		result, err := Resolve(g, []string{"app-misc/demo"}, cfg)
		if only {
			if err == nil || !strings.Contains(err.Error(), "unsupported lifecycle") {
				t.Fatalf("binary-only ignored hook: %#v, %v", result, err)
			}
		} else if err != nil || !result.Verified || len(result.Install) != 1 || result.Install[0].MergeType != "source" {
			t.Fatalf("optional binary did not fall back to source: %#v, %v", result, err)
		}
	}
}

func TestPortageGPKGNeedsSignedHookPolicy(t *testing.T) {
	g := makeGraph()
	pkg(g, "app-misc/demo", "1", "0", "0", false, nil)
	cfg := DefaultResolveConfig()
	cfg.UsePkgOnly, cfg.BinpkgDir = true, t.TempDir()
	cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "0", DefinedPhases: "postinst postrm setup", Path: "/cache/demo-1-1.gpkg.tar"}}
	if _, err := Resolve(g, []string{"app-misc/demo"}, cfg); err == nil || !strings.Contains(err.Error(), "--binpkg-require-signature") {
		t.Fatalf("unsigned hook policy: %v", err)
	}
	cfg.SignedBinaryHooks = true
	r, err := Resolve(g, []string{"app-misc/demo"}, cfg)
	if err != nil || !r.Verified || len(r.Install) != 1 || !r.Install[0].RemoteBinary || r.Install[0].BinaryMetadataSHA256 == "" {
		t.Fatalf("signed selection: %+v %v", r, err)
	}
}

func TestBinaryOnlyUsesOlderRunnableBuildOfSameVersion(t *testing.T) {
	g := makeGraph()
	pkg(g, "app-misc/demo", "1", "0", "0", false, nil)
	cfg := DefaultResolveConfig()
	cfg.UsePkgOnly, cfg.BinpkgDir = true, t.TempDir()
	// A newer local build also needs a hook. Neither it nor the newest
	// remote instance should hide a compatible build of this CPV.
	dir := filepath.Join(cfg.BinpkgDir, "app-misc", "demo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{
		Path: filepath.Join(dir, "demo-1-13.gpkg.tar"), Basename: "demo-1", ImageRoot: t.TempDir(),
		Metadata: map[string][]byte{"PF": []byte("demo-1"), "CATEGORY": []byte("app-misc"), "EAPI": []byte("8"), "SLOT": []byte("0"), "BUILD_ID": []byte("13"), "DEFINED_PHASES": []byte("postinst")},
	}); err != nil {
		t.Fatal(err)
	}
	cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{
		{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "0", BuildID: "12", Path: "unsupported", DefinedPhases: "pkg_setup"},
		{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "1", BuildID: "11", Path: "incompatible"},
		{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "0", BuildID: "10", Path: "runnable"},
		{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "0", BuildID: "9", Path: "older"},
	}
	result, err := Resolve(g, []string{"app-misc/demo"}, cfg)
	if err != nil || !result.Verified || len(result.Install) != 1 || !result.Install[0].RemoteBinary || result.Install[0].BinaryPath != "runnable" {
		t.Fatalf("failed to choose eligible instance: %v %+v", err, result.Install)
	}
}
