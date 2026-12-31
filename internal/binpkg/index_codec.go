package binpkg

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/archivecodec"
	"github.com/dsnet/compress/bzip2"
)

// DecodeIndex checks the actual stream before selecting a decoder. Never
// treat an unknown or signed companion as an independent plaintext index.
func DecodeIndex(ctx context.Context, name string, data []byte) ([]byte, string, error) {
	codec := archivecodec.Detect(data)
	if name != "Packages" {
		expected := map[string]string{".gz": "gzip", ".bz2": "bzip2", ".xz": "xz", ".zst": "zstd", ".zstd": "zstd", ".lz4": "lz4", ".lz": "lzip", ".lzo": "lzop"}
		want, ok := expected[filepath.Ext(name)]
		if !ok || strings.TrimSuffix(name, filepath.Ext(name)) != "Packages" || codec != want {
			return nil, "", fmt.Errorf("unsupported or mismatched package index %q", name)
		}
	}
	if len(data) > maxPackagesIndexBytes {
		return nil, "", fmt.Errorf("oversized %s", name)
	}
	if codec == "" {
		return data, "", nil
	}
	reader, finish, err := decodeArchiveReader(ctx, bytes.NewReader(data), codec)
	if err != nil {
		return nil, "", err
	}
	decoded, err := io.ReadAll(io.LimitReader(reader, maxPackagesIndexBytes+1))
	if err = errors.Join(err, finish()); err != nil {
		return nil, "", err
	}
	if len(decoded) > maxPackagesIndexBytes {
		return nil, "", fmt.Errorf("oversized decoded %s", name)
	}
	return decoded, codec, nil
}

func EncodeIndex(ctx context.Context, codec string, data []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch codec {
	case "":
		return data, nil
	case "zstd":
		return compressGPKGZstd(data)
	case "gzip", "bzip2":
		var buf bytes.Buffer
		var w io.WriteCloser
		if codec == "gzip" {
			w = gzip.NewWriter(&buf)
		} else {
			var err error
			w, err = bzip2.NewWriter(&buf, nil)
			if err != nil {
				return nil, err
			}
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	case "xz", "lz4", "lzip", "lzop":
		cmd := exec.CommandContext(ctx, codec, "-c")
		cmd.Stdin = bytes.NewReader(data)
		return cmd.Output()
	default:
		return nil, fmt.Errorf("unsupported index compression %q", codec)
	}
}
