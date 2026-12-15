package binpkg

import (
	"strings"
	"testing"
)

func TestPMSUnknownBinaryEAPI(t *testing.T) {
	for _, name := range []string{"7", "8", "9", "09", "10", "-1", "next"} {
		t.Run(name, func(t *testing.T) {
			valid := name == "7" || name == "8" || name == "9"
			entry := PackageIndexEntry{"CPV": "cat/pkg-1", "PATH": "cat/pkg-1.gpkg.tar", "EAPI": name, "SIZE": "1", "SLOT": "0", "SHA512": strings.Repeat("0", 128)}
			if _, err := PackageInfoFromIndex(entry, t.TempDir()); (err == nil) != valid {
				t.Errorf("advertised EAPI %q: %v", name, err)
			}
			p := &BinPkgInfo{Category: "cat", Package: "pkg", Version: "1", Slot: "0", EAPI: name}
			if err := p.CheckLifecycle(false); (err == nil) != valid {
				t.Errorf("hookless binary %q: %v", name, err)
			}
			got, err := FindCompatibleCandidate([]*BinPkgInfo{p}, "cat/pkg", CompatibilityPolicy{})
			if (got != nil) != valid {
				t.Errorf("binary selection %q: %v, %v", name, got, err)
			}
		})
	}
}
