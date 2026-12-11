package binpkg

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	write("cat/custom/custom-test.gpkg.tar", "custom-1")
	write("cat/fake/fake-1-1.gpkg.tar", "other-1")
	write("cat/.hidden/demo-2.gpkg.tar", "demo-2")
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
	for _, cp := range []string{"cat/flat", "cat/custom"} {
		if got, err := lookup(cp); err != nil || len(got) != 1 || got[0].CP() != cp {
			t.Fatalf("fallback %s: %v %v", cp, got, err)
		}
	}
	if got, err := lookup("cat/fake"); err != nil || len(got) != 0 {
		t.Fatalf("trusted path without matching metadata: %v %v", got, err)
	}
	// The earlier lookups must not have tried to read the unrelated file.
	replace(data)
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
