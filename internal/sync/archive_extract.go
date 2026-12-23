package sync

import (
	"archive/tar"
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/archivecodec"
	"github.com/airencracken/arise/internal/atom"
)

const (
	maxOverlayEntries = 500_000
	maxOverlayFile    = 64 << 20
	maxOverlaySize    = 2 << 30
)

type overlayWriter struct {
	ctx     context.Context
	dir     string
	entries int
	total   int64
	root    string
}

func unpackOverlay(ctx context.Context, archive, dir string, isZip bool) (string, error) {
	w := overlayWriter{ctx: ctx, dir: dir}
	if err := os.Mkdir(dir, 0755); err != nil {
		return "", err
	}
	var err error
	if isZip {
		err = w.unzip(archive)
	} else {
		err = w.untar(archive)
	}
	if err != nil {
		return "", err
	}
	if w.root == "" {
		return "", errors.New("missing profiles/repo_name")
	}
	// Strip only unambiguous wrappers, including GitHub's repo-branch/.
	for child := w.root; child != dir; child = filepath.Dir(child) {
		entries, err := os.ReadDir(filepath.Dir(child))
		if err != nil || len(entries) != 1 {
			return "", errors.New("archive contains files outside the repository root")
		}
	}
	return w.root, nil
}

func (w *overlayWriter) add(name string, mode os.FileMode, size int64, src io.Reader) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	w.entries++
	if w.entries > maxOverlayEntries || size < 0 || size > maxOverlayFile || w.total+size > maxOverlaySize {
		return fmt.Errorf("repository archive exceeds extraction limits at %q", name)
	}
	w.total += size
	if !filepath.IsLocal(name) || strings.ContainsAny(name, "\\\x00\r\n") || len(name) > 4096 || strings.Count(name, "/") > 64 {
		return fmt.Errorf("unsafe archive path %q", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		switch part {
		case "..", ".git", ".svn", ".hg", "CVS", ".info":
			return fmt.Errorf("unsafe or reserved archive path %q", name)
		}
	}
	path := filepath.Join(w.dir, name)
	if mode.IsDir() && size == 0 {
		return os.MkdirAll(path, 0755)
	}
	if !mode.IsRegular() {
		return fmt.Errorf("unsupported archive member %q", name)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	// Only create new, ordinary files. Never restore ownership, privileged
	// mode bits, links, or devices from a downloaded tree.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644|mode.Perm()&0111)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(archiveReader{w.ctx, src}, size+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("archive size mismatch for %q", name)
	}
	if filepath.Base(path) == "repo_name" && filepath.Base(filepath.Dir(path)) == "profiles" {
		if w.root != "" {
			return errors.New("multiple repository roots in archive")
		}
		if size > 4096 {
			return errors.New("oversized profiles/repo_name")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !atom.ValidRepositoryName(strings.TrimSuffix(string(data), "\n")) {
			return errors.New("invalid profiles/repo_name")
		}
		w.root = filepath.Dir(filepath.Dir(path))
	}
	return nil
}

func (w *overlayWriter) unzip(path string) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer r.Close()
	if len(r.File) > maxOverlayEntries {
		return errors.New("too many repository archive entries")
	}
	for _, member := range r.File {
		src, err := member.Open()
		if err != nil {
			return err
		}
		err = w.add(member.Name, member.Mode(), int64(member.UncompressedSize64), src)
		if err = errors.Join(err, src.Close()); err != nil {
			return err
		}
	}
	return nil
}

func (w *overlayWriter) untar(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var header [10]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return err
	}
	reader, finish, err := archivecodec.Open(w.ctx, f, archivecodec.Detect(header[:]), 256<<20)
	if err != nil {
		return err
	}
	// Bound the entire decompressed stream, including PAX and other headers
	// consumed internally by archive/tar before a member is returned.
	stream := &io.LimitedReader{R: archiveReader{w.ctx, reader}, N: maxOverlaySize + (512 << 20)}
	return archivecodec.FinishTar(reader, finish, w.readTar(stream))
}

func (w *overlayWriter) readTar(stream *io.LimitedReader) error {
	r := tar.NewReader(stream)
	for {
		before := stream.N
		h, err := r.Next()
		if err == io.EOF {
			// archive/tar accepts EOF at a record boundary. A partial
			// download cut there must not silently remove the remaining files.
			if before-stream.N < 1024 {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
			// git archive records the commit ID here. It is not a file.
			continue
		case tar.TypeDir, tar.TypeReg, tar.TypeRegA:
			if err := w.add(h.Name, h.FileInfo().Mode(), h.Size, r); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported tar member %q (type %q)", h.Name, h.Typeflag)
		}
	}
}
