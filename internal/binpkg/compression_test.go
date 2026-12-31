package binpkg

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/archivecodec"
)

// Portage can keep a .tbz2 filename regardless of BINPKG_COMPRESS.
func TestXPAKPayloadCompression(t *testing.T) {
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	if err := writer.WriteHeader(&tar.Header{Name: "file", Size: 4, Mode: 0644}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(writer, "data"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	meta := buildXPAKMetadata(map[string]string{"CATEGORY": "app-test", "PF": "demo-1", "SLOT": "0", "EAPI": "8"})
	for _, codec := range []string{"zstd", "gzip", "bzip2", "xz", "lz4", "lzip", "lzop", "none"} {
		t.Run(codec, func(t *testing.T) {
			payload := archive.Bytes()
			if codec != "none" {
				if _, err := exec.LookPath(codec); err != nil {
					t.Skipf("missing %s", codec)
				}
				cmd := exec.CommandContext(t.Context(), codec, "-c")
				cmd.Stdin = bytes.NewReader(payload)
				var err error
				payload, err = cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "demo-1.tbz2")
			extract := func(data []byte, root string) error {
				if err := os.WriteFile(path, append(bytes.Clone(data), meta...), 0644); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				return Extract(ctx, path, root)
			}
			root := t.TempDir()
			if err := extract(payload, root); err != nil {
				t.Errorf("valid %s: %v", codec, err)
			}
			if data, err := os.ReadFile(filepath.Join(root, "file")); err != nil || string(data) != "data" {
				t.Errorf("payload %q %v", data, err)
			}
			// Inventory and cleanup must also identify the package without
			// inferring the payload format from its .tbz2 suffix.
			if info, err := ReadInfoWithPolicy(t.Context(), path, GPKGPolicy{}); err != nil || info.CPV() != "app-test/demo-1" {
				t.Fatalf("metadata for %s: %+v, %v", codec, info, err)
			}
			cut := len(payload) - 1
			if codec == "none" {
				cut = 514
			}
			if err := extract(payload[:cut], t.TempDir()); err == nil {
				t.Errorf("accepted truncated %s stream", codec)
			}
		})
	}
}

func TestImagePrefixPreservesHardlinksAndRejectsEscapes(t *testing.T) {
	for _, target := range []string{"image/data", "other/data", "image/../data"} {
		var archive bytes.Buffer
		w := tar.NewWriter(&archive)
		for _, header := range []*tar.Header{
			{Name: "image/", Typeflag: tar.TypeDir, Mode: 0755},
			{Name: "image/data", Mode: 0644},
			{Name: "image/linked", Typeflag: tar.TypeLink, Linkname: target},
		} {
			if err := w.WriteHeader(header); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		err := untarPrefixed(&archive, root, DefaultExtractionPolicy, "image")
		if target != "image/data" {
			if err == nil {
				t.Errorf("accepted link target %q", target)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		a, err := os.Stat(filepath.Join(root, "data"))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Stat(filepath.Join(root, "linked"))
		if err != nil || !os.SameFile(a, b) {
			t.Fatalf("lost hardlink: %v", err)
		}
	}
}

func TestCompressedTarRejectsExtraDataAndBoundsPadding(t *testing.T) {
	for _, extra := range [][]byte{{1}, make([]byte, (1<<20)+1)} {
		if err := archivecodec.CheckPadding(bytes.NewReader(extra)); err == nil {
			t.Errorf("accepted %d bytes", len(extra))
		}
	}
}

func BenchmarkGPKGImageExtraction(b *testing.B) {
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	data := bytes.Repeat([]byte("test"), 4096)
	for i := range 256 {
		if err := w.WriteHeader(&tar.Header{Name: fmt.Sprintf("image/file-%d", i), Mode: 0644, Size: int64(len(data))}); err != nil {
			b.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			b.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(256 * len(data)))
	parent := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		root := filepath.Join(parent, strconv.Itoa(i))
		if err := os.Mkdir(root, 0755); err != nil {
			b.Fatal(err)
		}
		if err := untarPrefixed(bytes.NewReader(archive.Bytes()), root, DefaultExtractionPolicy, "image"); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := os.RemoveAll(root); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

func TestBuiltInIndexCodecsWithoutHelpers(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	data := bytes.Repeat([]byte("CPV: sys-apps/example-1\n\n"), 4096)
	for codec, suffix := range map[string]string{"zstd": ".zst", "gzip": ".gz", "bzip2": ".bz2"} {
		t.Run(codec, func(t *testing.T) {
			encoded, err := EncodeIndex(t.Context(), codec, data)
			if err != nil {
				t.Fatal(err)
			}
			name := "Packages" + suffix
			got, detected, err := DecodeIndex(t.Context(), name, encoded)
			if err != nil || detected != codec || !bytes.Equal(got, data) {
				t.Fatalf("index round trip: %s, %d bytes, %v", detected, len(got), err)
			}
			if _, _, err := DecodeIndex(t.Context(), name, encoded[:len(encoded)/2]); err == nil {
				t.Fatal("accepted truncated index")
			}
		})
	}
}

func TestBuiltInRecoveryWithoutHelpers(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	vdb, root := createMockVDB(t, t.TempDir())
	for _, codec := range []string{"bzip2", "zstd"} {
		t.Run(codec, func(t *testing.T) {
			pkg, err := CreateRecoveryArtifact(t.Context(), CaptureRequest{
				VDBEntryPath: vdb, RootDir: root, PackageDir: t.TempDir(),
				Provenance: LegacyCaptureProvenance(), Zstd: codec == "zstd",
			})
			if err != nil {
				t.Fatal(err)
			}
			dst := t.TempDir()
			if err := Extract(t.Context(), pkg, dst); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dst, "etc/mockpkg/config"))
			if err != nil || string(got) != "enabled=true\n" {
				t.Fatal(string(got), err)
			}
		})
	}
}

func TestBuiltInEmptyPackageIndex(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for codec, suffix := range map[string]string{"zstd": ".zst", "gzip": ".gz", "bzip2": ".bz2"} {
		t.Run(codec, func(t *testing.T) {
			encoded, err := EncodeIndex(t.Context(), codec, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, detected, err := DecodeIndex(t.Context(), "Packages"+suffix, encoded)
			if err != nil || detected != codec || len(got) != 0 {
				t.Fatalf("empty %s: %d encoded bytes, %q, %v", codec, len(encoded), got, err)
			}
		})
	}
}
