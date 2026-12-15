package binpkg

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGPKGStream(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.Mkdir(image, 0755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 3<<20+137)
	if _, err := rand.New(rand.NewSource(42)).Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "payload"), data, 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "pkg.gpkg.tar")
	req := GPKGCreateRequest{Path: path, Basename: strings.Repeat("p", 134) + "-1", ImageRoot: image, Metadata: map[string][]byte{"EAPI": []byte("9\n")}}
	if err := CreateGPKG(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := ExtractGPKG(t.Context(), path, dst, GPKGPolicy{Extraction: DefaultExtractionPolicy}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "payload")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("extracted %d bytes: %v", len(got), err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req.SignManifest = func(_ context.Context, manifest []byte) ([]byte, error) {
		cancel()
		return append(manifest, '\n'), nil
	}
	if err := CreateGPKG(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled publication: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("previous archive replaced: %v", err)
	}
	if files, err := os.ReadDir(base); err != nil || len(files) != 2 {
		t.Fatalf("stale files: %v %v", files, err)
	}
}

func BenchmarkGPKGCreation(b *testing.B) {
	for _, size := range []int64{1 << 20, 64 << 20} {
		name := "1MiB"
		if size > 1<<20 {
			name = "64MiB"
		}
		b.Run(name, func(b *testing.B) {
			root := b.TempDir()
			image := filepath.Join(root, "image")
			if err := os.Mkdir(image, 0755); err != nil {
				b.Fatal(err)
			}
			file := filepath.Join(image, "sparse")
			if err := os.WriteFile(file, nil, 0644); err != nil {
				b.Fatal(err)
			}
			if err := os.Truncate(file, size); err != nil {
				b.Fatal(err)
			}
			req := GPKGCreateRequest{Path: filepath.Join(root, "pkg.gpkg.tar"), Basename: "pkg-1", ImageRoot: image, Metadata: map[string][]byte{"EAPI": []byte("9\n")}}
			b.ReportAllocs()
			b.SetBytes(size)
			b.ResetTimer()
			for b.Loop() {
				if err := CreateGPKG(b.Context(), req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestGPKGOutputInsideImage(t *testing.T) {
	image := t.TempDir()
	path := filepath.Join(image, "probe-1.gpkg.tar")
	req := GPKGCreateRequest{Path: path, Basename: "probe-1", ImageRoot: image, Metadata: map[string][]byte{"EAPI": []byte("9\n")}}
	if err := CreateGPKG(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := ExtractGPKG(t.Context(), path, dst, GPKGPolicy{Extraction: DefaultExtractionPolicy}); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
		t.Fatalf("archive contains its own staging file: %v %v", entries, err)
	}
}
