package binpkg

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLocalLookupLazyConcurrentAndPlanScoped(t *testing.T) {
	root, image := t.TempDir(), t.TempDir()
	write := func(rel, pf string) string {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		meta := map[string][]byte{"CATEGORY": []byte("cat"), "PF": []byte(pf), "SLOT": []byte("0"), "EAPI": []byte("8")}
		if err := CreateGPKG(t.Context(), GPKGCreateRequest{Path: path, Basename: pf, ImageRoot: image, Metadata: meta}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := write("cat/demo/demo-1-r2-10.gpkg.tar", "demo-1-r2")
	write("cat/flat-2.gpkg.tar", "flat-2")
	write("binhost-1.gpkg.tar", "binhost-1")
	write(".hidden-1.gpkg.tar", "binhost-1")
	if err := os.Symlink(path, filepath.Join(root, "alias.gpkg.tar")); err != nil {
		t.Fatal(err)
	}
	write("cat/custom/custom-test.gpkg.tar", "custom-1")
	write("cat/fake/fake-1-1.gpkg.tar", "other-1")
	write("cat/.hidden/demo-2.gpkg.tar", "demo-2")
	if err := os.Symlink(path, filepath.Join(root, "cat/demo/demo-1-r2-11.gpkg.tar")); err != nil {
		t.Fatal(err)
	}
	if got, err := NewLocalLookupWithPolicy(t.Context(), root, SignaturePolicy(true, ""))("cat/demo"); err != nil || len(got) != 0 {
		t.Fatalf("accepted unsigned archive: %v %v", got, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replace := func(content []byte) {
		if err := os.WriteFile(path, content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	replace(nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lookup := NewLocalLookup(ctx, root)
	for _, cp := range []string{"cat/flat", "cat/custom", "cat/binhost"} {
		if got, err := lookup(cp); err != nil || len(got) != 1 || got[0].CP() != cp {
			t.Fatalf("fallback %s: %v %v", cp, got, err)
		}
	}
	if got, err := lookup("cat/fake"); err != nil || len(got) != 0 {
		t.Fatalf("trusted path without matching metadata: %v %v", got, err)
	}
	// The earlier lookups must not have tried to read the unrelated file.
	replace(data)
	t.Run("hosted path does not hide a separate local build", func(t *testing.T) {
		other := write("cat/demo/demo-1-r2-12.gpkg.tar", "demo-1-r2")
		plan := NewLocalLookupForPlan(ctx, root, []*BinPkgInfo{{Path: path}})
		if got, err := plan("cat/demo"); err != nil || len(got) != 1 || got[0].Path != other {
			t.Fatalf("independent local archives: %v %v", got, err)
		}
		if err := os.Remove(other); err != nil {
			t.Fatal(err)
		}
	})
	results := make(chan *BinPkgInfo, 8)
	for range cap(results) {
		go func() {
			got, err := lookup("cat/demo")
			if err != nil || len(got) != 1 {
				results <- nil
				return
			}
			results <- got[0]
		}()
	}
	var first *BinPkgInfo
	for range cap(results) {
		pkg := <-results
		if pkg == nil || pkg.CPV() != "cat/demo-1-r2" || first != nil && pkg != first {
			t.Fatalf("expected one shared archive read: %v", pkg)
		}
		first = pkg
	}
	replace(nil)
	if got, err := NewLocalLookup(ctx, root)("cat/demo"); err != nil || len(got) != 0 {
		t.Fatalf("stale archive across plans: %v %v", got, err)
	}
	cancel()
	if _, err := lookup("cat/demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cached result ignored cancellation: %v", err)
	}
}

// TestLocalLookupParity compares a read-only cache against the exhaustive
// inventory. Supply a static PKGDIR to exercise actual Portage archive layouts.
func TestLocalLookupParity(t *testing.T) {
	root := os.Getenv("ARISE_TEST_PKGDIR")
	if root == "" {
		t.Skip("set ARISE_TEST_PKGDIR to check an existing binary cache")
	}
	packages, err := ListAvailable(root)
	if err != nil || len(packages) == 0 {
		t.Fatalf("exhaustive inventory of %s: %d packages, %v", root, len(packages), err)
	}
	want := make(map[string]map[string]*BinPkgInfo)
	for _, pkg := range packages {
		if want[pkg.CP()] == nil {
			want[pkg.CP()] = make(map[string]*BinPkgInfo)
		}
		want[pkg.CP()][pkg.Path] = pkg
	}
	lookup := NewLocalLookup(t.Context(), root)
	for cp, paths := range want {
		got, err := lookup(cp)
		if err != nil || len(got) != len(paths) {
			t.Errorf("%s: got %d archives, want %d, error %v", cp, len(got), len(paths), err)
			continue
		}
		for _, pkg := range got {
			if !reflect.DeepEqual(paths[pkg.Path], pkg) {
				t.Errorf("%s: metadata differs for %s", cp, pkg.Path)
			}
			delete(paths, pkg.Path)
		}
	}
	t.Logf("compared %d archives across %d packages", len(packages), len(want))
}

func TestArchiveGroupLegacyAndMultiInstancePaths(t *testing.T) {
	root := t.TempDir()
	for path, want := range map[string]string{
		"net-libs/libpsl-0.21.5.tbz2":            "net-libs/libpsl",
		"net-libs/glib-networking-2.80.1-r1.txz": "net-libs/glib-networking",
		"cat/my-pkg/my-pkg-1.0-r2-4.gpkg.tar":    "cat/my-pkg",
		"cat/my-pkg/my-pkg-1.0-r2-4.xpak":        "cat/my-pkg",
		"cat/backup.tbz2":                        "",
		"cat/custom/custom-backup.gpkg.tar":      "",
		"cat/extra/my-pkg-1.tbz2":                "",
	} {
		if got := archiveGroup(root, filepath.Join(root, path)); got != want {
			t.Errorf("group %s = %q, want %q", path, got, want)
		}
	}
}
