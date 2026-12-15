package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestPrefixBinaryVisibility(t *testing.T) {
	cfg, eb := prefixFixture(t)
	cfg.BuildOnly, cfg.BuildPackage = true, true
	cfg.PackageDir = filepath.Join(t.TempDir(), "binpkgs")
	source := `EAPI=8
SLOT=0
IUSE="+ssl -other"
DESCRIPTION="Prefix package"
arch=amd64
KEYWORDS="${arch}
	~arm64"
LICENSE="MIT"
S="${WORKDIR}"
pkg_setup() { [[ $MERGE_TYPE == buildonly ]] || die "wrong build mode"; }
src_install() {
	echo payload > payload
	insinto /usr/share/probe
	doins payload
}
`
	if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
		t.Fatal(err)
	}
	index, err := binpkg.ReadPackagesIndex(filepath.Join(cfg.PackageDir, "Packages"))
	if err != nil || len(index.Packages) != 1 {
		t.Fatalf("index: %v %v", index, err)
	}
	entry := index.Packages[0]
	meta, err := binpkg.ReadMetadata(t.Context(), filepath.Join(cfg.PackageDir, entry["PATH"]))
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"IUSE_EFFECTIVE": "other ssl", "EPREFIX": "/opt/test prefix", "KEYWORDS": "amd64 ~arm64", "LICENSE": "MIT", "DESCRIPTION": "Prefix package"} {
		if got := strings.Join(strings.Fields(string(meta[key])), " "); got != want || entry[key] != want {
			t.Errorf("%s: GPKG %q index %q, want %q", key, got, entry[key], want)
		}
	}
}
