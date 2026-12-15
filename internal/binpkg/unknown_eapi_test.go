package binpkg

import (
	"os"
	"path/filepath"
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

func TestPMSArchiveEAPI(t *testing.T) {
	for _, name := range []string{"7", "8", "9", "09", "10", " 9", "9 ", "9\n", "", "next"} {
		pkg := GPKG{Metadata: map[string][]byte{"EAPI": []byte(name + "\n")}}
		info, err := pkg.Info()
		valid := name == "7" || name == "8" || name == "9"
		if err == nil {
			err = info.CheckLifecycle(false)
		}
		if (err == nil) != valid {
			t.Errorf("EAPI %q: %v, want valid=%t", name, err, valid)
		}
	}
}

func TestPMSCaptureEAPI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "probe.tbz2")
	for _, name := range []string{"7", "8", "9", " 9", "9 ", "09", "10", "", "9\n"} {
		valid := name == "7" || name == "8" || name == "9"
		if err := os.WriteFile(path, buildXPAKMetadata(map[string]string{"EAPI": name, "PF": "probe-1", "CATEGORY": "cat"}), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadInfo(path); (err == nil) != valid {
			t.Errorf("XPAK %q: %v, want valid=%t", name, err, valid)
		}
		if valid {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "EAPI"), []byte(name+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := CreateInstalledGPKG(t.Context(), dir, t.TempDir(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
			t.Errorf("captured installed package with EAPI %q: %v", name, err)
		}
	}
}

func TestPMSArchiveCreationEAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive", "demo.gpkg.tar")
	req := GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: map[string][]byte{"EAPI": []byte("9 \n")}}
	if err := CreateGPKG(t.Context(), req); err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
		t.Fatalf("archive accepted invalid EAPI: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("created output directory: %v", err)
	}
}
