package installedquery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMatchAndBestHonorVersionsSlotsRepositoriesAndUse(t *testing.T) {
	vdb := t.TempDir()
	add := func(pf, slot, repo, use, iuse string) {
		t.Helper()
		path := filepath.Join(vdb, "dev-libs", pf)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"SLOT": slot, "repository": repo, "USE": use, "IUSE": iuse} {
			if err := os.WriteFile(filepath.Join(path, name), []byte(value+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("sample-1", "0/1", "gentoo", "ssl", "ssl debug")
	add("sample-2", "0/2", "overlay", "debug", "ssl debug")

	for query, want := range map[string]bool{
		"dev-libs/sample": true, ">=dev-libs/sample-2": true,
		"dev-libs/sample:0/1::gentoo[ssl,-debug]": true,
		"dev-libs/sample[ssl,debug]":              false,
		"dev-libs/sample[missing(+)]":             true,
		"dev-libs/sample[missing]":                false,
	} {
		got, err := Match(vdb, query, nil)
		if err != nil {
			t.Fatalf("Match(%q): %v", query, err)
		}
		if got != want {
			t.Errorf("Match(%q) = %t, want %t", query, got, want)
		}
	}
	best, err := Best(vdb, "dev-libs/sample:0", nil)
	if err != nil || best != "dev-libs/sample-2" {
		t.Fatalf("Best = %q, %v", best, err)
	}
}

func TestConditionalUseDependenciesUseCallerState(t *testing.T) {
	vdb := t.TempDir()
	path := filepath.Join(vdb, "dev-libs", "sample-1")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"SLOT": "0", "repository": "gentoo", "USE": "ssl", "IUSE": "ssl"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Match(vdb, "dev-libs/sample[ssl?]", map[string]bool{"ssl": true})
	if err != nil || !got {
		t.Fatalf("enabled conditional = %t, %v", got, err)
	}
	got, err = Match(vdb, "dev-libs/sample[ssl=]", map[string]bool{"ssl": false})
	if err != nil || got {
		t.Fatalf("disabled equality = %t, %v", got, err)
	}
}

func TestPMSInstalledImplicitFlags(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cat/pkg-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for file, value := range map[string]string{"IUSE": "+ssl", "USE": "ssl prefix", "IUSE_EFFECTIVE": "arm64 prefix ssl"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]bool{"cat/pkg[prefix]": true, "cat/pkg[-arm64]": true, "cat/pkg[-other]": false, "cat/pkg[arm64(+)]": false} {
		if got, err := Match(root, query, nil); err != nil || got != want {
			t.Errorf("%s=%v %v", query, got, err)
		}
	}
}

func TestPMSUnknownInstalledEAPI(t *testing.T) {
	root := t.TempDir()
	for ver, level := range map[string]string{"1": "8", "2": "09", "3": "10"} {
		dir := filepath.Join(root, "cat", "tool-"+ver)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "EAPI"), []byte(level+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if best, err := Best(root, "cat/tool", nil); err != nil || best != "cat/tool-1" {
		t.Fatalf("best=%q: %v", best, err)
	}
}

func TestPMSInstalledVersionComponents(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "cat", "tool-1.2-r3")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "SLOT"), []byte("1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]bool{"~cat/tool-01.2:1/1": true, "=cat/tool-01.2*": true, "=cat/tool-1.20*": false, "cat/tool:1/2": false} {
		if got, err := Match(root, q, nil); err != nil || got != want {
			t.Errorf("%s: got %v %v, want %v", q, got, err, want)
		}
	}
}
